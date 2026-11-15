package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/httpapi"
	"agentaccount/party"
	"agentaccount/sqlite"
)

type testClock struct{}

func (testClock) Now() time.Time { return time.Date(2026, 11, 15, 10, 30, 0, 0, time.UTC) }

type testIDs struct{ n int }

func (g *testIDs) NewID() (string, error) { g.n++; return fmt.Sprintf("exp-test-%03d", g.n), nil }

func testServer(t *testing.T) http.Handler {
	t.Helper()
	store, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"preparer-token": {UserID: "user-preparer", CompanyID: "company-test", Role: party.RolePreparer},
		"approver-token": {UserID: "user-approver", CompanyID: "company-test", Role: party.RoleApprover},
		"self-token":     {UserID: "user-preparer", CompanyID: "company-test", Role: party.RoleApprover},
		"other-token":    {UserID: "user-other", CompanyID: "company-other", Role: party.RolePreparer},
		"demo-preparer":  {UserID: "user-preparer", CompanyID: "company-test", Role: party.RolePreparer},
		"demo-approver":  {UserID: "user-approver", CompanyID: "company-test", Role: party.RoleApprover},
	})
	service := accounting.NewExpenses(store, testClock{}, &testIDs{})
	server, err := httpapi.New(service, auth)
	if err != nil {
		t.Fatal(err)
	}
	return server.Handler()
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
	if len(record["next_actions"].([]any)) != 2 {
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
