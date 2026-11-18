package httpapi_test

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/purchase"
)

func TestWebPurchaseListFiltersTotalsPaginationAndSorting(t *testing.T) {
	handler := testServer(t)
	first := createPurchaseForWeb(t, handler, purchaseInput, "web-list-first")
	secondInput := strings.NewReplacer(
		`"supplier_id":"sup-001"`, `"supplier_id":"sup-002"`,
		`"legal_name":"บริษัท จำลอง จำกัด"`, `"legal_name":"Fictional Secondary Supplier"`,
		`"document_date":"2026-11-14"`, `"document_date":"2026-11-13"`,
		`"due_date":"2026-11-20"`, `"due_date":"2026-11-19"`,
		`"project":"Office"`, `"project":"Warehouse"`,
		`"reference":"PO-REF-042"`, `"reference":"PO-REF-100"`,
		`"quantity":"2"`, `"quantity":"1"`,
	).Replace(purchaseInput)
	second := createPurchaseForWeb(t, handler, secondInput, "web-list-second")
	thirdInput := strings.NewReplacer(
		`"document_date":"2026-11-14"`, `"document_date":"2026-11-12"`,
		`"due_date":"2026-11-20"`, `"due_date":"2026-11-18"`,
		`"reference":"PO-REF-042"`, `"reference":"PO-REF-200"`,
		`"unit_price":"500.00"`, `"unit_price":"1000.00"`,
	).Replace(purchaseInput)
	third := createPurchaseForWeb(t, handler, thirdInput, "web-list-third")
	cookie := loginWeb(t, handler, "demo-preparer")

	filter := "status=draft&q=PO-REF&party=sup-001&project=Office&from=2026-11-12&to=2026-11-14&sort=document_date_asc&page_size=1"
	page := webRequest(t, handler, http.MethodGet, "/purchases?"+filter+"&page=1", cookie, nil)
	if page.Code != http.StatusOK {
		t.Fatalf("purchase list = %d %s", page.Code, page.Body.String())
	}
	assertBodyContains(t, page,
		`data-purchase-id="`+third["id"].(string)+`"`,
		`2 matching purchase orders · filtered totals include every matching page · page 1 of 2`,
		`data-total="subtotal">3200.00`, `data-total="discount">20.00`, `data-total="taxable-base">3180.00`,
		`data-total="vat">210.00`, `data-total="gross">3390.00`, `data-total="withholding">95.40`, `data-total="net">3294.60`,
		`value="document_date_asc" checked`, `rel="next"`, `aria-current="page" href="/purchases">Purchases</a>`,
		"Purchase order document date · commitments are not expenses or payments.")
	body := page.Body.String()
	if strings.Contains(body, `data-purchase-id="`+first["id"].(string)+`"`) || strings.Contains(body, `data-purchase-id="`+second["id"].(string)+`"`) {
		t.Fatal("first filtered page included an order from another page or filter")
	}
	if strings.Contains(body, `href="/purchases/new"`) || strings.Contains(body, "/edit") || strings.Contains(body, "New Purchase") ||
		strings.Contains(body, `class="summary"`) || strings.Contains(body, `class="metric"`) {
		t.Fatal("purchase list contained mutation controls or overview metric cards")
	}
	if page.Header().Get("Cache-Control") != "no-store, max-age=0" || page.Header().Get("Pragma") != "no-cache" {
		t.Fatalf("purchase list cache headers = %+v", page.Header())
	}

	page = webRequest(t, handler, http.MethodGet, "/purchases?"+filter+"&page=2", cookie, nil)
	assertBodyContains(t, page, `data-purchase-id="`+first["id"].(string)+`"`, `rel="prev"`, "page 2 of 2",
		`data-total="gross">3390.00`, `data-total="net">3294.60`)
	if strings.Contains(page.Body.String(), `data-purchase-id="`+third["id"].(string)+`"`) {
		t.Fatal("second filtered page repeated the first row")
	}
	page = webRequest(t, handler, http.MethodGet, "/purchases?sort=gross_desc&page_size=1", cookie, nil)
	assertBodyContains(t, page, `data-purchase-id="`+third["id"].(string)+`"`, `value="gross_desc" checked`)

	draft := webRequest(t, handler, http.MethodGet, first["web_url"].(string), cookie, nil)
	assertBodyContains(t, draft, "No goods received", "The issuer snapshot is frozen when this draft is issued.", "Purchase order "+first["id"].(string))
}

func TestWebPurchaseActiveFilterLabelsAndRemovalURLs(t *testing.T) {
	handler := testServer(t)
	cookie := loginWeb(t, handler, "demo-preparer")
	defaults := webRequest(t, handler, http.MethodGet, "/purchases?page=2&page_size=20", cookie, nil)
	assertBodyContains(t, defaults, `class="button dropdown-summary">Sort: Newest</summary>`)
	if strings.Contains(defaults.Body.String(), `id="active-purchase-filters"`) {
		t.Fatal("default purchase filters rendered active-filter noise")
	}

	query := url.Values{
		"q": {"PO & Co/100%"}, "status": {"issued"}, "party": {"sup + & co"}, "project": {"R&D / North"},
		"from": {"2026-11-12"}, "to": {"2026-11-14"}, "page_size": {"50"}, "sort": {"document_date_asc"}, "page": {"2"},
	}
	page := webRequest(t, handler, http.MethodGet, "/purchases?"+query.Encode(), cookie, nil)
	if page.Code != http.StatusOK {
		t.Fatalf("active purchase filters = %d %s", page.Code, page.Body.String())
	}
	body := page.Body.String()
	assertBodyContains(t, page, `class="button dropdown-summary">Sort: Oldest</summary>`, `id="clear-purchase-filters" href="/purchases">Clear all</a>`)
	removalURLs := map[string]string{}
	for _, expected := range []struct {
		name  string
		label string
	}{
		{"q", "Search: PO & Co/100%"}, {"status", "Status: Issued"}, {"party", "Supplier: sup + & co"},
		{"project", "Project: R&D / North"}, {"from", "From: 2026-11-12"}, {"to", "To: 2026-11-14"}, {"page_size", "Rows per page: 50"},
	} {
		remaining := url.Values{}
		for name, values := range query {
			remaining[name] = append([]string(nil), values...)
		}
		remaining.Del(expected.name)
		remaining.Del("page")
		removeURL := "/purchases?" + remaining.Encode()
		removalURLs[expected.name] = removeURL
		label := strings.ReplaceAll(html.EscapeString(expected.label), "+", "&#43;")
		escapedURL := strings.ReplaceAll(html.EscapeString(removeURL), "+", "&#43;")
		chip := `<span class="filter-chip" data-active-filter="` + expected.name + `"><span>` + label +
			`</span><a class="filter-remove" data-remove-filter="` + expected.name + `" href="` + escapedURL +
			`" aria-label="Remove ` + label + `">×</a></span>`
		if !strings.Contains(body, chip) {
			t.Errorf("active filter %s is missing its exact label/removal link: want %s", expected.name, chip)
		}
	}
	if count := strings.Count(body, `data-active-filter="`); count != 7 {
		t.Fatalf("active purchase filter chip count = %d, want 7", count)
	}

	removed := webRequest(t, handler, http.MethodGet, removalURLs["party"], cookie, nil)
	assertBodyContains(t, removed, "page 1 of 0", `data-active-filter="q"`, `data-active-filter="status"`,
		`data-active-filter="project"`, `data-active-filter="from"`, `data-active-filter="to"`, `data-active-filter="page_size"`)
	if strings.Contains(removed.Body.String(), `data-active-filter="party"`) {
		t.Fatal("removing supplier retained its active-filter chip")
	}
	cleared := webRequest(t, handler, http.MethodGet, "/purchases", cookie, nil)
	assertBodyContains(t, cleared, `id="q" name="q" value=""`, `value="20" selected`, `value="document_date_desc" checked`,
		`class="button dropdown-summary">Sort: Newest</summary>`)
	if strings.Contains(cleared.Body.String(), `id="active-purchase-filters"`) {
		t.Fatal("clear all retained active purchase filters")
	}
}

func TestWebPurchaseDetailSnapshotsReceivingAndSafeAudit(t *testing.T) {
	handler, purchases := testServerWithPurchases(t)
	webURL, created := issuedPurchaseWithReceipts(t, handler, purchases, "web-detail")
	cookie := loginWeb(t, handler, "demo-approver")
	if created["web_url"] != webURL {
		t.Fatalf("API web_url = %v, want %q", created["web_url"], webURL)
	}

	page := webRequest(t, handler, http.MethodGet, webURL, cookie, nil)
	if page.Code != http.StatusOK {
		t.Fatalf("purchase detail = %d %s", page.Code, page.Body.String())
	}
	assertBodyContains(t, page,
		"PO-WEB-001", "issued", "ฝ่ายจัดซื้อ", "2026-11-14", "2026-11-20", "6 days", "Office", "PO-REF-042", "Fictional purchase",
		"บริษัท จำลอง จำกัด", "0105559999999", "สำนักงานใหญ่", "1 Fictional Road, Bangkok",
		"Fictional Buyer Co.", "123 Fictional Road", "0105551111111", "Frozen at issue", "th", "Included",
		"เวิร์กช็อปวางแผน", "คู่มือพิมพ์", `data-remaining="1">1 day`, `data-remaining="2">0.25 book`,
		"1100.00", "1090.00", "70.00", "1160.00", "32.70", "1127.30",
		`data-receipt-id="gr-web-001"`, `data-receipt-id="gr-web-002"`, "รับสินค้าบางส่วน", "Received remaining goods",
		"0.75", "0.25", "0.50", "A-01", "B-02", "purchase.create", "purchase.issue", "purchase.receive", "agent-web",
		"draft v1 → issued v2", "issued v2 → issued v3", "issued v3 → issued v4", "Ready for web review")
	body := page.Body.String()
	if strings.Count(body, "purchase.receive") != 2 {
		t.Fatalf("receiving audit event count is not two: %s", body)
	}
	events, err := purchases.Audit(context.Background(), party.Actor{UserID: "user-approver", CompanyID: "company-test", Role: party.RoleApprover}, created["id"].(string))
	if err != nil || len(events) != 4 {
		t.Fatalf("purchase audit event count = %d, %v", len(events), err)
	}
	previous := -1
	for _, event := range events {
		position := strings.Index(body, `data-audit-id="`+event.ID+`"`)
		if position <= previous {
			t.Fatalf("audit event %s is missing or out of order in %s", event.ID, body)
		}
		previous = position
	}
	firstReceipt := strings.Index(body, `data-receipt-id="gr-web-001"`)
	secondReceipt := strings.Index(body, `data-receipt-id="gr-web-002"`)
	if firstReceipt < 0 || secondReceipt < firstReceipt {
		t.Fatal("receiving history is not in deterministic insertion order")
	}
	for _, value := range []string{"1 Fictional Road, Bangkok", "123 Fictional Road", "รับสินค้าบางส่วน", "Received remaining goods"} {
		if count := strings.Count(body, value); count != 1 {
			t.Fatalf("%q rendered %d times; audit payload may have leaked: %s", value, count, body)
		}
	}
	for _, forbidden := range []string{"Internal only", "Next actions", "/edit", "/issue", "/close", "/void", "/receive", "New Purchase", "supplier-bill"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("read-only purchase detail contains %q", forbidden)
		}
	}
	if page.Header().Get("Cache-Control") != "no-store, max-age=0" {
		t.Fatalf("purchase detail Cache-Control = %q", page.Header().Get("Cache-Control"))
	}
}

func TestWebPurchaseAuthenticationCompanyIsolationAndErrors(t *testing.T) {
	handler := testServer(t)
	created := createPurchaseForWeb(t, handler, purchaseInput, "web-auth")
	id := created["id"].(string)
	webURL := created["web_url"].(string)

	for _, path := range []string{"/purchases", webURL} {
		response := webRequest(t, handler, http.MethodGet, path, nil, nil)
		if response.Code != http.StatusSeeOther || !strings.HasPrefix(response.Header().Get("Location"), "/login?next=") {
			t.Fatalf("anonymous GET %s = %d %q", path, response.Code, response.Header().Get("Location"))
		}
	}
	other := loginWeb(t, handler, "other-token")
	list := webRequest(t, handler, http.MethodGet, "/purchases", other, nil)
	assertBodyContains(t, list, "0 matching purchase orders", "No matching purchase orders")
	if strings.Contains(list.Body.String(), id) || strings.Contains(list.Body.String(), "บริษัท จำลอง จำกัด") {
		t.Fatal("cross-company purchase list leaked a record")
	}
	preparer := loginWeb(t, handler, "demo-preparer")
	for _, test := range []struct {
		path   string
		cookie *http.Cookie
	}{{webURL, other}, {"/purchases/missing", preparer}} {
		response := webRequest(t, handler, http.MethodGet, test.path, test.cookie, nil)
		if response.Code != http.StatusNotFound {
			t.Fatalf("GET %s = %d %s", test.path, response.Code, response.Body.String())
		}
		assertBodyContains(t, response, "Unable to open record", "Back to purchases", `aria-current="page" href="/purchases">Purchases</a>`)
		if strings.Contains(response.Body.String(), "บริษัท จำลอง จำกัด") {
			t.Fatal("not-found response leaked supplier data")
		}
	}

	invalid := webRequest(t, handler, http.MethodGet, "/purchases?status=unknown", preparer, nil)
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid purchase filters = %d", invalid.Code)
	}
	assertBodyContains(t, invalid, "Filters could not be applied.", "must be draft, issued, closed, or void", "No matching purchase orders")
	readOnly := webRequest(t, handler, http.MethodPost, webURL, preparer, url.Values{"csrf": {extractCSRF(t, invalid.Body.String())}})
	if readOnly.Code != http.StatusNotFound {
		t.Fatalf("POST purchase detail = %d, want no mutation route", readOnly.Code)
	}
}

func createPurchaseForWeb(t *testing.T, handler http.Handler, input, key string) map[string]any {
	t.Helper()
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders", "preparer-token", key, input)
	if response.Code != http.StatusCreated {
		t.Fatalf("create purchase fixture = %d %s", response.Code, response.Body.String())
	}
	return purchaseFrom(t, body)
}

func issuedPurchaseWithReceipts(t *testing.T, handler http.Handler, purchases *accounting.Purchases, key string) (string, map[string]any) {
	t.Helper()
	created := createPurchaseForWeb(t, handler, purchaseInput, key+"-create")
	id := created["id"].(string)
	actor := party.Actor{UserID: "user-preparer", CompanyID: "company-test", Role: party.RolePreparer, AgentID: "agent-web"}
	issued, err := purchases.Issue(context.Background(), actor, id, 1, "PO-WEB-001", "Ready for web review", key+"-issue")
	if err != nil {
		t.Fatal(err)
	}
	receive := func(receiptID string, version uint64, day int, note string, lines []purchase.GoodsReceiptLine) {
		t.Helper()
		_, err := purchases.Receive(context.Background(), actor, id, version, purchase.ReceiptInput{
			ID: receiptID, ReceiptDate: time.Date(2026, 11, day, 0, 0, 0, 0, time.UTC), Warehouse: "Bangkok", Note: note, Lines: lines,
		}, key+"-"+receiptID)
		if err != nil {
			t.Fatal(err)
		}
	}
	receive("gr-web-001", issued.Version, 15, "รับสินค้าบางส่วน", []purchase.GoodsReceiptLine{
		{LineNumber: 1, Quantity: webQuantity(t, "0.75"), Warehouse: "A-01"},
		{LineNumber: 2, Quantity: webQuantity(t, "0.25"), Warehouse: "B-01"},
	})
	receive("gr-web-002", issued.Version+1, 16, "Received remaining goods", []purchase.GoodsReceiptLine{
		{LineNumber: 1, Quantity: webQuantity(t, "0.25"), Warehouse: "A-02"},
		{LineNumber: 2, Quantity: webQuantity(t, "0.50"), Warehouse: "B-02"},
	})
	return created["web_url"].(string), created
}

func webQuantity(t *testing.T, value string) money.Decimal {
	t.Helper()
	quantity, err := money.ParseDecimal(value)
	if err != nil {
		t.Fatal(fmt.Errorf("parse fixture quantity: %w", err))
	}
	return quantity
}
