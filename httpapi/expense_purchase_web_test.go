package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"agentaccount/accounting"
	"agentaccount/party"
)

func TestWebExpensePurchaseLinkPreservedAcrossEditorFlows(t *testing.T) {
	handler, purchases := testServerWithPurchases(t)
	first := issuePurchaseForExpenseWeb(t, handler, purchases, "first", "PO-WEB-LINK-1")
	second := issuePurchaseForExpenseWeb(t, handler, purchases, "second", "PO-WEB-LINK-2")
	cookie := loginWeb(t, handler, "demo-preparer")
	page := webRequest(t, handler, http.MethodGet, "/expenses/new", cookie, nil)
	form := expensePurchaseWebForm(extractCSRF(t, page.Body.String()), first)
	assertPurchaseOrderInput(t, webRequest(t, handler, http.MethodPost, "/expenses/preview", cookie, form), first)
	form.Set("line_1_description", "Extra")
	form.Set("line_1_category", "OFFICE|Office")
	form.Set("line_1_quantity", "1")
	form.Set("line_1_unit", "item")
	form.Set("line_1_unit_price", "10.00")
	form.Set("line_1_discount", "0.00")
	form.Set("line_1_vat_treatment", "none")
	form.Set("line_1_vat_rate", "0")
	assertPurchaseOrderInput(t, webRequest(t, handler, http.MethodPost, "/expenses/lines/add", cookie, form), first)
	assertPurchaseOrderInput(t, webRequest(t, handler, http.MethodPost, "/expenses/lines/remove?index=1", cookie, form), first)
	invalid := cloneValues(form)
	invalid.Set("purchase_order_id", "missing-po")
	response := webRequest(t, handler, http.MethodPost, "/expenses", cookie, invalid)
	assertPurchaseOrderInput(t, response, "missing-po")
	assertBodyContains(t, response, `id="error-purchase_order_id"`)

	created := webRequest(t, handler, http.MethodPost, "/expenses", cookie, form)
	if created.Code != http.StatusSeeOther {
		t.Fatalf("linked create = %d %s", created.Code, created.Body.String())
	}
	expenseURL := created.Header().Get("Location")
	detail := webRequest(t, handler, http.MethodGet, expenseURL, cookie, nil)
	assertBodyContains(t, detail, "บริษัท จำลอง จำกัด", `id="linked-purchase-order" href="/purchases/`+first+`">`+first+`</a>`)
	if strings.Count(detail.Body.String(), `id="linked-purchase-order"`) != 1 {
		t.Fatal("expense detail must contain exactly one linked PO anchor")
	}

	form.Set("purchase_order_id", second)
	form.Set("idempotency_key", "web-purchase-relink")
	form.Set("version", "99")
	stale := webRequest(t, handler, http.MethodPost, expenseURL+"/edit", cookie, form)
	assertPurchaseOrderInput(t, stale, second)
	form.Set("version", "1")
	relinked := webRequest(t, handler, http.MethodPost, expenseURL+"/edit", cookie, form)
	if relinked.Code != http.StatusSeeOther {
		t.Fatalf("relink = %d %s", relinked.Code, relinked.Body.String())
	}
	assertBodyContains(t, webRequest(t, handler, http.MethodGet, expenseURL, cookie, nil), `href="/purchases/`+second+`"`)
	form.Set("purchase_order_id", "")
	form.Set("idempotency_key", "web-purchase-unlink")
	form.Set("version", "2")
	unlinked := webRequest(t, handler, http.MethodPost, expenseURL+"/edit", cookie, form)
	if unlinked.Code != http.StatusSeeOther {
		t.Fatalf("unlink = %d %s", unlinked.Code, unlinked.Body.String())
	}
	unlinkedDetail := webRequest(t, handler, http.MethodGet, expenseURL, cookie, nil)
	if strings.Contains(unlinkedDetail.Body.String(), `id="expense-relationship"`) {
		t.Fatal("unlinked expense retained its relationship section")
	}

	form.Set("purchase_order_id", first)
	form.Set("idempotency_key", "web-purchase-relink-again")
	form.Set("version", "3")
	if response := webRequest(t, handler, http.MethodPost, expenseURL+"/edit", cookie, form); response.Code != http.StatusSeeOther {
		t.Fatalf("rejected setup relink = %d %s", response.Code, response.Body.String())
	}
	csrf := extractCSRF(t, webRequest(t, handler, http.MethodGet, expenseURL, cookie, nil).Body.String())
	if response := webRequest(t, handler, http.MethodPost, expenseURL+"/submit", cookie, url.Values{"csrf": {csrf}, "version": {"4"}}); response.Code != http.StatusSeeOther {
		t.Fatalf("submit = %d %s", response.Code, response.Body.String())
	}
	approver := loginWeb(t, handler, "demo-approver")
	csrf = extractCSRF(t, webRequest(t, handler, http.MethodGet, expenseURL, approver, nil).Body.String())
	if response := webRequest(t, handler, http.MethodPost, expenseURL+"/reject", approver, url.Values{"csrf": {csrf}, "version": {"5"}, "reason": {"Correct the link"}}); response.Code != http.StatusSeeOther {
		t.Fatalf("reject = %d %s", response.Code, response.Body.String())
	}
	form.Set("purchase_order_id", second)
	form.Set("idempotency_key", "web-purchase-rejected-edit")
	form.Set("version", "6")
	rejectedEdit := webRequest(t, handler, http.MethodPost, expenseURL+"/edit", cookie, form)
	if rejectedEdit.Code != http.StatusSeeOther {
		t.Fatalf("rejected edit = %d %s", rejectedEdit.Code, rejectedEdit.Body.String())
	}
	assertBodyContains(t, webRequest(t, handler, http.MethodGet, expenseURL, cookie, nil), `status status-draft`, `href="/purchases/`+second+`"`)
}

func TestWebPurchaseShowsAllLinkedBillsAndApprovedTotalOnce(t *testing.T) {
	handler, purchases := testServerWithPurchases(t)
	orderID := issuePurchaseForExpenseWeb(t, handler, purchases, "relationship", "PO-WEB-BILLS")
	cookie := loginWeb(t, handler, "demo-preparer")
	var expenseIDs []string
	for i, date := range []string{"2026-11-14", "2026-11-13", "2026-11-14"} {
		form := expensePurchaseWebForm(extractCSRF(t, webRequest(t, handler, http.MethodGet, "/expenses/new", cookie, nil).Body.String()), orderID)
		form.Set("idempotency_key", fmt.Sprintf("web-purchase-bill-%d", i))
		form.Set("document_date", date)
		form.Set("supplier_document_number", fmt.Sprintf("BILL-%03d", i+1))
		response := webRequest(t, handler, http.MethodPost, "/expenses", cookie, form)
		if response.Code != http.StatusSeeOther {
			t.Fatalf("create linked bill %d = %d %s", i, response.Code, response.Body.String())
		}
		expenseIDs = append(expenseIDs, strings.TrimPrefix(response.Header().Get("Location"), "/expenses/"))
	}
	purchasePage := webRequest(t, handler, http.MethodGet, "/purchases/"+orderID, cookie, nil)
	assertBodyContains(t, purchasePage, "Supplier bills are separate financial documents", "Only approved bills enter approved-expense reporting")
	body := purchasePage.Body.String()
	positions := []int{strings.Index(body, `data-supplier-bill-id="`+expenseIDs[1]+`"`), strings.Index(body, `data-supplier-bill-id="`+expenseIDs[0]+`"`), strings.Index(body, `data-supplier-bill-id="`+expenseIDs[2]+`"`)}
	if positions[0] < 0 || positions[1] <= positions[0] || positions[2] <= positions[1] {
		t.Fatalf("linked bill order = %v\n%s", positions, body)
	}
	assertBodyContains(t, purchasePage, `href="/expenses/`+expenseIDs[0]+`"`, "BILL-001", "BILL-002", "BILL-003", "2026-11-13", "draft", "107.00")

	csrf := extractCSRF(t, webRequest(t, handler, http.MethodGet, "/expenses/"+expenseIDs[0], cookie, nil).Body.String())
	if response := webRequest(t, handler, http.MethodPost, "/expenses/"+expenseIDs[0]+"/submit", cookie, url.Values{"csrf": {csrf}, "version": {"1"}}); response.Code != http.StatusSeeOther {
		t.Fatalf("submit linked bill = %d %s", response.Code, response.Body.String())
	}
	approver := loginWeb(t, handler, "demo-approver")
	csrf = extractCSRF(t, webRequest(t, handler, http.MethodGet, "/expenses/"+expenseIDs[0], approver, nil).Body.String())
	if response := webRequest(t, handler, http.MethodPost, "/expenses/"+expenseIDs[0]+"/approve", approver, url.Values{"csrf": {csrf}, "version": {"2"}}); response.Code != http.StatusSeeOther {
		t.Fatalf("approve linked bill = %d %s", response.Code, response.Body.String())
	}
	purchasePage = webRequest(t, handler, http.MethodGet, "/purchases/"+orderID, approver, nil)
	assertBodyContains(t, purchasePage, `data-supplier-bill-id="`+expenseIDs[0]+`"`, "approved")
	report, reportBody := apiRequest(t, handler, http.MethodGet, "/api/v1/reports/approved-expenses", "approver-token", "", "")
	if report.Code != http.StatusOK || reportBody["report"].(map[string]any)["count"] != float64(1) || reportBody["report"].(map[string]any)["totals"].(map[string]any)["gross"] != "107.00" {
		t.Fatalf("approved total = %d %+v", report.Code, reportBody)
	}
	other := loginWeb(t, handler, "other-token")
	isolated := webRequest(t, handler, http.MethodGet, "/purchases/"+orderID, other, nil)
	if isolated.Code != http.StatusNotFound || strings.Contains(isolated.Body.String(), "BILL-001") {
		t.Fatalf("cross-company relationship = %d %s", isolated.Code, isolated.Body.String())
	}
}

func issuePurchaseForExpenseWeb(t *testing.T, handler http.Handler, purchases *accounting.Purchases, key, number string) string {
	t.Helper()
	created := createPurchaseForWeb(t, handler, purchaseInput, key+"-create")
	id := created["id"].(string)
	_, err := purchases.Issue(context.Background(), party.Actor{UserID: "user-preparer", CompanyID: "company-test", Role: party.RolePreparer}, id, 1, number, "", key+"-issue")
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func expensePurchaseWebForm(csrf, purchaseOrderID string) url.Values {
	return url.Values{
		"csrf": {csrf}, "idempotency_key": {"web-purchase-link"}, "purchase_order_id": {purchaseOrderID},
		"document_date": {"2026-11-14"}, "supplier_document_number": {"WEB-LINK-001"}, "withholding_rate": {"0"},
		"line_0_description": {"Linked service"}, "line_0_category": {"SOFTWARE|Software"}, "line_0_quantity": {"1"},
		"line_0_unit": {"item"}, "line_0_unit_price": {"100.00"}, "line_0_discount": {"0.00"},
		"line_0_vat_treatment": {"excluded"}, "line_0_vat_rate": {"7"},
	}
}

func assertPurchaseOrderInput(t *testing.T, response *httptest.ResponseRecorder, value string) {
	t.Helper()
	assertBodyContains(t, response, `name="purchase_order_id" value="`+value+`"`)
}

func cloneValues(input url.Values) url.Values {
	result := url.Values{}
	for name, values := range input {
		result[name] = append([]string(nil), values...)
	}
	return result
}
