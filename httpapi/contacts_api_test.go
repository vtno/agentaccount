package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestRealHTTPContactsListCreateAndIdempotency(t *testing.T) {
	handler := testServer(t)
	input := `{"role":"supplier","legal_name":"Fictional Supplier Co.","display_name":"Zulu Supplier","tax_id":"0105551111111","branch":"00000","address":"1 Fictional Road","email":"supplier@example.test","phone":"02-000-0000","default_payment_terms":"30 days"}`
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/contacts", "preparer-token", "contact-create-1", input)
	if response.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", response.Code, response.Body.String())
	}
	contact := body["contact"].(map[string]any)
	if len(contact) != 14 || contact["id"] != "exp-test-001" || contact["company_id"] != "company-test" || contact["role"] != "supplier" ||
		contact["legal_name"] != "Fictional Supplier Co." || contact["default_payment_terms"] != "30 days" || contact["version"] != float64(1) {
		t.Fatalf("created contact = %+v", contact)
	}
	if _, present := contact["web_url"]; present {
		t.Fatalf("contact exposes an unimplemented web URL: %+v", contact)
	}
	for _, field := range []string{"created_at", "updated_at"} {
		if _, err := time.Parse(time.RFC3339Nano, contact[field].(string)); err != nil {
			t.Fatalf("%s = %q: %v", field, contact[field], err)
		}
	}
	original := response.Body.String()
	response, replayed := apiRequest(t, handler, http.MethodPost, "/api/v1/contacts", "preparer-token", "contact-create-1", input)
	if response.Code != http.StatusCreated || response.Body.String() != original || replayed["contact"].(map[string]any)["id"] != contact["id"] {
		t.Fatalf("replay = %d %s", response.Code, response.Body.String())
	}
	response, failure := apiRequest(t, handler, http.MethodPost, "/api/v1/contacts", "preparer-token", "contact-create-1", strings.Replace(input, "Fictional Supplier", "Changed Supplier", 1))
	if response.Code != http.StatusConflict || failure["error"].(map[string]any)["code"] != "conflict" {
		t.Fatalf("changed replay = %d %+v", response.Code, failure)
	}

	customer := `{"role":"customer","legal_name":"Alpha Customer Co.","display_name":"Alpha Customer","tax_id":"","branch":"","address":"","email":"","phone":"","default_payment_terms":""}`
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/contacts", "owner-token", "contact-create-2", customer)
	if response.Code != http.StatusCreated {
		t.Fatalf("owner create = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/contacts", "approver-token", "", "")
	contacts := body["contacts"].([]any)
	if response.Code != http.StatusOK || body["count"] != float64(2) || len(contacts) != 2 ||
		contacts[0].(map[string]any)["display_name"] != "Alpha Customer" || contacts[1].(map[string]any)["id"] != contact["id"] {
		t.Fatalf("list = %d %+v", response.Code, body)
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/contacts", "other-token", "", "")
	if response.Code != http.StatusOK || body["count"] != float64(0) || len(body["contacts"].([]any)) != 0 {
		t.Fatalf("cross-company list = %d %+v", response.Code, body)
	}
}

func TestRealHTTPContactsAuthorizationValidationAndMethods(t *testing.T) {
	handler := testServer(t)
	for _, test := range []struct {
		name, method, token, body string
		status                    int
		field                     string
	}{
		{name: "anonymous", method: http.MethodGet, status: http.StatusUnauthorized},
		{name: "create role", method: http.MethodPost, token: "approver-token", body: `{}`, status: http.StatusForbidden},
		{name: "invalid role", method: http.MethodPost, token: "preparer-token", body: `{"role":"vendor","legal_name":"Name"}`, status: http.StatusBadRequest, field: "role"},
		{name: "missing name", method: http.MethodPost, token: "preparer-token", body: `{"role":"both","legal_name":" "}`, status: http.StatusBadRequest, field: "legal_name"},
		{name: "unknown field", method: http.MethodPost, token: "preparer-token", body: `{"role":"customer","legal_name":"Name","company_id":"other"}`, status: http.StatusBadRequest},
		{name: "trailing JSON", method: http.MethodPost, token: "preparer-token", body: `{}{}`, status: http.StatusBadRequest},
		{name: "method", method: http.MethodPatch, token: "preparer-token", body: `{}`, status: http.StatusMethodNotAllowed},
	} {
		t.Run(test.name, func(t *testing.T) {
			response, body := apiRequest(t, handler, test.method, "/api/v1/contacts", test.token, "validation-"+test.name, test.body)
			if response.Code != test.status {
				t.Fatalf("status = %d, want %d: %s", response.Code, test.status, response.Body.String())
			}
			if test.field != "" && body["error"].(map[string]any)["field"] != test.field {
				t.Fatalf("error = %+v, want field %q", body, test.field)
			}
		})
	}
}
