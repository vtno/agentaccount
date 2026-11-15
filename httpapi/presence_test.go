package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestMixedLineMissingFinancialInputsStayDraftButExplicitZeroCanApprove(t *testing.T) {
	handler := testServer(t)
	var input map[string]any
	if err := json.Unmarshal([]byte(expenseInput), &input); err != nil {
		t.Fatal(err)
	}
	lines := input["lines"].([]any)
	unpriced := map[string]any{}
	for key, value := range lines[0].(map[string]any) {
		unpriced[key] = value
	}
	unpriced["number"] = 3
	unpriced["description"] = "Unpriced service"
	unpriced["quantity"] = "1"
	unpriced["unit_price"] = ""
	unpriced["vat_rate"] = ""
	input["lines"] = append(lines, unpriced)
	encoded, _ := json.Marshal(input)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "", string(encoded))
	if response.Code != http.StatusCreated {
		t.Fatalf("mixed-line create = %d %s", response.Code, response.Body.String())
	}
	lines = expenseFrom(t, body)["lines"].([]any)
	third := lines[2].(map[string]any)
	if third["unit_price"] != "" || third["vat_rate"] != "" || third["unit_price_set"] != false || third["vat_rate_set"] != false {
		t.Fatalf("missing inputs were converted to zero: %+v", third)
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/exp-test-001/submit", "preparer-token", "", `{"expected_version":1}`)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("unpriced submit = %d %s", response.Code, response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/exp-test-001/approve", "approver-token", "", `{"expected_version":1}`)
	if response.Code != http.StatusConflict {
		t.Fatalf("unpriced approve = %d %s", response.Code, response.Body.String())
	}
	unpriced["unit_price"] = "0.00"
	unpriced["vat_rate"] = "0"
	encoded, _ = json.Marshal(input)
	response, body = apiRequest(t, handler, http.MethodPatch, "/api/v1/expenses/exp-test-001", "preparer-token", "", strings.Replace(string(encoded), `"lines":`, `"expected_version":1,"lines":`, 1))
	if response.Code != 200 {
		t.Fatalf("explicit zero update = %d %s", response.Code, response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/exp-test-001/submit", "preparer-token", "", `{"expected_version":2}`)
	if response.Code != 200 {
		t.Fatalf("explicit zero submit = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/exp-test-001/approve", "approver-token", "", `{"expected_version":3}`)
	if response.Code != 200 || expenseFrom(t, body)["totals"].(map[string]any)["gross"] != "1160.00" {
		t.Fatalf("explicit zero approve = %d %s", response.Code, response.Body.String())
	}
	third = expenseFrom(t, body)["lines"].([]any)[2].(map[string]any)
	if third["unit_price"] != "0.00" || third["vat_rate"] != "0.00" || third["unit_price_set"] != true || third["vat_rate_set"] != true {
		t.Fatalf("explicit zero was not preserved: %+v", third)
	}
}
