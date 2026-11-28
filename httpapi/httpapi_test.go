package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/httpapi"
	"agentaccount/masterdata"
	"agentaccount/party"
	"agentaccount/pdf"
	"agentaccount/sqlite"
	"agentaccount/storage"
	"agentaccount/xlsxexport"
)

type testClock struct{}

func (testClock) Now() time.Time { return time.Date(2026, 11, 15, 10, 30, 0, 0, time.UTC) }

type testIDs struct{ n int }

func (g *testIDs) NewID() (string, error) { g.n++; return fmt.Sprintf("exp-test-%03d", g.n), nil }

func testServer(t *testing.T) http.Handler {
	t.Helper()
	handler, _ := testServerWithPurchases(t)
	return handler
}

func testServerWithPurchases(t *testing.T) (http.Handler, *accounting.Purchases) {
	t.Helper()
	store, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.CreateCompanyProfile(context.Background(), party.CompanyProfile{
		CompanyID: "company-test", LegalName: "Fictional Buyer Co.", Address: "123 Fictional Road", TaxID: "0105551111111",
		Branch: "00000", OutputLanguage: "th", IncludeSignature: true, IncludeStamp: true,
	}); err != nil {
		t.Fatal(err)
	}
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"preparer-token":       {UserID: "user-preparer", CompanyID: "company-test", Role: party.RolePreparer},
		"approver-token":       {UserID: "user-approver", CompanyID: "company-test", Role: party.RoleApprover},
		"self-token":           {UserID: "user-preparer", CompanyID: "company-test", Role: party.RoleApprover},
		"other-token":          {UserID: "user-other", CompanyID: "company-other", Role: party.RolePreparer},
		"other-approver-token": {UserID: "user-other-approver", CompanyID: "company-other", Role: party.RoleApprover},
		"demo-preparer":        {UserID: "user-preparer", CompanyID: "company-test", Role: party.RolePreparer},
		"demo-approver":        {UserID: "user-approver", CompanyID: "company-test", Role: party.RoleApprover},
		"demo-owner":           {UserID: "user-owner", CompanyID: "company-test", Role: party.RoleOwner},
		"demo-unknown":         {UserID: "user-unknown", CompanyID: "company-test", Role: party.Role("viewer")},
		"demo-other-approver":  {UserID: "user-other-approver", CompanyID: "company-other", Role: party.RoleApprover},
		"owner-token":          {UserID: "user-owner", CompanyID: "company-test", Role: party.RoleOwner},
		"accountant-token":     {UserID: "user-accountant", CompanyID: "company-test", Role: party.RoleAccountant},
		"other-owner-token":    {UserID: "user-other-owner", CompanyID: "company-other", Role: party.RoleOwner},
		"demo-accountant":      {UserID: "user-accountant", CompanyID: "company-test", Role: party.RoleAccountant},
		"demo-other-owner":     {UserID: "user-other-owner", CompanyID: "company-other", Role: party.RoleOwner},
	})
	ids := &testIDs{}
	expenses := accounting.NewExpensesWithPurchase(store, store, testClock{}, ids)
	payments := accounting.NewPayments(store, testClock{}, ids)
	incomingPayments := accounting.NewIncomingPayments(store, testClock{}, ids)
	purchases := accounting.NewPurchases(store, testClock{}, ids)
	sales := accounting.NewSales(store, testClock{}, ids)
	renderer := pdf.NewRenderer()
	files, err := storage.OpenLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { files.Close() })
	attachments := accounting.NewAttachments(store, files, testClock{}, ids)
	purchasePDFs := accounting.NewPurchasePDFsWithAssets(store, renderer, attachments)
	salesPDFs := accounting.NewSalesPDFsWithAssets(store, renderer, attachments)
	settings := accounting.NewCompanySettings(store, testClock{}, ids)
	contacts := party.NewContacts(store, testClock{}, ids)
	items := masterdata.NewItems(store, testClock{}, ids)
	projects := masterdata.NewProjects(store, testClock{}, ids)
	categories := masterdata.NewCategories(store, testClock{}, ids)
	paymentAccounts := masterdata.NewPaymentAccounts(store, testClock{}, ids)
	exports := accounting.NewAccountingExports(store, xlsxexport.NewRenderer(), store, testClock{}, ids)
	dashboard := accounting.NewDashboard(store, testClock{})
	server, err := httpapi.NewWithServices(httpapi.Services{
		Expenses: expenses, Payments: payments, IncomingPayments: incomingPayments, Purchases: purchases, Sales: sales, PurchasePDFs: purchasePDFs, SalesPDFs: salesPDFs, Attachments: attachments, Settings: settings, Contacts: contacts,
		Items: items, Projects: projects, Categories: categories, PaymentAccounts: paymentAccounts, Exports: exports, Dashboard: dashboard, Auth: auth,
	})
	if err != nil {
		t.Fatal(err)
	}
	return server.Handler(), purchases
}

const expenseInput = `{
  "supplier":{"supplier_id":"sup-001","legal_name":"บริษัท ตัวอย่าง จำกัด","tax_id":"0105550000000","branch":"00000","address":"123 Fictional Road, Bangkok"},
  "document_date":"2026-11-14","supplier_document_number":"BILL-042","project":"Office","reference":"REF-042","remarks":"Synthetic fixture","internal_notes":"Internal only","withholding_rate":"3",
  "lines":[
    {"number":1,"description":"Software subscription","category_code":"SOFTWARE","category_name":"Software","quantity":"2","unit":"month","unit_price":"500.00","discount":"0.00","vat_treatment":"excluded","vat_rate":"7"},
    {"number":2,"description":"ค่าจัดส่ง","category_code":"DELIVERY","category_name":"Delivery","quantity":"1","unit":"trip","unit_price":"100.00","discount":"10.00","vat_treatment":"none","vat_rate":"0"}
  ]
}`

func apiRequest(t *testing.T, handler http.Handler, method, path, token, key, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		request.Header.Set("Idempotency-Key", key)
	}
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("X-Agent-ID", "agent-e2e")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	var decoded map[string]any
	if response.Body.Len() > 0 {
		if err := json.Unmarshal(response.Body.Bytes(), &decoded); err != nil {
			t.Fatalf("invalid JSON response: %v\n%s", err, response.Body.String())
		}
	}
	return response, decoded
}

func expenseFrom(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	value, ok := body["expense"].(map[string]any)
	if !ok {
		t.Fatalf("missing expense: %+v", body)
	}
	return value
}

func TestHTTPExpenseLifecycleAndStableJSON(t *testing.T) {
	handler := testServer(t)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "create-1", expenseInput)
	if response.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", response.Code, response.Body.String())
	}
	record := expenseFrom(t, body)
	if record["id"] != "exp-test-001" || record["version"] != float64(1) || record["web_url"] != "/expenses/exp-test-001" {
		t.Fatalf("identity/link mismatch: %+v", record)
	}
	totals := record["totals"].(map[string]any)
	if totals["gross"] != "1160.00" || totals["vat"] != "70.00" || totals["withholding"] != "32.70" || totals["net"] != "1127.30" {
		t.Fatalf("totals = %+v", totals)
	}
	if len(record["next_actions"].([]any)) != 3 {
		t.Fatal("draft next actions missing")
	}

	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/reports/approved-expenses?from=2026-11-01&to=2026-11-30", "approver-token", "", "")
	if response.Code != 200 || body["report"].(map[string]any)["count"] != float64(0) {
		t.Fatalf("draft included in report: %+v", body)
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "approver-token", "", expenseInput)
	if response.Code != http.StatusForbidden {
		t.Fatalf("approver create = %d", response.Code)
	}
	malicious := strings.TrimSuffix(expenseInput, "\n}") + `,"actor":{"role":"owner","company_id":"company-other"}}`
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "", malicious)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("free-form actor accepted: %d", response.Code)
	}

	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/exp-test-001/submit", "preparer-token", "submit-1", `{"expected_version":1}`)
	if response.Code != 200 || expenseFrom(t, body)["status"] != "submitted" {
		t.Fatalf("submit = %d %s", response.Code, response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/exp-test-001/approve", "self-token", "", `{"expected_version":2}`)
	if response.Code != http.StatusForbidden {
		t.Fatalf("self approval = %d", response.Code)
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/exp-test-001/approve", "approver-token", "approve-1", `{"expected_version":2}`)
	if response.Code != 200 || expenseFrom(t, body)["status"] != "approved" {
		t.Fatalf("approve = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/exp-test-001/approve", "approver-token", "approve-1", `{"expected_version":2}`)
	if response.Code != 200 || expenseFrom(t, body)["version"] != float64(3) {
		t.Fatalf("approval replay = %d %s", response.Code, response.Body.String())
	}

	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/reports/approved-expenses?from=2026-11-01&to=2026-11-30", "preparer-token", "", "")
	report := body["report"].(map[string]any)
	if report["count"] != float64(1) || report["totals"].(map[string]any)["gross"] != "1160.00" {
		t.Fatalf("approved report = %+v", report)
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/expenses?status=approved", "preparer-token", "", "")
	if body["count"] != float64(1) {
		t.Fatalf("approved list = %+v", body)
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/expenses/exp-test-001/audit", "approver-token", "", "")
	if response.Code != 200 || len(body["audit_events"].([]any)) != 3 {
		t.Fatalf("audit = %d %+v", response.Code, body)
	}
	firstAudit := body["audit_events"].([]any)[0].(map[string]any)
	if firstAudit["agent_id"] != "agent-e2e" {
		t.Fatalf("agent context missing: %+v", firstAudit)
	}

	response, _ = apiRequest(t, handler, http.MethodPatch, "/api/v1/expenses/exp-test-001", "preparer-token", "", strings.Replace(expenseInput, `"lines":`, `"expected_version":3,"lines":`, 1))
	if response.Code != http.StatusConflict {
		t.Fatalf("approved update = %d", response.Code)
	}
	response, _ = apiRequest(t, handler, http.MethodGet, "/api/v1/expenses/exp-test-001", "other-token", "", "")
	if response.Code != http.StatusNotFound {
		t.Fatalf("cross-company get = %d", response.Code)
	}
	response, _ = apiRequest(t, handler, http.MethodGet, "/api/v1/expenses", "", "", "")
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous request = %d", response.Code)
	}
}

func TestHTTPRejectionAndStaleVersion(t *testing.T) {
	handler := testServer(t)
	_, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "", expenseInput)
	response, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/exp-test-001/reject", "approver-token", "", `{"expected_version":1,"reason":"No"}`)
	if response.Code != http.StatusConflict {
		t.Fatalf("reject draft = %d", response.Code)
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/exp-test-001/submit", "preparer-token", "", `{"expected_version":99}`)
	if response.Code != http.StatusConflict {
		t.Fatalf("stale submit = %d", response.Code)
	}
	var errorBody map[string]any
	_ = json.Unmarshal(response.Body.Bytes(), &errorBody)
	if errorBody["error"].(map[string]any)["current_version"] != float64(1) {
		t.Fatalf("stale response lacks current version: %+v", errorBody)
	}
	_, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/exp-test-001/submit", "preparer-token", "", `{"expected_version":1}`)
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/exp-test-001/reject", "approver-token", "", `{"expected_version":2,"reason":" "}`)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("blank rejection = %d", response.Code)
	}
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/exp-test-001/reject", "approver-token", "", `{"expected_version":2,"reason":"Supplier number unclear"}`)
	if response.Code != 200 || expenseFrom(t, body)["status"] != "rejected" {
		t.Fatalf("reject = %d %s", response.Code, response.Body.String())
	}
	updatedInput := strings.Replace(expenseInput, `"BILL-042"`, `"BILL-042-CORRECTED"`, 1)
	updatedInput = strings.Replace(updatedInput, `"lines":`, `"expected_version":3,"lines":`, 1)
	response, body = apiRequest(t, handler, http.MethodPatch, "/api/v1/expenses/exp-test-001", "preparer-token", "update-rejected-1", updatedInput)
	if response.Code != 200 || expenseFrom(t, body)["status"] != "draft" || expenseFrom(t, body)["version"] != float64(4) {
		t.Fatalf("rejected update = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/reports/approved-expenses", "approver-token", "", "")
	if body["report"].(map[string]any)["count"] != float64(0) {
		t.Fatal("rejected or returned draft expense included in approved total")
	}
}

func TestWebLoginMultiLineSubmitApproveAndEscaping(t *testing.T) {
	handler := testServer(t)
	preparerCookie := loginWeb(t, handler, "demo-preparer")
	newResponse := webRequest(t, handler, http.MethodGet, "/expenses/new", preparerCookie, nil)
	csrf := extractCSRF(t, newResponse.Body.String())
	form := url.Values{
		"csrf": {csrf}, "idempotency_key": {"web-create-1"}, "supplier_id": {"sup-web"}, "supplier_name": {"บริษัท เว็บ จำกัด <script>alert(1)</script>"},
		"supplier_tax_id": {"0105552222222"}, "supplier_branch": {"00000"}, "document_date": {"2026-11-14"}, "supplier_document_number": {"WEB-001"}, "withholding_rate": {"3"},
		"line_0_description": {"Software"}, "line_0_category": {"SOFTWARE|Software"}, "line_0_quantity": {"2"}, "line_0_unit": {"month"}, "line_0_unit_price": {"500.00"}, "line_0_discount": {"0.00"}, "line_0_vat_treatment": {"excluded"}, "line_0_vat_rate": {"7"},
		"line_1_description": {"Delivery"}, "line_1_category": {"DELIVERY|Delivery"}, "line_1_quantity": {"1"}, "line_1_unit": {"trip"}, "line_1_unit_price": {"100.00"}, "line_1_discount": {"10.00"}, "line_1_vat_treatment": {"none"}, "line_1_vat_rate": {"0"},
	}
	created := webRequest(t, handler, http.MethodPost, "/expenses", preparerCookie, form)
	if created.Code != http.StatusSeeOther || created.Header().Get("Location") != "/expenses/exp-test-001" {
		t.Fatalf("web create = %d %s", created.Code, created.Body.String())
	}
	detail := webRequest(t, handler, http.MethodGet, "/expenses/exp-test-001", preparerCookie, nil)
	if !strings.Contains(detail.Body.String(), "&lt;script&gt;") || strings.Contains(detail.Body.String(), "<script>alert") {
		t.Fatal("supplier snapshot was not escaped")
	}
	if !strings.Contains(detail.Body.String(), "1160.00") || !strings.Contains(detail.Body.String(), "Audit history") {
		t.Fatal("detail lacks totals or audit")
	}
	editor := webRequest(t, handler, http.MethodGet, "/expenses/exp-test-001/edit", preparerCookie, nil)
	csrf = extractCSRF(t, editor.Body.String())
	form.Set("csrf", csrf)
	form.Set("version", "1")
	form.Set("idempotency_key", "web-update-1")
	form.Set("reference", "UPDATED-WEB-REF")
	updated := webRequest(t, handler, http.MethodPost, "/expenses/exp-test-001/edit", preparerCookie, form)
	if updated.Code != http.StatusSeeOther {
		t.Fatalf("web update = %d %s", updated.Code, updated.Body.String())
	}
	detail = webRequest(t, handler, http.MethodGet, "/expenses/exp-test-001", preparerCookie, nil)
	csrf = extractCSRF(t, detail.Body.String())
	submitted := webRequest(t, handler, http.MethodPost, "/expenses/exp-test-001/submit", preparerCookie, url.Values{"csrf": {csrf}, "version": {"2"}, "idempotency_key": {"web-submit-1"}})
	if submitted.Code != http.StatusSeeOther {
		t.Fatalf("web submit = %d %s", submitted.Code, submitted.Body.String())
	}

	approverCookie := loginWeb(t, handler, "demo-approver")
	detail = webRequest(t, handler, http.MethodGet, "/expenses/exp-test-001", approverCookie, nil)
	csrf = extractCSRF(t, detail.Body.String())
	approved := webRequest(t, handler, http.MethodPost, "/expenses/exp-test-001/approve", approverCookie, url.Values{"csrf": {csrf}, "version": {"3"}, "idempotency_key": {"web-approve-1"}})
	if approved.Code != http.StatusSeeOther {
		t.Fatalf("web approve = %d %s", approved.Code, approved.Body.String())
	}
	list := webRequest(t, handler, http.MethodGet, "/expenses?status=approved&from=2026-11-01&to=2026-11-30", approverCookie, nil)
	if !strings.Contains(list.Body.String(), "approved") || !strings.Contains(list.Body.String(), "1160.00") {
		t.Fatal("approved web expense missing")
	}
	if !strings.Contains(list.Body.String(), `<a href="/expenses/exp-test-001"><strong>exp-test-001</strong></a></td>`) {
		t.Fatal("expense list does not render a single ID link")
	}
	withoutCSRF := webRequest(t, handler, http.MethodPost, "/expenses/exp-test-001/approve", approverCookie, url.Values{"version": {"4"}})
	if withoutCSRF.Code != http.StatusForbidden {
		t.Fatalf("CSRF-free browser mutation = %d", withoutCSRF.Code)
	}
}

func loginWeb(t *testing.T, handler http.Handler, identity string) *http.Cookie {
	t.Helper()
	response := webRequest(t, handler, http.MethodPost, "/login", nil, url.Values{"identity": {identity}})
	if response.Code != http.StatusSeeOther {
		t.Fatalf("login = %d", response.Code)
	}
	cookies := response.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("login set no session cookie")
	}
	return cookies[0]
}

func webRequest(t *testing.T, handler http.Handler, method, path string, cookie *http.Cookie, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	request := httptest.NewRequest(method, path, body)
	if form != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func extractCSRF(t *testing.T, html string) string {
	t.Helper()
	match := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(html)
	if len(match) != 2 {
		t.Fatalf("CSRF token not found in page: %s", html)
	}
	return match[1]
}
