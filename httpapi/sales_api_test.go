package httpapi_test

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const salesInput = `{
  "type":"quotation",
  "customer":{"customer_id":"cus-001","legal_name":"บริษัท ลูกค้าจำลอง จำกัด","tax_id":"0105558888888","branch":"00000","address":"1 Fictional Road","email":"customer@example.test","phone":"021234567"},
  "document_date":"2026-11-14","due_date":"2026-11-30","project_id":"project-001","reference":"QT-REF-042","remarks":"Fictional sale","internal_notes":"Internal only","withholding_rate":"3",
  "lines":[
    {"number":1,"description":"เวิร์กช็อปวางแผน","category_code":"SERVICES","category_name":"Services","quantity":"2","unit":"day","unit_price":"500.00","discount":"0.00","vat_treatment":"excluded","vat_rate":"7"},
    {"number":2,"description":"คู่มือพิมพ์","category_code":"SUPPLIES","category_name":"Supplies","quantity":"1","unit":"book","unit_price":"100.00","discount":"10.00","vat_treatment":"none","vat_rate":"0"}
  ]
}`

func salesFixture(t *testing.T, handler http.Handler) string {
	t.Helper()
	contact := `{"role":"customer","legal_name":"บริษัท ลูกค้าจำลอง จำกัด","display_name":"Fictional Customer","tax_id":"0105558888888","branch":"00000","address":"1 Fictional Road","email":"customer@example.test","phone":"021234567","default_payment_terms":""}`
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/contacts", "preparer-token", "sales-customer", contact)
	if response.Code != http.StatusCreated {
		t.Fatalf("create customer = %d %s", response.Code, response.Body.String())
	}
	id := body["contact"].(map[string]any)["id"].(string)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/projects", "preparer-token", "sales-project", `{"name":"Fictional Project","code":"SALES","active":true}`)
	if response.Code != http.StatusCreated {
		t.Fatalf("create project = %d %s", response.Code, response.Body.String())
	}
	projectID := body["project"].(map[string]any)["id"].(string)
	return strings.NewReplacer(`"customer_id":"cus-001"`, `"customer_id":"`+id+`"`, `"project_id":"project-001"`, `"project_id":"`+projectID+`"`).Replace(salesInput)
}

func salesFrom(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	record, ok := body["sales_document"].(map[string]any)
	if !ok {
		t.Fatalf("missing sales_document: %+v", body)
	}
	return record
}

func salesUpdateInput(input string, version int) string {
	return strings.Replace(input, `"lines":`, fmt.Sprintf(`"expected_version":%d,"lines":`, version), 1)
}

func TestHTTPSalesDraftLifecycleReplayAndStableJSON(t *testing.T) {
	handler := testServer(t)
	salesInput := salesFixture(t, handler)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/sales", "preparer-token", "sales-create-1", salesInput)
	if response.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", response.Code, response.Body.String())
	}
	created := salesFrom(t, body)
	if created["id"] != "exp-test-003" || created["company_id"] != "company-test" || created["type"] != "quotation" ||
		created["number"] != "" || created["version"] != float64(1) || created["status"] != "draft" ||
		created["project_id"] != "exp-test-002" || created["created_at"] != "2026-11-15T10:30:00Z" {
		t.Fatalf("sales identity = %+v", created)
	}
	if _, exists := created["web_url"]; exists {
		t.Fatalf("draft exposed a dead web URL: %+v", created)
	}
	customer := created["customer"].(map[string]any)
	if customer["legal_name"] != "บริษัท ลูกค้าจำลอง จำกัด" || customer["email"] != "customer@example.test" || customer["phone"] != "021234567" {
		t.Fatalf("customer = %+v", customer)
	}
	lines := created["lines"].([]any)
	firstLine := lines[0].(map[string]any)
	if len(lines) != 2 || firstLine["quantity"] != "2" || firstLine["unit_price"] != "500.00" || firstLine["gross"] != "1070.00" {
		t.Fatalf("sales lines = %+v", lines)
	}
	totals := created["totals"].(map[string]any)
	if totals["subtotal"] != "1100.00" || totals["discount"] != "10.00" || totals["taxable_base"] != "1090.00" ||
		totals["vat"] != "70.00" || totals["gross"] != "1160.00" || totals["withholding"] != "32.70" || totals["net"] != "1127.30" {
		t.Fatalf("sales totals = %+v", totals)
	}
	actions := created["next_actions"].([]any)
	if len(actions) != 1 || actions[0].(map[string]any)["action"] != "update" || actions[0].(map[string]any)["href"] != "/api/v1/sales/exp-test-003" {
		t.Fatalf("draft actions = %+v", actions)
	}

	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales", "preparer-token", "sales-create-1", salesInput)
	if response.Code != http.StatusCreated || !reflect.DeepEqual(salesFrom(t, body), created) {
		t.Fatalf("create replay = %d %s", response.Code, response.Body.String())
	}
	conflicting := strings.Replace(salesInput, `"reference":"QT-REF-042"`, `"reference":"QT-REF-CHANGED"`, 1)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales", "preparer-token", "sales-create-1", conflicting)
	if response.Code != http.StatusConflict || errorFrom(t, body)["code"] != "conflict" {
		t.Fatalf("create conflict = %d %s", response.Code, response.Body.String())
	}

	updateInput := salesUpdateInput(salesInput, 1)
	updateInput = strings.Replace(updateInput, `"reference":"QT-REF-042"`, `"reference":"QT-REF-UPDATED"`, 1)
	updateInput = strings.Replace(updateInput, `"quantity":"2"`, `"quantity":"1.5"`, 1)
	response, body = apiRequest(t, handler, http.MethodPatch, "/api/v1/sales/exp-test-003", "preparer-token", "sales-update-1", updateInput)
	updated := salesFrom(t, body)
	if response.Code != http.StatusOK || updated["version"] != float64(2) || updated["reference"] != "QT-REF-UPDATED" || updated["totals"].(map[string]any)["gross"] != "892.50" {
		t.Fatalf("update = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPatch, "/api/v1/sales/exp-test-003", "preparer-token", "sales-update-1", updateInput)
	if response.Code != http.StatusOK || !reflect.DeepEqual(salesFrom(t, body), updated) {
		t.Fatalf("update replay = %d %s", response.Code, response.Body.String())
	}
	conflictingUpdate := strings.Replace(updateInput, `"remarks":"Fictional sale"`, `"remarks":"Changed"`, 1)
	response, body = apiRequest(t, handler, http.MethodPatch, "/api/v1/sales/exp-test-003", "preparer-token", "sales-update-1", conflictingUpdate)
	if response.Code != http.StatusConflict || errorFrom(t, body)["code"] != "conflict" {
		t.Fatalf("update conflict = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPatch, "/api/v1/sales/exp-test-003", "preparer-token", "sales-stale-1", salesUpdateInput(salesInput, 1))
	detail := errorFrom(t, body)
	if response.Code != http.StatusConflict || detail["current_status"] != "draft" || detail["current_version"] != float64(2) {
		t.Fatalf("stale update = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/sales/exp-test-003", "approver-token", "", "")
	fetched := salesFrom(t, body)
	if response.Code != http.StatusOK || fetched["version"] != float64(2) || len(fetched["next_actions"].([]any)) != 0 {
		t.Fatalf("approver get = %d %s", response.Code, response.Body.String())
	}
}

func TestHTTPSalesListAuthorizationValidationAndRouting(t *testing.T) {
	handler := testServer(t)
	salesInput := salesFixture(t, handler)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/sales", "preparer-token", "sales-auth-original", salesInput)
	created := salesFrom(t, body)
	id := created["id"].(string)
	invoiceInput := strings.Replace(salesInput, `"type":"quotation"`, `"type":"invoice"`, 1)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales", "preparer-token", "sales-invoice", invoiceInput)
	if response.Code != http.StatusCreated || salesFrom(t, body)["type"] != "invoice" {
		t.Fatalf("invoice create = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/sales?type=quotation", "preparer-token", "", "")
	if response.Code != http.StatusOK || body["count"] != float64(1) || body["sales_documents"].([]any)[0].(map[string]any)["id"] != id {
		t.Fatalf("quotation list = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/sales", "other-token", "", "")
	if response.Code != http.StatusOK || body["count"] != float64(0) {
		t.Fatalf("cross-company list = %d %s", response.Code, response.Body.String())
	}

	for _, test := range []struct {
		method, path, token, body string
		status                    int
		code                      string
	}{
		{http.MethodGet, "/api/v1/sales", "", "", http.StatusUnauthorized, "authentication_required"},
		{http.MethodGet, "/api/v1/sales?type=receipt", "preparer-token", "", http.StatusBadRequest, "validation_failed"},
		{http.MethodPost, "/api/v1/sales", "approver-token", salesInput, http.StatusForbidden, "permission_denied"},
		{http.MethodPatch, "/api/v1/sales/" + id, "approver-token", salesUpdateInput(salesInput, 1), http.StatusForbidden, "permission_denied"},
		{http.MethodGet, "/api/v1/sales/" + id, "other-token", "", http.StatusNotFound, "not_found"},
		{http.MethodGet, "/api/v1/sales/missing", "preparer-token", "", http.StatusNotFound, "not_found"},
		{http.MethodPut, "/api/v1/sales", "preparer-token", "", http.StatusMethodNotAllowed, "method_not_allowed"},
		{http.MethodPost, "/api/v1/sales/" + id + "/issue", "preparer-token", `{}`, http.StatusNotFound, "not_found"},
		{http.MethodPost, "/api/v1/sales/" + id + "/accept", "preparer-token", `{}`, http.StatusNotFound, "not_found"},
	} {
		response, body = apiRequest(t, handler, test.method, test.path, test.token, "", test.body)
		if response.Code != test.status || errorFrom(t, body)["code"] != test.code {
			t.Fatalf("%s %s = %d %s", test.method, test.path, response.Code, response.Body.String())
		}
	}

	numericMoney := strings.Replace(salesInput, `"unit_price":"500.00"`, `"unit_price":500.00`, 1)
	negativeQuantity := strings.Replace(salesInput, `"quantity":"2"`, `"quantity":"-1"`, 1)
	invalidDate := strings.Replace(salesInput, `"document_date":"2026-11-14"`, `"document_date":"14/11/2026"`, 1)
	malicious := strings.TrimSuffix(salesInput, "}") + `,"actor":{"role":"owner"}}`
	for _, test := range []struct {
		input, code, field string
		lineIndex          any
	}{
		{malicious, "invalid_json", "", nil},
		{numericMoney, "validation_failed", "unit_price", float64(0)},
		{negativeQuantity, "validation_failed", "quantity", float64(0)},
		{invalidDate, "validation_failed", "document_date", nil},
	} {
		response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales", "preparer-token", "", test.input)
		detail := errorFrom(t, body)
		if response.Code != http.StatusBadRequest || detail["code"] != test.code ||
			(test.field != "" && detail["field"] != test.field) || (test.lineIndex != nil && detail["line_index"] != test.lineIndex) {
			t.Fatalf("validation = %d %s", response.Code, response.Body.String())
		}
	}
}
