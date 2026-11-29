package httpapi_test

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"agentaccount/accounting"
	"agentaccount/httpapi"
	"agentaccount/party"
	"agentaccount/sqlite"
)

func createSalesActionFixture(t *testing.T, handler http.Handler, key, documentType string) map[string]any {
	t.Helper()
	input := strings.Replace(salesFixture(t, handler), `"type":"quotation"`, `"type":"`+documentType+`"`, 1)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/sales", "preparer-token", key+"-create", input)
	if response.Code != http.StatusCreated {
		t.Fatalf("create action fixture = %d %s", response.Code, response.Body.String())
	}
	return salesFrom(t, body)
}

func issueSalesActionFixture(t *testing.T, handler http.Handler, key, documentType string) map[string]any {
	t.Helper()
	created := createSalesActionFixture(t, handler, key, documentType)
	id := created["id"].(string)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/issue", "preparer-token", key+"-issue", `{"expected_version":1}`)
	if response.Code != http.StatusOK {
		t.Fatalf("issue action fixture = %d %s", response.Code, response.Body.String())
	}
	return salesFrom(t, body)
}

func assertSalesAction(t *testing.T, record map[string]any, index int, action string, version int) {
	t.Helper()
	actions := record["next_actions"].([]any)
	actual := actions[index].(map[string]any)
	if actual["action"] != action || actual["method"] != http.MethodPost || actual["expected_version"] != float64(version) {
		t.Fatalf("next action = %+v, want %s at version %d", actual, action, version)
	}
}

func TestHTTPSalesQuotationIssueAcceptConvertAndReplays(t *testing.T) {
	handler := testServer(t)
	created := createSalesActionFixture(t, handler, "sales-actions-flow", "quotation")
	id := created["id"].(string)
	issueInput := `{"expected_version":1,"number":"QT-CUSTOM-001","reason":"Ready for customer"}`
	response, issuedBody := apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/issue", "preparer-token", "sales-actions-issue", issueInput)
	issued := salesFrom(t, issuedBody)
	if response.Code != http.StatusOK || issued["status"] != "sent" || issued["version"] != float64(2) || issued["number"] != "QT-CUSTOM-001" ||
		issued["totals"].(map[string]any)["gross"] != "1160.00" || len(issued["next_actions"].([]any)) != 0 {
		t.Fatalf("issue quotation = %d %s", response.Code, response.Body.String())
	}
	response, replayedBody := apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/issue", "preparer-token", "sales-actions-issue", issueInput)
	if response.Code != http.StatusOK || !reflect.DeepEqual(replayedBody, issuedBody) {
		t.Fatalf("issue replay = %d %s", response.Code, response.Body.String())
	}
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/issue", "preparer-token", "sales-actions-stale-issue", issueInput)
	if response.Code != http.StatusConflict || errorFrom(t, body)["current_version"] != float64(2) {
		t.Fatalf("stale issue = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/sales/"+id, "approver-token", "", "")
	issued = salesFrom(t, body)
	assertSalesAction(t, issued, 0, "accept", 2)
	assertSalesAction(t, issued, 1, "reject", 2)
	assertSalesAction(t, issued, 2, "void", 2)

	acceptInput := `{"expected_version":2}`
	response, acceptedBody := apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/accept", "approver-token", "sales-actions-accept", acceptInput)
	accepted := salesFrom(t, acceptedBody)
	if response.Code != http.StatusOK || accepted["status"] != "accepted" || accepted["version"] != float64(3) || accepted["accepted_by"] != "user-approver" {
		t.Fatalf("accept = %d %s", response.Code, response.Body.String())
	}
	response, replayedBody = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/accept", "approver-token", "sales-actions-accept", acceptInput)
	if response.Code != http.StatusOK || !reflect.DeepEqual(replayedBody, acceptedBody) {
		t.Fatalf("accept replay = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/sales/"+id, "preparer-token", "", "")
	assertSalesAction(t, salesFrom(t, body), 0, "convert", 3)
	convertInput := `{"expected_version":3}`
	response, convertedBody := apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/convert", "preparer-token", "sales-actions-convert", convertInput)
	converted := salesFrom(t, convertedBody)
	if response.Code != http.StatusCreated || converted["type"] != "invoice" || converted["status"] != "draft" || converted["version"] != float64(1) ||
		converted["source_quotation_id"] != id || converted["number"] != "" || converted["totals"].(map[string]any)["gross"] != "1160.00" {
		t.Fatalf("convert = %d %s", response.Code, response.Body.String())
	}
	response, replayedBody = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/convert", "preparer-token", "sales-actions-convert", convertInput)
	if response.Code != http.StatusCreated || !reflect.DeepEqual(replayedBody, convertedBody) {
		t.Fatalf("convert replay = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+converted["id"].(string)+"/convert", "preparer-token", "sales-actions-invalid-convert", `{"expected_version":1}`)
	if response.Code != http.StatusConflict || errorFrom(t, body)["code"] != "invalid_transition" {
		t.Fatalf("draft conversion state = %d %s", response.Code, response.Body.String())
	}
}

func TestHTTPSalesRejectVoidAuthorizationValidationAndInvalidStates(t *testing.T) {
	handler := testServer(t)
	sent := issueSalesActionFixture(t, handler, "sales-actions-reject", "quotation")
	id := sent["id"].(string)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/reject", "approver-token", "sales-actions-blank-reject", `{"expected_version":2,"reason":" "}`)
	if response.Code != http.StatusBadRequest || errorFrom(t, body)["field"] != "reason" {
		t.Fatalf("blank reject reason = %d %s", response.Code, response.Body.String())
	}
	rejectInput := `{"expected_version":2,"reason":"  Customer declined  "}`
	response, rejectedBody := apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/reject", "approver-token", "sales-actions-reject-original", rejectInput)
	rejected := salesFrom(t, rejectedBody)
	if response.Code != http.StatusOK || rejected["status"] != "rejected" || rejected["rejection_reason"] != "Customer declined" || len(rejected["next_actions"].([]any)) != 0 {
		t.Fatalf("reject = %d %s", response.Code, response.Body.String())
	}
	response, replayedBody := apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/reject", "approver-token", "sales-actions-reject-original", rejectInput)
	if response.Code != http.StatusOK || !reflect.DeepEqual(replayedBody, rejectedBody) {
		t.Fatalf("reject replay = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/reject", "approver-token", "sales-actions-reject-stale", rejectInput)
	if response.Code != http.StatusConflict || errorFrom(t, body)["code"] != "conflict" {
		t.Fatalf("stale reject = %d %s", response.Code, response.Body.String())
	}

	invoice := issueSalesActionFixture(t, handler, "sales-actions-void", "invoice")
	invoiceID := invoice["id"].(string)
	if invoice["status"] != "issued" {
		t.Fatalf("invoice issue = %+v", invoice)
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+invoiceID+"/void", "approver-token", "sales-actions-blank-void", `{"expected_version":2,"reason":" "}`)
	if response.Code != http.StatusBadRequest || errorFrom(t, body)["field"] != "reason" {
		t.Fatalf("blank void reason = %d %s", response.Code, response.Body.String())
	}
	voidInput := `{"expected_version":2,"reason":"Cancelled before delivery"}`
	response, voidedBody := apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+invoiceID+"/void", "approver-token", "sales-actions-void-original", voidInput)
	voided := salesFrom(t, voidedBody)
	if response.Code != http.StatusOK || voided["status"] != "void" || voided["void_reason"] != "Cancelled before delivery" ||
		voided["totals"].(map[string]any)["gross"] != "1160.00" {
		t.Fatalf("void = %d %s", response.Code, response.Body.String())
	}
	response, replayedBody = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+invoiceID+"/void", "approver-token", "sales-actions-void-original", voidInput)
	if response.Code != http.StatusOK || !reflect.DeepEqual(replayedBody, voidedBody) {
		t.Fatalf("void replay = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+invoiceID+"/void", "approver-token", "sales-actions-void-invalid", `{"expected_version":3,"reason":"Again"}`)
	if response.Code != http.StatusConflict || errorFrom(t, body)["code"] != "invalid_transition" {
		t.Fatalf("second void = %d %s", response.Code, response.Body.String())
	}

	for _, test := range []struct {
		name, path, token, input string
		status                   int
		code                     string
	}{
		{"preparer accept", "/accept", "preparer-token", `{"expected_version":2}`, http.StatusForbidden, "permission_denied"},
		{"preparer reject", "/reject", "preparer-token", rejectInput, http.StatusForbidden, "permission_denied"},
		{"preparer void", "/void", "preparer-token", voidInput, http.StatusForbidden, "permission_denied"},
		{"approver convert", "/convert", "approver-token", `{"expected_version":2}`, http.StatusForbidden, "permission_denied"},
		{"approver issue", "/issue", "approver-token", `{"expected_version":2}`, http.StatusForbidden, "permission_denied"},
		{"cross-company void", "/void", "other-approver-token", voidInput, http.StatusNotFound, "not_found"},
	} {
		t.Run(test.name, func(t *testing.T) {
			response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+test.path, test.token, "sales-actions-auth-"+test.name, test.input)
			if response.Code != test.status || errorFrom(t, body)["code"] != test.code {
				t.Fatalf("%s = %d %s", test.name, response.Code, response.Body.String())
			}
		})
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/accept", "approver-token", "sales-actions-invalid-accept", `{"expected_version":3}`)
	if response.Code != http.StatusConflict || errorFrom(t, body)["code"] != "invalid_transition" {
		t.Fatalf("rejected accept = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+invoiceID+"/void", "approver-token", "sales-actions-bad-version", `{"expected_version":"3"}`)
	if response.Code != http.StatusBadRequest || errorFrom(t, body)["field"] != "expected_version" {
		t.Fatalf("typed action input = %d %s", response.Code, response.Body.String())
	}
	for _, action := range []string{"issue", "accept", "reject", "convert", "void"} {
		for _, key := range []string{"", "   "} {
			response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/"+action, "owner-token", key, `{"expected_version":3,"reason":"Reason"}`)
			detail := errorFrom(t, body)
			if response.Code != http.StatusBadRequest || detail["code"] != "validation_failed" || detail["field"] != "idempotency_key" {
				t.Fatalf("%s with key %q = %d %s", action, key, response.Code, response.Body.String())
			}
		}
	}
}

func TestHTTPSalesDraftsWithoutCompanyProfile(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"preparer-token": {UserID: "preparer", CompanyID: "company-without-profile", Role: party.RolePreparer},
	})
	server, err := httpapi.NewWithServices(httpapi.Services{Sales: accounting.NewSales(store, testClock{}, &testIDs{}), Auth: auth})
	if err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/sales", "preparer-token", "without-profile-create", `{"type":"quotation"}`)
	if response.Code != http.StatusCreated {
		t.Fatalf("create without profile = %d %s", response.Code, response.Body.String())
	}
	created := salesFrom(t, body)
	if actions := created["next_actions"].([]any); len(actions) != 1 || actions[0].(map[string]any)["action"] != "update" {
		t.Fatalf("create actions without profile = %+v", actions)
	}
	id := created["id"].(string)
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/sales/"+id, "preparer-token", "", "")
	if response.Code != http.StatusOK || salesFrom(t, body)["id"] != id {
		t.Fatalf("get without profile = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/sales", "preparer-token", "", "")
	if response.Code != http.StatusOK || body["count"] != float64(1) {
		t.Fatalf("list without profile = %d %s", response.Code, response.Body.String())
	}
}
