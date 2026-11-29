package httpapi_test

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func assertPurchaseAction(t *testing.T, value any, action, method, href string, version int) {
	t.Helper()
	actual, ok := value.(map[string]any)
	if !ok || actual["action"] != action || actual["method"] != method || actual["href"] != href || actual["expected_version"] != float64(version) {
		t.Fatalf("action = %+v, want %s %s %s at version %d", value, method, href, action, version)
	}
}

func issuePurchaseHTTP(t *testing.T, handler http.Handler, key, number string) map[string]any {
	t.Helper()
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders", "preparer-token", key+"-create", purchaseInput)
	if response.Code != http.StatusCreated {
		t.Fatalf("create fixture = %d %s", response.Code, response.Body.String())
	}
	id := purchaseFrom(t, body)["id"].(string)
	input := fmt.Sprintf(`{"expected_version":1,"number":%q}`, number)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/issue", "preparer-token", key+"-issue", input)
	if response.Code != http.StatusOK {
		t.Fatalf("issue fixture = %d %s", response.Code, response.Body.String())
	}
	return purchaseFrom(t, body)
}

func TestHTTPPurchaseNextActionsUseDomainAvailability(t *testing.T) {
	handler := testServer(t)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders", "preparer-token", "actions-availability-incomplete", `{}`)
	if response.Code != http.StatusCreated {
		t.Fatalf("create incomplete draft = %d %s", response.Code, response.Body.String())
	}
	incomplete := purchaseFrom(t, body)
	actions := incomplete["next_actions"].([]any)
	if len(actions) != 1 {
		t.Fatalf("incomplete draft actions = %+v", actions)
	}
	assertPurchaseAction(t, actions[0], "update", http.MethodPatch, "/api/v1/purchase-orders/"+incomplete["id"].(string), 1)

	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders", "preparer-token", "actions-availability-ready", purchaseInput)
	if response.Code != http.StatusCreated {
		t.Fatalf("create issueable draft = %d %s", response.Code, response.Body.String())
	}
	ready := purchaseFrom(t, body)
	id := ready["id"].(string)
	actions = ready["next_actions"].([]any)
	if len(actions) != 2 {
		t.Fatalf("issueable draft actions = %+v", actions)
	}
	assertPurchaseAction(t, actions[0], "update", http.MethodPatch, "/api/v1/purchase-orders/"+id, 1)
	assertPurchaseAction(t, actions[1], "issue", http.MethodPost, "/api/v1/purchase-orders/"+id+"/issue", 1)

	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/issue", "preparer-token", "actions-availability-issue", `{"expected_version":1}`)
	if response.Code != http.StatusOK {
		t.Fatalf("issue availability fixture = %d %s", response.Code, response.Body.String())
	}
	partialInput := `{"expected_version":2,"receipt_date":"2026-11-15","lines":[{"line_number":1,"quantity":"0.5"}]}`
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/receipts", "preparer-token", "actions-availability-partial", partialInput)
	if response.Code != http.StatusCreated {
		t.Fatalf("partial receiving = %d %s", response.Code, response.Body.String())
	}
	actions = purchaseFrom(t, body)["next_actions"].([]any)
	if len(actions) != 1 {
		t.Fatalf("partially received order actions = %+v", actions)
	}
	assertPurchaseAction(t, actions[0], "receive", http.MethodPost, "/api/v1/purchase-orders/"+id+"/receipts", 3)

	finalInput := `{"expected_version":3,"receipt_date":"2026-11-16","lines":[{"line_number":1,"quantity":"1.5"},{"line_number":2,"quantity":"1"}]}`
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/receipts", "preparer-token", "actions-availability-final", finalInput)
	if response.Code != http.StatusCreated {
		t.Fatalf("final receiving = %d %s", response.Code, response.Body.String())
	}
	remaining := body["remaining_quantities"].([]any)
	if remaining[0].(map[string]any)["quantity"] != "0" || remaining[1].(map[string]any)["quantity"] != "0" {
		t.Fatalf("fully received remaining quantities = %+v", remaining)
	}
	if actions := purchaseFrom(t, body)["next_actions"].([]any); len(actions) != 0 {
		t.Fatalf("fully received preparer actions = %+v", actions)
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id, "approver-token", "", "")
	actions = purchaseFrom(t, body)["next_actions"].([]any)
	if response.Code != http.StatusOK || len(actions) != 2 {
		t.Fatalf("fully received approver actions = %d %+v", response.Code, actions)
	}
	assertPurchaseAction(t, actions[0], "close", http.MethodPost, "/api/v1/purchase-orders/"+id+"/close", 4)
	assertPurchaseAction(t, actions[1], "void", http.MethodPost, "/api/v1/purchase-orders/"+id+"/void", 4)
}

func TestHTTPPurchaseReceiveCloseFlowAndOriginalReplays(t *testing.T) {
	handler := testServer(t)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders", "preparer-token", "actions-flow-create", purchaseInput)
	if response.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", response.Code, response.Body.String())
	}
	id := purchaseFrom(t, body)["id"].(string)
	issueInput := `{"expected_version":1,"reason":"  Ready to order  "}`
	response, issuedBody := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/issue", "preparer-token", "actions-flow-issue", issueInput)
	issued := purchaseFrom(t, issuedBody)
	if response.Code != http.StatusOK || issued["status"] != "issued" || issued["version"] != float64(2) || issued["number"] != "PO-202611-0001" ||
		issued["issued_by"] != "user-preparer" || issued["issued_at"] != "2026-11-15T10:30:00Z" {
		t.Fatalf("automatic issue = %d %s", response.Code, response.Body.String())
	}
	actions := issued["next_actions"].([]any)
	if len(actions) != 1 {
		t.Fatalf("preparer issued actions = %+v", actions)
	}
	assertPurchaseAction(t, actions[0], "receive", http.MethodPost, "/api/v1/purchase-orders/"+id+"/receipts", 2)

	response, replayedIssueBody := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/issue", "preparer-token", "actions-flow-issue", issueInput)
	if response.Code != http.StatusOK || !reflect.DeepEqual(replayedIssueBody, issuedBody) {
		t.Fatalf("issue replay = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/issue", "preparer-token", "actions-flow-issue", `{"expected_version":1,"number":"PO-CHANGED","reason":"Ready to order"}`)
	detail := errorFrom(t, body)
	if response.Code != http.StatusConflict || detail["code"] != "conflict" || detail["current_status"] != "issued" || detail["current_version"] != float64(2) {
		t.Fatalf("changed issue replay = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/issue", "preparer-token", "actions-flow-stale-issue", issueInput)
	detail = errorFrom(t, body)
	if response.Code != http.StatusConflict || detail["code"] != "conflict" || detail["current_status"] != "issued" || detail["current_version"] != float64(2) {
		t.Fatalf("stale issue = %d %s", response.Code, response.Body.String())
	}

	firstInput := `{
		"expected_version":2,"receipt_date":"2026-11-15","warehouse":"คลังกรุงเทพ","note":"Partial delivery / รับสินค้าบางส่วน",
		"lines":[{"line_number":1,"quantity":"0.75","warehouse":"A-01"},{"line_number":2,"quantity":"0.25"}]
	}`
	response, firstBody := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/receipts", "preparer-token", "actions-flow-receive-first", firstInput)
	if response.Code != http.StatusCreated {
		t.Fatalf("first receipt = %d %s", response.Code, response.Body.String())
	}
	receipt, ok := firstBody["goods_receipt"].(map[string]any)
	if !ok || !strings.HasPrefix(receipt["id"].(string), "exp-test-") || receipt["company_id"] != "company-test" || receipt["purchase_order_id"] != id ||
		receipt["version"] != float64(1) || receipt["status"] != "received" || receipt["receipt_date"] != "2026-11-15" ||
		receipt["warehouse"] != "คลังกรุงเทพ" || receipt["note"] != "Partial delivery / รับสินค้าบางส่วน" ||
		receipt["created_by"] != "user-preparer" || receipt["created_at"] != "2026-11-15T10:30:00Z" || receipt["updated_at"] != "2026-11-15T10:30:00Z" {
		t.Fatalf("generated goods receipt = %+v", firstBody["goods_receipt"])
	}
	supplier := receipt["supplier"].(map[string]any)
	if supplier["supplier_id"] != "sup-001" || supplier["legal_name"] != "บริษัท จำลอง จำกัด" || supplier["tax_id"] != "0105559999999" ||
		supplier["branch"] != "สำนักงานใหญ่" || supplier["address"] != "1 Fictional Road, Bangkok" {
		t.Fatalf("receipt supplier snapshot = %+v", supplier)
	}
	receiptLines := receipt["lines"].([]any)
	if len(receiptLines) != 2 || receiptLines[0].(map[string]any)["line_number"] != float64(1) ||
		receiptLines[0].(map[string]any)["quantity"] != "0.75" || receiptLines[0].(map[string]any)["warehouse"] != "A-01" ||
		receiptLines[1].(map[string]any)["line_number"] != float64(2) || receiptLines[1].(map[string]any)["quantity"] != "0.25" {
		t.Fatalf("receipt lines = %+v", receiptLines)
	}
	firstOrder := purchaseFrom(t, firstBody)
	if firstOrder["version"] != float64(3) || len(firstOrder["receipts"].([]any)) != 1 || !reflect.DeepEqual(firstOrder["receipts"].([]any)[0], receipt) {
		t.Fatalf("first receiving order/history = %+v", firstOrder)
	}
	remaining := firstBody["remaining_quantities"].([]any)
	if len(remaining) != 2 || remaining[0].(map[string]any)["line_number"] != float64(1) || remaining[0].(map[string]any)["quantity"] != "1.25" ||
		remaining[1].(map[string]any)["line_number"] != float64(2) || remaining[1].(map[string]any)["quantity"] != "0.75" {
		t.Fatalf("first remaining quantities = %+v", remaining)
	}

	changedReceipt := strings.Replace(firstInput, `"quantity":"0.75"`, `"quantity":"0.5"`, 1)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/receipts", "preparer-token", "actions-flow-receive-first", changedReceipt)
	detail = errorFrom(t, body)
	if response.Code != http.StatusConflict || detail["code"] != "conflict" || detail["current_version"] != float64(3) {
		t.Fatalf("changed receipt replay = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/receipts", "preparer-token", "actions-flow-stale-receipt", firstInput)
	detail = errorFrom(t, body)
	if response.Code != http.StatusConflict || detail["code"] != "conflict" || detail["current_status"] != "issued" || detail["current_version"] != float64(3) {
		t.Fatalf("stale receipt = %d %s", response.Code, response.Body.String())
	}

	secondInput := `{"expected_version":3,"receipt_date":"2026-11-16","lines":[{"line_number":1,"quantity":"0.25","warehouse":"A-02"}]}`
	response, secondBody := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/receipts", "preparer-token", "actions-flow-receive-second", secondInput)
	if response.Code != http.StatusCreated {
		t.Fatalf("second receipt = %d %s", response.Code, response.Body.String())
	}
	secondOrder := purchaseFrom(t, secondBody)
	secondReceipt := secondBody["goods_receipt"].(map[string]any)
	if secondOrder["version"] != float64(4) || len(secondOrder["receipts"].([]any)) != 2 || secondReceipt["id"] == receipt["id"] ||
		!reflect.DeepEqual(secondOrder["receipts"].([]any)[1], secondReceipt) {
		t.Fatalf("multiple receipt history = %+v", secondBody)
	}
	remaining = secondBody["remaining_quantities"].([]any)
	if remaining[0].(map[string]any)["quantity"] != "1" || remaining[1].(map[string]any)["quantity"] != "0.75" {
		t.Fatalf("second remaining quantities = %+v", remaining)
	}

	response, replayedFirstBody := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/receipts", "preparer-token", "actions-flow-receive-first", firstInput)
	if response.Code != http.StatusCreated || !reflect.DeepEqual(replayedFirstBody, firstBody) {
		t.Fatalf("original first receipt replay = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id, "owner-token", "", "")
	ownerOrder := purchaseFrom(t, body)
	actions = ownerOrder["next_actions"].([]any)
	if response.Code != http.StatusOK || len(actions) != 3 {
		t.Fatalf("owner issued actions = %d %+v", response.Code, actions)
	}
	assertPurchaseAction(t, actions[0], "close", http.MethodPost, "/api/v1/purchase-orders/"+id+"/close", 4)
	assertPurchaseAction(t, actions[1], "void", http.MethodPost, "/api/v1/purchase-orders/"+id+"/void", 4)
	assertPurchaseAction(t, actions[2], "receive", http.MethodPost, "/api/v1/purchase-orders/"+id+"/receipts", 4)

	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/close", "preparer-token", "actions-flow-close-denied", `{"expected_version":4,"reason":"Not allowed"}`)
	if response.Code != http.StatusForbidden || errorFrom(t, body)["code"] != "permission_denied" {
		t.Fatalf("preparer close = %d %s", response.Code, response.Body.String())
	}
	closeInput := `{"expected_version":4,"reason":"  Receiving complete for this order  "}`
	response, closedBody := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/close", "approver-token", "actions-flow-close", closeInput)
	closed := purchaseFrom(t, closedBody)
	if response.Code != http.StatusOK || closed["status"] != "closed" || closed["version"] != float64(5) || closed["closed_by"] != "user-approver" ||
		closed["close_reason"] != "Receiving complete for this order" || closed["closed_at"] != "2026-11-15T10:30:00Z" ||
		len(closed["receipts"].([]any)) != 2 || len(closed["next_actions"].([]any)) != 0 {
		t.Fatalf("close = %d %s", response.Code, response.Body.String())
	}
	response, replayedCloseBody := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/close", "approver-token", "actions-flow-close", closeInput)
	if response.Code != http.StatusOK || !reflect.DeepEqual(replayedCloseBody, closedBody) {
		t.Fatalf("close replay = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/close", "approver-token", "actions-flow-close", `{"expected_version":4,"reason":"Changed"}`)
	if response.Code != http.StatusConflict || errorFrom(t, body)["code"] != "conflict" || errorFrom(t, body)["current_version"] != float64(5) {
		t.Fatalf("changed close replay = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/close", "approver-token", "actions-flow-stale-close", closeInput)
	if response.Code != http.StatusConflict || errorFrom(t, body)["code"] != "conflict" || errorFrom(t, body)["current_version"] != float64(5) {
		t.Fatalf("stale close = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/reports/approved-expenses", "approver-token", "", "")
	if response.Code != http.StatusOK || body["report"].(map[string]any)["count"] != float64(0) {
		t.Fatalf("purchase flow created approved expenses = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/payables", "approver-token", "", "")
	if response.Code != http.StatusOK || body["total"] != float64(0) {
		t.Fatalf("purchase flow created payables/payments = %d %s", response.Code, response.Body.String())
	}
}

func TestHTTPPurchaseExplicitNumberVoidAndOriginalReplay(t *testing.T) {
	handler := testServer(t)
	issued := issuePurchaseHTTP(t, handler, "actions-void", "PO-CUSTOM-0042")
	if issued["number"] != "PO-CUSTOM-0042" || issued["version"] != float64(2) {
		t.Fatalf("explicit issue = %+v", issued)
	}
	id := issued["id"].(string)
	voidInput := `{"expected_version":2,"reason":"Supplier cancelled / ซัพพลายเออร์ยกเลิก"}`
	response, voidedBody := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/void", "approver-token", "actions-void-original", voidInput)
	voided := purchaseFrom(t, voidedBody)
	if response.Code != http.StatusOK || voided["status"] != "void" || voided["version"] != float64(3) || voided["number"] != "PO-CUSTOM-0042" ||
		voided["voided_by"] != "user-approver" || voided["void_reason"] != "Supplier cancelled / ซัพพลายเออร์ยกเลิก" ||
		voided["voided_at"] != "2026-11-15T10:30:00Z" || len(voided["next_actions"].([]any)) != 0 {
		t.Fatalf("void = %d %s", response.Code, response.Body.String())
	}
	response, replayedBody := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/void", "approver-token", "actions-void-original", voidInput)
	if response.Code != http.StatusOK || !reflect.DeepEqual(replayedBody, voidedBody) {
		t.Fatalf("void replay = %d %s", response.Code, response.Body.String())
	}
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/void", "approver-token", "actions-void-original", `{"expected_version":2,"reason":"Changed"}`)
	if response.Code != http.StatusConflict || errorFrom(t, body)["code"] != "conflict" || errorFrom(t, body)["current_status"] != "void" || errorFrom(t, body)["current_version"] != float64(3) {
		t.Fatalf("changed void replay = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/void", "approver-token", "actions-void-stale", voidInput)
	if response.Code != http.StatusConflict || errorFrom(t, body)["code"] != "conflict" || errorFrom(t, body)["current_version"] != float64(3) {
		t.Fatalf("stale void = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/void", "approver-token", "actions-void-invalid", `{"expected_version":3,"reason":"Too late"}`)
	if response.Code != http.StatusConflict || errorFrom(t, body)["code"] != "invalid_transition" || errorFrom(t, body)["current_status"] != "void" {
		t.Fatalf("second void = %d %s", response.Code, response.Body.String())
	}
}

func TestHTTPPurchaseActionValidationAuthorizationAndIsolation(t *testing.T) {
	handler := testServer(t)
	issued := issuePurchaseHTTP(t, handler, "actions-auth", "PO-AUTH-001")
	id := issued["id"].(string)
	base := "/api/v1/purchase-orders/" + id
	issueInput := `{"expected_version":2,"number":"PO-DENIED"}`
	receiptInput := `{"expected_version":2,"receipt_date":"2026-11-15","lines":[{"line_number":1,"quantity":"0.5"}]}`
	transitionInput := `{"expected_version":2,"reason":"Complete"}`
	for _, test := range []struct {
		name, path, token, input string
		status                   int
		code                     string
	}{
		{"anonymous issue", "/issue", "", issueInput, http.StatusUnauthorized, "authentication_required"},
		{"approver issue", "/issue", "approver-token", issueInput, http.StatusForbidden, "permission_denied"},
		{"approver receive", "/receipts", "approver-token", receiptInput, http.StatusForbidden, "permission_denied"},
		{"preparer close", "/close", "preparer-token", transitionInput, http.StatusForbidden, "permission_denied"},
		{"preparer void", "/void", "preparer-token", transitionInput, http.StatusForbidden, "permission_denied"},
		{"cross-company issue", "/issue", "other-token", issueInput, http.StatusNotFound, "not_found"},
		{"cross-company receive", "/receipts", "other-token", receiptInput, http.StatusNotFound, "not_found"},
		{"cross-company close", "/close", "other-approver-token", transitionInput, http.StatusNotFound, "not_found"},
		{"cross-company void", "/void", "other-approver-token", transitionInput, http.StatusNotFound, "not_found"},
		{"missing close", "/close", "approver-token", transitionInput, http.StatusNotFound, "not_found"},
		{"old receive route", "/receive", "preparer-token", receiptInput, http.StatusNotFound, "not_found"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := base + test.path
			if test.name == "missing close" {
				path = "/api/v1/purchase-orders/missing/close"
			}
			response, body := apiRequest(t, handler, http.MethodPost, path, test.token, "actions-auth-"+test.name, test.input)
			if response.Code != test.status || errorFrom(t, body)["code"] != test.code {
				t.Fatalf("%s = %d %s", test.name, response.Code, response.Body.String())
			}
		})
	}

	for _, action := range []string{"close", "void"} {
		response, body := apiRequest(t, handler, http.MethodPost, base+"/"+action, "approver-token", "actions-empty-"+action, `{"expected_version":2,"reason":" "}`)
		detail := errorFrom(t, body)
		if response.Code != http.StatusBadRequest || detail["code"] != "validation_failed" || detail["field"] != "reason" {
			t.Fatalf("blank %s reason = %d %s", action, response.Code, response.Body.String())
		}
	}
	response, body := apiRequest(t, handler, http.MethodPost, base+"/issue", "preparer-token", "actions-reissue", `{"expected_version":2}`)
	if response.Code != http.StatusConflict || errorFrom(t, body)["code"] != "invalid_transition" || errorFrom(t, body)["current_version"] != float64(2) {
		t.Fatalf("second issue = %d %s", response.Code, response.Body.String())
	}

	for _, test := range []struct {
		name, input, field string
		line               int
	}{
		{"numeric quantity", `{"expected_version":2,"receipt_date":"2026-11-15","lines":[{"line_number":1,"quantity":1}]}`, "quantity", 0},
		{"string line number", `{"expected_version":2,"receipt_date":"2026-11-15","lines":[{"line_number":"1","quantity":"1"}]}`, "line_number", 0},
		{"invalid decimal", `{"expected_version":2,"receipt_date":"2026-11-15","lines":[{"line_number":1,"quantity":"many"}]}`, "quantity", 0},
		{"over receipt", `{"expected_version":2,"receipt_date":"2026-11-15","lines":[{"line_number":1,"quantity":"2.000001"}]}`, "quantity", 0},
		{"unknown line", `{"expected_version":2,"receipt_date":"2026-11-15","lines":[{"line_number":99,"quantity":"1"}]}`, "line_number", 0},
		{"missing date", `{"expected_version":2,"lines":[{"line_number":1,"quantity":"1"}]}`, "receipt_date", -1},
		{"empty lines", `{"expected_version":2,"receipt_date":"2026-11-15","lines":[]}`, "lines", -1},
		{"string version", `{"expected_version":"2","receipt_date":"2026-11-15","lines":[{"line_number":1,"quantity":"1"}]}`, "expected_version", -1},
		{"numeric date", `{"expected_version":2,"receipt_date":20261115,"lines":[{"line_number":1,"quantity":"1"}]}`, "receipt_date", -1},
	} {
		t.Run(test.name, func(t *testing.T) {
			response, body := apiRequest(t, handler, http.MethodPost, base+"/receipts", "preparer-token", "actions-invalid-"+test.name, test.input)
			detail := errorFrom(t, body)
			lineIndex, hasLineIndex := detail["line_index"]
			if response.Code != http.StatusBadRequest || detail["code"] != "validation_failed" || detail["field"] != test.field ||
				(test.line >= 0 && (!hasLineIndex || lineIndex != float64(test.line))) || (test.line < 0 && hasLineIndex) {
				t.Fatalf("%s = %d %s", test.name, response.Code, response.Body.String())
			}
		})
	}

	maliciousID := strings.Replace(receiptInput, `"expected_version":2,`, `"expected_version":2,"id":"client-selected","company_id":"company-other",`, 1)
	response, body = apiRequest(t, handler, http.MethodPost, base+"/receipts", "preparer-token", "actions-client-id", maliciousID)
	if response.Code != http.StatusBadRequest || errorFrom(t, body)["code"] != "invalid_json" {
		t.Fatalf("caller-selected receipt identity accepted = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, base, "preparer-token", "", "")
	if response.Code != http.StatusOK || len(purchaseFrom(t, body)["receipts"].([]any)) != 0 {
		t.Fatalf("failed commands mutated purchase = %d %s", response.Code, response.Body.String())
	}
}
