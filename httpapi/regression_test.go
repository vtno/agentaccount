package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestWebEditPreservesMoreThanFiveLines(t *testing.T) {
	handler := testServer(t)
	input := sixLineInput(t)
	response, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "", input)
	if response.Code != http.StatusCreated {
		t.Fatalf("create six lines = %d %s", response.Code, response.Body.String())
	}
	cookie := loginWeb(t, handler, "demo-preparer")
	editor := webRequest(t, handler, http.MethodGet, "/expenses/exp-test-001/edit", cookie, nil)
	if !strings.Contains(editor.Body.String(), `name="line_5_description"`) {
		t.Fatal("sixth line is missing from editor")
	}
	form := url.Values{
		"csrf": {extractCSRF(t, editor.Body.String())}, "idempotency_key": {"six-line-update"}, "version": {"1"},
		"supplier_id": {"sup-001"}, "supplier_name": {"บริษัท ตัวอย่าง จำกัด"}, "supplier_tax_id": {"0105550000000"}, "supplier_branch": {"00000"},
		"document_date": {"2026-11-14"}, "supplier_document_number": {"BILL-042"}, "withholding_rate": {"3"},
	}
	for i := range 6 {
		form.Set(fmt.Sprintf("line_%d_description", i), fmt.Sprintf("Line %d", i+1))
		form.Set(fmt.Sprintf("line_%d_category", i), "SOFTWARE|Software")
		form.Set(fmt.Sprintf("line_%d_quantity", i), "1")
		form.Set(fmt.Sprintf("line_%d_unit", i), "item")
		form.Set(fmt.Sprintf("line_%d_unit_price", i), "100.00")
		form.Set(fmt.Sprintf("line_%d_discount", i), "0.00")
		form.Set(fmt.Sprintf("line_%d_vat_treatment", i), "excluded")
		form.Set(fmt.Sprintf("line_%d_vat_rate", i), "7")
	}
	updated := webRequest(t, handler, http.MethodPost, "/expenses/exp-test-001/edit", cookie, form)
	if updated.Code != http.StatusSeeOther {
		t.Fatalf("six-line update = %d %s", updated.Code, updated.Body.String())
	}
	_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/expenses/exp-test-001", "preparer-token", "", "")
	record := expenseFrom(t, body)
	if len(record["lines"].([]any)) != 6 || record["totals"].(map[string]any)["gross"] != "642.00" {
		t.Fatalf("six-line update was truncated: %+v", record)
	}
}

func TestPartialDraftAPIRoundTripAndStrictSubmission(t *testing.T) {
	handler := testServer(t)
	partial := `{"supplier":{"supplier_id":"","legal_name":"","tax_id":"","branch":"","address":""},"document_date":"","supplier_document_number":"","project":"","reference":"","remarks":"","internal_notes":"","withholding_rate":"","lines":[{"number":1,"description":"Description only","category_code":"","category_name":"","quantity":"","unit":"","unit_price":"","discount":"","vat_treatment":"","vat_rate":""}]}`
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "", partial)
	if response.Code != http.StatusCreated {
		t.Fatalf("partial create = %d %s", response.Code, response.Body.String())
	}
	record := expenseFrom(t, body)
	if record["document_date"] != "" || record["totals"].(map[string]any)["gross"] != "0.00" {
		t.Fatalf("partial response = %+v", record)
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/expenses/exp-test-001", "preparer-token", "", "")
	if response.Code != 200 || expenseFrom(t, body)["document_date"] != "" || len(expenseFrom(t, body)["lines"].([]any)) != 1 {
		t.Fatalf("partial round trip = %d %+v", response.Code, body)
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/exp-test-001/submit", "preparer-token", "", `{"expected_version":1}`)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("partial submit = %d %s", response.Code, response.Body.String())
	}
}

func TestNextActionsRespectActorAndSelfApproval(t *testing.T) {
	handler := testServer(t)
	_, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "", expenseInput)
	_, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/exp-test-001/submit", "preparer-token", "", `{"expected_version":1}`)
	_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/expenses/exp-test-001", "preparer-token", "", "")
	if actions := expenseFrom(t, body)["next_actions"].([]any); len(actions) != 0 {
		t.Fatalf("preparer received approval actions: %+v", actions)
	}
	_, body = apiRequest(t, handler, http.MethodGet, "/api/v1/expenses/exp-test-001", "approver-token", "", "")
	actions := expenseFrom(t, body)["next_actions"].([]any)
	if len(actions) != 2 || actions[0].(map[string]any)["action"] != "approve" || actions[1].(map[string]any)["action"] != "reject" {
		t.Fatalf("independent approver actions = %+v", actions)
	}
	_, body = apiRequest(t, handler, http.MethodGet, "/api/v1/expenses/exp-test-001", "self-token", "", "")
	actions = expenseFrom(t, body)["next_actions"].([]any)
	if len(actions) != 1 || actions[0].(map[string]any)["action"] != "reject" {
		t.Fatalf("self-approver actions = %+v", actions)
	}
}

func TestAPIListPaginationMetadataAndWebControls(t *testing.T) {
	handler := testServer(t)
	for i, project := range []string{"Project X", "Project X", "Project Y"} {
		var input map[string]any
		if err := json.Unmarshal([]byte(expenseInput), &input); err != nil {
			t.Fatal(err)
		}
		input["project"] = project
		input["supplier_document_number"] = fmt.Sprintf("LIST-%d", i+1)
		encoded, _ := json.Marshal(input)
		response, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "", string(encoded))
		if response.Code != http.StatusCreated {
			t.Fatal(response.Body.String())
		}
	}
	response, body := apiRequest(t, handler, http.MethodGet, "/api/v1/expenses?party=sup-001&project=Project+X&sort=document_date_asc&page=2&page_size=1", "preparer-token", "", "")
	if response.Code != 200 || body["total"] != float64(2) || body["total_pages"] != float64(2) || body["page"] != float64(2) || body["count"] != float64(1) {
		t.Fatalf("paginated list = %d %+v", response.Code, body)
	}
	cookie := loginWeb(t, handler, "demo-preparer")
	page := webRequest(t, handler, http.MethodGet, "/expenses?party=sup-001&project=Project+X&page=1&page_size=1", cookie, nil)
	for _, control := range []string{`name="party"`, `name="project"`, `name="sort"`, `name="page_size"`, `rel="next"`} {
		if !strings.Contains(page.Body.String(), control) {
			t.Errorf("web list missing %s", control)
		}
	}
}

func TestEditorShowsSummaryAndFieldError(t *testing.T) {
	handler := testServer(t)
	cookie := loginWeb(t, handler, "demo-preparer")
	page := webRequest(t, handler, http.MethodGet, "/expenses/new", cookie, nil)
	form := url.Values{"csrf": {extractCSRF(t, page.Body.String())}, "idempotency_key": {"invalid-line"}, "document_date": {""}, "withholding_rate": {"0"},
		"line_0_description": {"Bad quantity"}, "line_0_category": {"SOFTWARE|Software"}, "line_0_quantity": {"-1"}, "line_0_unit": {"item"}, "line_0_unit_price": {"100.00"}, "line_0_discount": {"0"}, "line_0_vat_treatment": {"excluded"}, "line_0_vat_rate": {"7"}}
	response := webRequest(t, handler, http.MethodPost, "/expenses", cookie, form)
	if !strings.Contains(response.Body.String(), `role="alert"`) || !strings.Contains(response.Body.String(), `id="error-line_0_quantity"`) || !strings.Contains(response.Body.String(), `aria-invalid="true"`) {
		t.Fatalf("inline validation missing: %s", response.Body.String())
	}
}

func sixLineInput(t *testing.T) string {
	t.Helper()
	var input map[string]any
	if err := json.Unmarshal([]byte(expenseInput), &input); err != nil {
		t.Fatal(err)
	}
	lines := input["lines"].([]any)
	for i := 3; i <= 6; i++ {
		line := map[string]any{}
		for key, value := range lines[0].(map[string]any) {
			line[key] = value
		}
		line["number"] = i
		line["description"] = fmt.Sprintf("Additional line %d", i)
		lines = append(lines, line)
	}
	input["lines"] = lines
	encoded, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}
