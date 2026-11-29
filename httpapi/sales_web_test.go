package httpapi_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestWebSalesFiltersDetailRelationshipsAndAuthorization(t *testing.T) {
	handler := testServer(t)
	input := salesFixture(t, handler)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/sales", "preparer-token", "sales-web-list-quote", input)
	if response.Code != http.StatusCreated {
		t.Fatalf("create quotation = %d %s", response.Code, response.Body.String())
	}
	quotation := salesFrom(t, body)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales", "preparer-token", "sales-web-list-invoice", strings.Replace(input, `"type":"quotation"`, `"type":"invoice"`, 1))
	invoice := salesFrom(t, body)
	cookie := loginWeb(t, handler, "demo-owner")

	page := webRequest(t, handler, http.MethodGet, "/sales?type=quotation&status=draft&q=QT-REF", cookie, nil)
	if page.Code != http.StatusOK {
		t.Fatalf("sales list = %d %s", page.Code, page.Body.String())
	}
	assertBodyContains(t, page, "1 matching sales documents", `data-sales-id="`+quotation["id"].(string)+`"`, `aria-current="page" href="/sales">Sales</a>`)
	if strings.Contains(page.Body.String(), `data-sales-id="`+invoice["id"].(string)+`"`) {
		t.Fatal("sales filters included another document type")
	}
	thirdInput := strings.NewReplacer(`"document_date":"2026-11-14"`, `"document_date":"2026-11-13"`, `"reference":"QT-REF-042"`, `"reference":"QT-REF-100"`, `"unit_price":"500.00"`, `"unit_price":"1000.00"`).Replace(input)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales", "preparer-token", "sales-web-list-third", thirdInput)
	third := salesFrom(t, body)
	extendedQuery := "type=quotation&status=draft&q=QT-REF&customer=" + quotation["customer"].(map[string]any)["customer_id"].(string) + "&project=" + quotation["project_id"].(string) + "&from=2026-11-13&to=2026-11-14&sort=document_date_asc&page_size=1"
	page = webRequest(t, handler, http.MethodGet, "/sales?"+extendedQuery, cookie, nil)
	assertBodyContains(t, page, `data-sales-id="`+third["id"].(string)+`"`, "2 matching sales documents · filtered totals include every matching page · page 1 of 2",
		`data-total="gross">3390.00`, `data-total="net">3294.60`, `rel="next"`, `data-active-filter="customer"`, `data-active-filter="from"`)
	if strings.Contains(page.Body.String(), `data-sales-id="`+quotation["id"].(string)+`"`) {
		t.Fatal("first sales page included the second sorted record")
	}
	page = webRequest(t, handler, http.MethodGet, "/sales?"+extendedQuery+"&page=2", cookie, nil)
	assertBodyContains(t, page, `data-sales-id="`+quotation["id"].(string)+`"`, `rel="prev"`, `data-total="gross">3390.00`)
	detail := webRequest(t, handler, http.MethodGet, quotation["web_url"].(string), cookie, nil)
	assertBodyContains(t, detail, "Customer snapshot", "Sales lines", "Document relationships", "Audit history", "sales.create", "1160.00", "1127.30", "The issuer snapshot is frozen")

	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+quotation["id"].(string)+"/issue", "preparer-token", "sales-web-issue", `{"expected_version":1,"number":"QT-WEB-001"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("issue = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+quotation["id"].(string)+"/accept", "approver-token", "sales-web-accept", `{"expected_version":2}`)
	if response.Code != http.StatusOK {
		t.Fatalf("accept = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+quotation["id"].(string)+"/convert", "preparer-token", "sales-web-convert", `{"expected_version":3}`)
	converted := salesFrom(t, body)
	detail = webRequest(t, handler, http.MethodGet, quotation["web_url"].(string), cookie, nil)
	assertBodyContains(t, detail, `data-related-sales-id="`+converted["id"].(string)+`"`, "sales.issue", "sales.accept", "Fictional Buyer Co.")
	detail = webRequest(t, handler, http.MethodGet, converted["web_url"].(string), cookie, nil)
	assertBodyContains(t, detail, `data-related-sales-id="`+quotation["id"].(string)+`"`, "QT-WEB-001", "sales.convert")

	other := loginWeb(t, handler, "other-token")
	if response := webRequest(t, handler, http.MethodGet, quotation["web_url"].(string), other, nil); response.Code != http.StatusNotFound {
		t.Fatalf("cross-company detail = %d", response.Code)
	}
	approver := loginWeb(t, handler, "demo-approver")
	if response := webRequest(t, handler, http.MethodGet, "/sales/new", approver, nil); response.Code != http.StatusForbidden {
		t.Fatalf("approver editor = %d", response.Code)
	}
	if response := webRequest(t, handler, http.MethodGet, "/sales?status=unknown", cookie, nil); response.Code != http.StatusBadRequest {
		t.Fatalf("invalid status = %d", response.Code)
	}
}

func TestWebSalesCustomerSelectorManualDraftAndCSRF(t *testing.T) {
	handler := testServer(t)
	input := salesFixture(t, handler)
	_, body := apiRequest(t, handler, http.MethodPost, "/api/v1/sales", "preparer-token", "sales-web-fixture", input)
	created := salesFrom(t, body)
	customerID := created["customer"].(map[string]any)["customer_id"].(string)
	projectID := created["project_id"].(string)
	cookie := loginWeb(t, handler, "demo-owner")
	editor := webRequest(t, handler, http.MethodGet, "/sales/new?type=invoice", cookie, nil)
	csrf := extractCSRF(t, editor.Body.String())
	form := url.Values{"csrf": {csrf}, "idempotency_key": {"sales-web-selector"}, "type": {"invoice"}, "contact_id": {customerID}, "document_date": {"2026-11-14"}, "withholding_rate": {"3"}}
	selected := webRequest(t, handler, http.MethodPost, "/sales/customer/select", cookie, form)
	assertBodyContains(t, selected, `name="customer_id" value="`+customerID+`"`, "บริษัท ลูกค้าจำลอง จำกัด")

	form.Set("idempotency_key", "sales-web-manual")
	form.Set("customer_name", "Manually entered customer")
	form.Set("customer_id", customerID)
	form.Set("customer_tax_id", "0105558888888")
	form.Set("customer_branch", "00000")
	form.Set("project_id", projectID)
	form.Set("line_0_present", "1")
	form.Set("line_0_number", "1")
	form.Set("line_0_description", "Exact decimal service")
	form.Set("line_0_quantity", "1.5")
	form.Set("line_0_unit", "day")
	form.Set("line_0_unit_price", "500.00")
	form.Set("line_0_discount", "0.00")
	form.Set("line_0_vat_treatment", "excluded")
	form.Set("line_0_vat_rate", "7.00")
	createdPage := webRequest(t, handler, http.MethodPost, "/sales", cookie, form)
	if createdPage.Code != http.StatusSeeOther || !strings.HasPrefix(createdPage.Header().Get("Location"), "/sales/") {
		t.Fatalf("manual create = %d %s", createdPage.Code, createdPage.Body.String())
	}
	detail := webRequest(t, handler, http.MethodGet, createdPage.Header().Get("Location"), cookie, nil)
	assertBodyContains(t, detail, "Manually entered customer", "1.5 day", "802.50", "750.00", "52.50")

	form.Set("idempotency_key", "sales-web-fixture")
	conflict := webRequest(t, handler, http.MethodPost, "/sales", cookie, form)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("create idempotency conflict = %d %s", conflict.Code, conflict.Body.String())
	}
	assertBodyContains(t, conflict, "values are preserved for review with a new idempotency key", "Manually entered customer")
	freshKey := purchaseEditorFormValue(t, conflict.Body.String(), "idempotency_key")
	if freshKey == "" || freshKey == "sales-web-fixture" {
		t.Fatalf("create conflict retained idempotency key %q", freshKey)
	}

	actionPage := webRequest(t, handler, http.MethodGet, created["web_url"].(string)+"/issue", cookie, nil)
	stale := webRequest(t, handler, http.MethodPost, created["web_url"].(string)+"/issue", cookie, url.Values{
		"csrf": {extractCSRF(t, actionPage.Body.String())}, "version": {"999"}, "idempotency_key": {"sales-web-stale"}, "number": {"QT-STALE"},
	})
	if stale.Code != http.StatusConflict {
		t.Fatalf("stale sales action = %d %s", stale.Code, stale.Body.String())
	}
	assertBodyContains(t, stale, "current status is draft at version 1", "current version and a new idempotency key", `value="QT-STALE"`)
	if key := purchaseEditorFormValue(t, stale.Body.String(), "idempotency_key"); key == "sales-web-stale" || key == "" {
		t.Fatalf("stale action retained key %q", key)
	}
	issue := webRequest(t, handler, http.MethodPost, created["web_url"].(string)+"/issue", cookie, url.Values{
		"csrf": {extractCSRF(t, actionPage.Body.String())}, "version": {"1"}, "idempotency_key": {"sales-web-issue-valid"}, "number": {"QT-RECOVERY"},
	})
	if issue.Code != http.StatusSeeOther {
		t.Fatalf("valid issue after stale = %d %s", issue.Code, issue.Body.String())
	}
	invalid := webRequest(t, handler, http.MethodGet, created["web_url"].(string)+"/issue", cookie, nil)
	if invalid.Code != http.StatusConflict {
		t.Fatalf("invalid sales action = %d %s", invalid.Code, invalid.Body.String())
	}

	form.Del("csrf")
	if denied := webRequest(t, handler, http.MethodPost, "/sales", cookie, form); denied.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF = %d", denied.Code)
	}
}
