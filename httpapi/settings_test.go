package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestRealHTTPCompanySettings(t *testing.T) {
	handler := testServer(t)
	response, body := apiRequest(t, handler, http.MethodGet, "/api/v1/settings/company", "preparer-token", "", "")
	if response.Code != http.StatusOK {
		t.Fatalf("company read = %d %s", response.Code, response.Body.String())
	}
	company := body["company"].(map[string]any)
	if body["summary"] != "Company profile for Fictional Buyer Co." || body["web_url"] != "/settings/company" || len(body["next_actions"].([]any)) != 0 {
		t.Fatalf("company discovery = %+v", body)
	}
	if len(company) != 15 || company["company_id"] != "company-test" || company["legal_name"] != "Fictional Buyer Co." ||
		company["currency"] != "THB" || company["time_zone"] != "Asia/Bangkok" || company["output_language"] != "th" ||
		company["version"] != float64(1) || company["include_signature"] != true || company["include_stamp"] != true {
		t.Fatalf("company defaults = %+v", company)
	}
	for _, field := range []string{"created_at", "updated_at"} {
		if _, err := time.Parse(time.RFC3339Nano, company[field].(string)); err != nil {
			t.Fatalf("%s = %q: %v", field, company[field], err)
		}
	}
	if strings.Contains(response.Body.String(), `"version":1.0`) {
		t.Fatalf("version is not an integer: %s", response.Body.String())
	}

	input := `{"legal_name":"Updated Fictional Buyer","address":"99 Fictional Road","tax_id":"0105551111111","branch":"00001","output_language":"en","currency":"THB","time_zone":"Asia/Bangkok","contact_email":"owner@example.test","website":"https://example.test","include_signature":false,"include_stamp":true}`
	response, body = apiRequest(t, handler, http.MethodPatch, "/api/v1/settings/company", "owner-token", "company-update", input[:len(input)-1]+`,"expected_version":1}`)
	if response.Code != http.StatusOK {
		t.Fatalf("company update = %d %s", response.Code, response.Body.String())
	}
	updated := body["company"].(map[string]any)
	actions := body["next_actions"].([]any)
	if len(actions) != 1 || actions[0].(map[string]any)["action"] != "update_company" || actions[0].(map[string]any)["expected_version"] != float64(2) ||
		actions[0].(map[string]any)["href"] != "/api/v1/settings/company" {
		t.Fatalf("company actions = %+v", actions)
	}
	if updated["version"] != float64(2) || updated["legal_name"] != "Updated Fictional Buyer" || updated["contact_email"] != "owner@example.test" || updated["created_at"] != company["created_at"] {
		t.Fatalf("updated company = %+v", updated)
	}
	original := response.Body.String()
	response, replayBody := apiRequest(t, handler, http.MethodPatch, "/api/v1/settings/company", "owner-token", "company-update", input[:len(input)-1]+`,"expected_version":1}`)
	if response.Code != http.StatusOK || response.Body.String() != original || replayBody["company"].(map[string]any)["version"] != float64(2) {
		t.Fatalf("company replay = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPatch, "/api/v1/settings/company", "owner-token", "company-update", input[:len(input)-1]+`,"address":"Changed","expected_version":1}`)
	if response.Code != http.StatusConflict || body["error"].(map[string]any)["current_version"] != float64(2) {
		t.Fatalf("changed replay = %d %+v", response.Code, body)
	}
	response, body = apiRequest(t, handler, http.MethodPatch, "/api/v1/settings/company", "owner-token", "company-stale", input[:len(input)-1]+`,"expected_version":1}`)
	if response.Code != http.StatusConflict || body["error"].(map[string]any)["current_version"] != float64(2) {
		t.Fatalf("stale company = %d %+v", response.Code, body)
	}
	response, _ = apiRequest(t, handler, http.MethodPatch, "/api/v1/settings/company", "preparer-token", "company-role", input[:len(input)-1]+`,"expected_version":2}`)
	if response.Code != http.StatusForbidden {
		t.Fatalf("non-owner update = %d", response.Code)
	}
	response, _ = apiRequest(t, handler, http.MethodGet, "/api/v1/settings/company", "other-token", "", "")
	if response.Code != http.StatusNotFound {
		t.Fatalf("cross-company read = %d", response.Code)
	}
}

func TestRealHTTPNumberingSettings(t *testing.T) {
	handler := testServer(t)
	response, body := apiRequest(t, handler, http.MethodGet, "/api/v1/settings/numbering/purchase_order", "approver-token", "", "")
	if response.Code != http.StatusOK {
		t.Fatalf("numbering read = %d %s", response.Code, response.Body.String())
	}
	numbering := body["numbering"].(map[string]any)
	if body["summary"] != "purchase_order numbering uses prefix PO and next value 1." || body["web_url"] != "/settings/numbering/purchase_order" || len(body["next_actions"].([]any)) != 0 {
		t.Fatalf("numbering discovery = %+v", body)
	}
	if len(numbering) != 11 || numbering["id"] == "" || numbering["company_id"] != "company-test" || numbering["document_type"] != "purchase_order" ||
		numbering["prefix"] != "PO" || numbering["period_rule"] != "monthly" || numbering["next_value"] != float64(1) ||
		numbering["format"] != "prefix-period-sequence" || numbering["format_version"] != float64(1) || numbering["version"] != float64(1) {
		t.Fatalf("numbering defaults = %+v", numbering)
	}
	for _, field := range []string{"created_at", "updated_at"} {
		if _, err := time.Parse(time.RFC3339Nano, numbering[field].(string)); err != nil {
			t.Fatalf("numbering %s = %q: %v", field, numbering[field], err)
		}
	}
	input := `{"expected_version":1,"prefix":"BUY","period_rule":"yearly","next_value":10,"format":"prefix-period-sequence","format_version":1}`
	response, body = apiRequest(t, handler, http.MethodPatch, "/api/v1/settings/numbering/purchase_order", "owner-token", "numbering-forward", input)
	if response.Code != http.StatusOK || body["numbering"].(map[string]any)["version"] != float64(2) || body["numbering"].(map[string]any)["next_value"] != float64(10) ||
		body["numbering"].(map[string]any)["id"] != numbering["id"] || body["numbering"].(map[string]any)["created_at"] != numbering["created_at"] ||
		body["numbering"].(map[string]any)["updated_at"] != "2026-11-15T10:30:00Z" {
		t.Fatalf("numbering update = %d %+v", response.Code, body)
	}
	actions := body["next_actions"].([]any)
	if len(actions) != 1 || actions[0].(map[string]any)["action"] != "update_numbering" || actions[0].(map[string]any)["expected_version"] != float64(2) ||
		actions[0].(map[string]any)["href"] != "/api/v1/settings/numbering/purchase_order" {
		t.Fatalf("numbering actions = %+v", actions)
	}
	original := body
	response, replayed := apiRequest(t, handler, http.MethodPatch, "/api/v1/settings/numbering/purchase_order", "owner-token", "numbering-forward", input)
	if response.Code != http.StatusOK || replayed["numbering"].(map[string]any)["version"] != original["numbering"].(map[string]any)["version"] {
		t.Fatalf("numbering replay = %d %+v", response.Code, replayed)
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders", "preparer-token", "numbering-forward-create", purchaseInput)
	if response.Code != http.StatusCreated {
		t.Fatalf("forward purchase create = %d", response.Code)
	}
	forwardID := body["purchase_order"].(map[string]any)["id"].(string)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+forwardID+"/issue", "preparer-token", "numbering-forward-issue", `{"expected_version":1}`)
	if response.Code != http.StatusOK || body["purchase_order"].(map[string]any)["number"] != "BUY-2026-0010" {
		t.Fatalf("forward issue = %d %+v", response.Code, body)
	}
	response, body = apiRequest(t, handler, http.MethodPatch, "/api/v1/settings/numbering/purchase_order", "owner-token", "numbering-changed", strings.Replace(strings.Replace(input, "BUY", "OTHER", 1), `"expected_version":1`, `"expected_version":2`, 1))
	if response.Code != http.StatusOK {
		t.Fatal("independent update failed")
	}
	response, body = apiRequest(t, handler, http.MethodPatch, "/api/v1/settings/numbering/purchase_order", "owner-token", "numbering-forward", strings.Replace(input, "BUY", "OTHER", 1))
	if response.Code != http.StatusConflict || body["error"].(map[string]any)["current_version"] != float64(3) {
		t.Fatalf("numbering changed replay = %d %+v", response.Code, body)
	}
	response, body = apiRequest(t, handler, http.MethodPatch, "/api/v1/settings/numbering/purchase_order", "owner-token", "numbering-lower", `{"expected_version":3,"prefix":"BUY","period_rule":"yearly","next_value":2,"format":"prefix-period-sequence","format_version":1}`)
	if response.Code != http.StatusOK || body["numbering"].(map[string]any)["next_value"] != float64(2) {
		t.Fatalf("numbering update = %d %+v", response.Code, body)
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders", "preparer-token", "numbering-monotonic-create", purchaseInput)
	if response.Code != http.StatusCreated {
		t.Fatalf("monotonic purchase create = %d", response.Code)
	}
	id := body["purchase_order"].(map[string]any)["id"].(string)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/issue", "preparer-token", "numbering-monotonic-issue", `{"expected_version":1}`)
	if response.Code != http.StatusOK || body["purchase_order"].(map[string]any)["number"] != "BUY-2026-0011" {
		t.Fatalf("monotonic issue = %d %+v", response.Code, body)
	}
	response, _ = apiRequest(t, handler, http.MethodPatch, "/api/v1/settings/numbering/purchase_order", "preparer-token", "numbering-role", input)
	if response.Code != http.StatusForbidden {
		t.Fatalf("numbering role = %d", response.Code)
	}
	response, _ = apiRequest(t, handler, http.MethodGet, "/api/v1/settings/numbering/purchase_order", "other-token", "", "")
	if response.Code != http.StatusNotFound {
		t.Fatalf("numbering isolation = %d", response.Code)
	}
	response, _ = apiRequest(t, handler, http.MethodGet, "/api/v1/settings/numbering/expense", "owner-token", "", "")
	if response.Code != http.StatusNotFound {
		t.Fatalf("valid missing numbering = %d", response.Code)
	}
}

func TestSettingsValidationAndMethods(t *testing.T) {
	handler := testServer(t)
	validCompany := `{"expected_version":1,"legal_name":"Name","address":"Address","tax_id":"0105551111111","branch":"00000","output_language":"en","currency":"THB","time_zone":"Asia/Bangkok","contact_email":"","website":"","include_signature":false,"include_stamp":false}`
	for _, test := range []struct {
		name, method, path, body string
		status                   int
		field                    string
	}{
		{"unknown company", http.MethodPatch, "/api/v1/settings/company", strings.TrimSuffix(validCompany, "}") + `,"company_id":"other"}`, http.StatusBadRequest, ""},
		{"trailing company", http.MethodPatch, "/api/v1/settings/company", validCompany + `{}`, http.StatusBadRequest, ""},
		{"large company", http.MethodPatch, "/api/v1/settings/company", `{"expected_version":1,"legal_name":"` + strings.Repeat("x", 1<<20) + `"}`, http.StatusBadRequest, ""},
		{"currency", http.MethodPatch, "/api/v1/settings/company", strings.Replace(validCompany, "THB", "USD", 1), http.StatusBadRequest, "currency"},
		{"time zone", http.MethodPatch, "/api/v1/settings/company", strings.Replace(validCompany, "Asia/Bangkok", "UTC", 1), http.StatusBadRequest, ""},
		{"unknown numbering", http.MethodPatch, "/api/v1/settings/numbering/purchase_order", `{"expected_version":1,"prefix":"PO","period_rule":"monthly","next_value":1,"format":"prefix-period-sequence","format_version":1,"version":8}`, http.StatusBadRequest, ""},
		{"invalid period", http.MethodPatch, "/api/v1/settings/numbering/purchase_order", `{"expected_version":1,"prefix":"PO","period_rule":"daily","next_value":1,"format":"prefix-period-sequence","format_version":1}`, http.StatusBadRequest, "period_rule"},
		{"invalid next value", http.MethodPatch, "/api/v1/settings/numbering/purchase_order", `{"expected_version":1,"prefix":"PO","period_rule":"monthly","next_value":0,"format":"prefix-period-sequence","format_version":1}`, http.StatusBadRequest, "next_value"},
		{"invalid type", http.MethodGet, "/api/v1/settings/numbering/invoice", "", http.StatusBadRequest, "document_type"},
		{"company method", http.MethodPost, "/api/v1/settings/company", `{}`, http.StatusMethodNotAllowed, ""},
		{"numbering method", http.MethodDelete, "/api/v1/settings/numbering/purchase_order", "", http.StatusMethodNotAllowed, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			response, body := apiRequest(t, handler, test.method, test.path, "owner-token", "validation-"+test.name, test.body)
			if response.Code != test.status {
				t.Fatalf("status = %d, want %d: %s", response.Code, test.status, response.Body.String())
			}
			if test.field != "" {
				failure := body["error"].(map[string]any)
				if failure["field"] != test.field {
					t.Fatalf("error field = %+v, want %q", failure, test.field)
				}
				if _, present := failure["line_index"]; present {
					t.Fatalf("unexpected line index: %+v", failure)
				}
			}
		})
	}
}
