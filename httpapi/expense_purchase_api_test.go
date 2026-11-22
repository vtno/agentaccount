package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func createIssuedPurchaseForExpenseLink(t *testing.T, handler http.Handler, token, key string) map[string]any {
	t.Helper()
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders", token, key, purchaseInput)
	if response.Code != http.StatusCreated {
		t.Fatalf("create purchase = %d %s", response.Code, response.Body.String())
	}
	order := purchaseFrom(t, body)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+order["id"].(string)+"/issue", token, key+"-issue", fmt.Sprintf(`{"expected_version":1,"number":%q}`, "PO-"+key))
	if response.Code != http.StatusOK {
		t.Fatalf("issue purchase = %d %s", response.Code, response.Body.String())
	}
	return purchaseFrom(t, body)
}

func expenseInputWithPurchase(t *testing.T, purchaseOrderID string, supplier map[string]any) string {
	t.Helper()
	var input map[string]any
	if err := json.Unmarshal([]byte(expenseInput), &input); err != nil {
		t.Fatal(err)
	}
	input["purchase_order_id"] = purchaseOrderID
	if supplier != nil {
		input["supplier"] = supplier
	}
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func actionNamed(t *testing.T, record map[string]any, name string) map[string]any {
	t.Helper()
	for _, value := range record["next_actions"].([]any) {
		action := value.(map[string]any)
		if action["action"] == name {
			return action
		}
	}
	t.Fatalf("next action %q missing: %+v", name, record["next_actions"])
	return nil
}

func TestHTTPExpenseCreateLinkedCopiesSupplierAndReturnsRelationship(t *testing.T) {
	handler := testServer(t)
	order := createIssuedPurchaseForExpenseLink(t, handler, "preparer-token", "linked-create-po")
	input := expenseInputWithPurchase(t, order["id"].(string), map[string]any{"supplier_id": "", "legal_name": "", "tax_id": "", "branch": "", "address": ""})
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "linked-create", input)
	if response.Code != http.StatusCreated {
		t.Fatalf("linked create = %d %s", response.Code, response.Body.String())
	}
	created := expenseFrom(t, body)
	if created["purchase_order_id"] != order["id"] || created["purchase_order_url"] != "/purchases/"+order["id"].(string) || !reflect.DeepEqual(created["supplier"], order["supplier"]) {
		t.Fatalf("linked create response = %+v", created)
	}
	actionNamed(t, created, "link_purchase")
	unlink := actionNamed(t, created, "unlink_purchase")
	if unlink["method"] != http.MethodPut || unlink["href"] != "/api/v1/expenses/"+created["id"].(string)+"/purchase-order" || unlink["expected_version"] != float64(1) {
		t.Fatalf("unlink action = %+v", unlink)
	}
	updateInput := strings.Replace(input, `"lines":`, `"expected_version":1,"lines":`, 1)
	response, body = apiRequest(t, handler, http.MethodPatch, "/api/v1/expenses/"+created["id"].(string), "preparer-token", "linked-update", updateInput)
	if response.Code != http.StatusOK || expenseFrom(t, body)["purchase_order_id"] != order["id"] || expenseFrom(t, body)["version"] != float64(2) {
		t.Fatalf("linked update = %d %s", response.Code, response.Body.String())
	}
	created = expenseFrom(t, body)
	for _, path := range []string{"/api/v1/expenses/" + created["id"].(string), "/api/v1/expenses"} {
		response, body = apiRequest(t, handler, http.MethodGet, path, "preparer-token", "", "")
		if response.Code != http.StatusOK {
			t.Fatalf("read %s = %d", path, response.Code)
		}
		if path == "/api/v1/expenses" {
			created = body["expenses"].([]any)[0].(map[string]any)
		} else {
			created = expenseFrom(t, body)
		}
		if created["purchase_order_id"] != order["id"] || created["purchase_order_url"] != "/purchases/"+order["id"].(string) {
			t.Fatalf("read lost relationship: %+v", created)
		}
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/expenses/"+created["id"].(string), "approver-token", "", "")
	if response.Code != http.StatusOK || len(expenseFrom(t, body)["next_actions"].([]any)) != 0 {
		t.Fatalf("approver draft actions = %d %s", response.Code, response.Body.String())
	}
}

func TestHTTPExpenseDedicatedLinkRelinkUnlinkRejectedAndOriginalReplay(t *testing.T) {
	handler := testServer(t)
	first := createIssuedPurchaseForExpenseLink(t, handler, "preparer-token", "dedicated-first")
	second := createIssuedPurchaseForExpenseLink(t, handler, "preparer-token", "dedicated-second")
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "dedicated-create", expenseInput)
	if response.Code != http.StatusCreated {
		t.Fatal(response.Body.String())
	}
	created := expenseFrom(t, body)
	id := created["id"].(string)
	path := "/api/v1/expenses/" + id + "/purchase-order"
	linkInput := fmt.Sprintf(`{"expected_version":1,"purchase_order_id":%q}`, first["id"])
	response, originalBody := apiRequest(t, handler, http.MethodPut, path, "preparer-token", "dedicated-link", linkInput)
	if response.Code != http.StatusOK {
		t.Fatalf("link = %d %s", response.Code, response.Body.String())
	}
	original := expenseFrom(t, originalBody)
	if original["version"] != float64(2) || original["purchase_order_id"] != first["id"] {
		t.Fatalf("linked = %+v", original)
	}
	response, body = apiRequest(t, handler, http.MethodPut, path, "preparer-token", "dedicated-relink", fmt.Sprintf(`{"expected_version":2,"purchase_order_id":%q}`, second["id"]))
	if response.Code != http.StatusOK || expenseFrom(t, body)["purchase_order_id"] != second["id"] || expenseFrom(t, body)["version"] != float64(3) {
		t.Fatalf("relink = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPut, path, "preparer-token", "dedicated-link", linkInput)
	if response.Code != http.StatusOK || !reflect.DeepEqual(expenseFrom(t, body), original) {
		t.Fatalf("original link replay = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPut, path, "preparer-token", "dedicated-link", fmt.Sprintf(`{"expected_version":1,"purchase_order_id":%q}`, second["id"]))
	if response.Code != http.StatusConflict || errorFrom(t, body)["code"] != "conflict" {
		t.Fatalf("changed link replay = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPut, path, "preparer-token", "dedicated-unlink", `{"expected_version":3,"purchase_order_id":""}`)
	if response.Code != http.StatusOK || expenseFrom(t, body)["purchase_order_id"] != "" || expenseFrom(t, body)["version"] != float64(4) {
		t.Fatalf("unlink = %d %s", response.Code, response.Body.String())
	}
	if _, present := expenseFrom(t, body)["purchase_order_url"]; present {
		t.Fatalf("unlinked response retained URL: %+v", expenseFrom(t, body))
	}
	response, body = apiRequest(t, handler, http.MethodPut, path, "preparer-token", "dedicated-relink-again", fmt.Sprintf(`{"expected_version":4,"purchase_order_id":%q}`, second["id"]))
	if response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/"+id+"/submit", "preparer-token", "dedicated-submit", `{"expected_version":5}`)
	if response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/"+id+"/reject", "approver-token", "dedicated-reject", `{"expected_version":6,"reason":"Correct relationship"}`)
	if response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/expenses/"+id, "preparer-token", "", "")
	if response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}
	actionNamed(t, expenseFrom(t, body), "link_purchase")
	actionNamed(t, expenseFrom(t, body), "unlink_purchase")
	response, body = apiRequest(t, handler, http.MethodPut, path, "preparer-token", "dedicated-rejected-unlink", `{"expected_version":7,"purchase_order_id":""}`)
	if response.Code != http.StatusOK || expenseFrom(t, body)["status"] != "draft" || expenseFrom(t, body)["purchase_order_id"] != "" {
		t.Fatalf("rejected unlink = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/expenses/"+id+"/audit", "preparer-token", "", "")
	if response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}
	var linkEvents int
	for _, value := range body["audit_events"].([]any) {
		event := value.(map[string]any)
		if event["action"] == "expense.link_purchase" {
			linkEvents++
			if event["before"] == nil || event["after"] == nil {
				t.Fatalf("link audit lacks material state: %+v", event)
			}
		}
	}
	if linkEvents != 5 {
		t.Fatalf("link audit events = %d", linkEvents)
	}
}

func TestHTTPExpenseLinkValidationAuthorizationAndApprovedTotal(t *testing.T) {
	handler := testServer(t)
	order := createIssuedPurchaseForExpenseLink(t, handler, "preparer-token", "link-validation")
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "link-validation-create", expenseInput)
	if response.Code != http.StatusCreated {
		t.Fatal(response.Body.String())
	}
	id := expenseFrom(t, body)["id"].(string)
	path := "/api/v1/expenses/" + id + "/purchase-order"
	for _, test := range []struct {
		name, token, key, input string
		status                  int
		code                    string
	}{
		{name: "strict JSON", token: "preparer-token", key: "strict", input: `{"expected_version":1,"purchase_order_id":"x","company_id":"other"}`, status: http.StatusBadRequest, code: "invalid_json"},
		{name: "stale", token: "preparer-token", key: "stale", input: fmt.Sprintf(`{"expected_version":0,"purchase_order_id":%q}`, order["id"]), status: http.StatusConflict, code: "conflict"},
		{name: "missing PO", token: "preparer-token", key: "missing", input: `{"expected_version":1,"purchase_order_id":"missing"}`, status: http.StatusBadRequest, code: "validation_failed"},
		{name: "role", token: "approver-token", key: "role", input: fmt.Sprintf(`{"expected_version":1,"purchase_order_id":%q}`, order["id"]), status: http.StatusForbidden, code: "permission_denied"},
		{name: "company", token: "other-token", key: "company", input: fmt.Sprintf(`{"expected_version":1,"purchase_order_id":%q}`, order["id"]), status: http.StatusNotFound, code: "not_found"},
	} {
		t.Run(test.name, func(t *testing.T) {
			response, body := apiRequest(t, handler, http.MethodPut, path, test.token, test.key, test.input)
			if response.Code != test.status || errorFrom(t, body)["code"] != test.code {
				t.Fatalf("response = %d %s", response.Code, response.Body.String())
			}
		})
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders", "preparer-token", "draft-link-po", purchaseInput)
	if response.Code != http.StatusCreated {
		t.Fatal(response.Body.String())
	}
	draftPO := purchaseFrom(t, body)
	response, body = apiRequest(t, handler, http.MethodPut, path, "preparer-token", "draft-state", fmt.Sprintf(`{"expected_version":1,"purchase_order_id":%q}`, draftPO["id"]))
	if response.Code != http.StatusBadRequest || errorFrom(t, body)["field"] != "purchase_order_id" {
		t.Fatalf("draft PO link = %d %s", response.Code, response.Body.String())
	}
	mismatched := strings.Replace(purchaseInput, `"supplier_id":"sup-001"`, `"supplier_id":"sup-other"`, 1)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders", "preparer-token", "mismatch-po", mismatched)
	if response.Code != http.StatusCreated {
		t.Fatal(response.Body.String())
	}
	mismatchID := purchaseFrom(t, body)["id"].(string)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+mismatchID+"/issue", "preparer-token", "mismatch-issue", `{"expected_version":1,"number":"PO-MISMATCH"}`)
	if response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPut, path, "preparer-token", "mismatch-link", fmt.Sprintf(`{"expected_version":1,"purchase_order_id":%q}`, mismatchID))
	if response.Code != http.StatusBadRequest || errorFrom(t, body)["field"] != "purchase_order_id" {
		t.Fatalf("supplier mismatch = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPut, path, "preparer-token", "valid-link", fmt.Sprintf(`{"expected_version":1,"purchase_order_id":%q}`, order["id"]))
	if response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/"+id+"/submit", "preparer-token", "linked-submit", `{"expected_version":2}`)
	if response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPut, path, "preparer-token", "submitted-link", `{"expected_version":3,"purchase_order_id":""}`)
	if response.Code != http.StatusConflict || errorFrom(t, body)["code"] != "invalid_transition" {
		t.Fatalf("submitted link = %d %s", response.Code, response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/"+id+"/approve", "approver-token", "linked-approve", `{"expected_version":3}`)
	if response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPut, path, "preparer-token", "approved-link", `{"expected_version":4,"purchase_order_id":""}`)
	if response.Code != http.StatusConflict || errorFrom(t, body)["code"] != "invalid_transition" {
		t.Fatalf("approved link = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/reports/approved-expenses", "approver-token", "", "")
	report := body["report"].(map[string]any)
	if response.Code != http.StatusOK || report["count"] != float64(1) || report["totals"].(map[string]any)["gross"] != "1160.00" {
		t.Fatalf("approved total = %d %+v", response.Code, report)
	}
}
