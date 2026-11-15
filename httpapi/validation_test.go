package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestEditorTransportErrorsRenderAtTheirFields(t *testing.T) {
	for _, test := range []struct {
		name, field, value, errorID string
	}{
		{"withholding rate", "withholding_rate", "bad", "error-withholding_rate"},
		{"unit price", "line_0_unit_price", "bad", "error-line_0_unit_price"},
		{"discount", "line_0_discount", "bad", "error-line_0_discount"},
		{"VAT rate", "line_0_vat_rate", "bad", "error-line_0_vat_rate"},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := testServer(t)
			cookie := loginWeb(t, handler, "demo-preparer")
			page := webRequest(t, handler, http.MethodGet, "/expenses/new", cookie, nil)
			form := url.Values{
				"csrf": {extractCSRF(t, page.Body.String())}, "idempotency_key": {"invalid-" + test.field}, "withholding_rate": {"0"},
				"line_0_present": {"1"}, "line_0_description": {"Invalid field"}, "line_0_category": {"SOFTWARE|Software"},
				"line_0_quantity": {"1"}, "line_0_unit": {"item"}, "line_0_unit_price": {"100.00"},
				"line_0_discount": {"0"}, "line_0_vat_treatment": {"excluded"}, "line_0_vat_rate": {"7"},
			}
			form.Set(test.field, test.value)
			response := webRequest(t, handler, http.MethodPost, "/expenses", cookie, form)
			if !strings.Contains(response.Body.String(), `id="`+test.errorID+`"`) || !strings.Contains(response.Body.String(), `aria-describedby="`+test.errorID+`"`) {
				t.Fatalf("field error %s missing: %s", test.errorID, response.Body.String())
			}
		})
	}
}

func TestBoostedEditorGetReturnsFullPage(t *testing.T) {
	handler := testServer(t)
	cookie := loginWeb(t, handler, "demo-preparer")
	request := httptest.NewRequest(http.MethodGet, "/expenses/new", nil)
	request.AddCookie(cookie)
	request.Header.Set("HX-Request", "true")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if !strings.Contains(response.Body.String(), `class="nav"`) || !strings.Contains(response.Body.String(), `id="expense-editor"`) {
		t.Fatalf("boosted GET returned a fragment instead of the full page: %s", response.Body.String())
	}
}

func TestDomainValidationErrorsRenderAtActualFields(t *testing.T) {
	for _, test := range []struct {
		name, field, value, errorID string
	}{
		{"negative withholding", "withholding_rate", "-1", "error-withholding_rate"},
		{"negative quantity", "line_0_quantity", "-1", "error-line_0_quantity"},
		{"negative unit price", "line_0_unit_price", "-1", "error-line_0_unit_price"},
		{"negative discount", "line_0_discount", "-1", "error-line_0_discount"},
		{"invalid VAT treatment", "line_0_vat_treatment", "invalid", "error-line_0_vat_treatment"},
		{"negative VAT rate", "line_0_vat_rate", "-1", "error-line_0_vat_rate"},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := testServer(t)
			cookie := loginWeb(t, handler, "demo-preparer")
			page := webRequest(t, handler, http.MethodGet, "/expenses/new", cookie, nil)
			form := validEditorForm(extractCSRF(t, page.Body.String()))
			form.Set(test.field, test.value)
			response := webRequest(t, handler, http.MethodPost, "/expenses", cookie, form)
			assertInlineError(t, response.Body.String(), test.errorID)
		})
	}
}

func TestSubmissionValidationReopensEditorAtMissingFields(t *testing.T) {
	for _, test := range []struct {
		name, field, errorID string
	}{
		{"supplier document number", "supplier_document_number", "error-supplier_document_number"},
		{"unit", "line_0_unit", "error-line_0_unit"},
		{"unit price presence", "line_0_unit_price", "error-line_0_unit_price"},
		{"VAT treatment", "line_0_vat_treatment", "error-line_0_vat_treatment"},
		{"VAT rate presence", "line_0_vat_rate", "error-line_0_vat_rate"},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := testServer(t)
			cookie := loginWeb(t, handler, "demo-preparer")
			page := webRequest(t, handler, http.MethodGet, "/expenses/new", cookie, nil)
			form := validEditorForm(extractCSRF(t, page.Body.String()))
			form.Set(test.field, "")
			created := webRequest(t, handler, http.MethodPost, "/expenses", cookie, form)
			if created.Code != http.StatusSeeOther {
				t.Fatalf("partial create = %d %s", created.Code, created.Body.String())
			}
			detail := webRequest(t, handler, http.MethodGet, created.Header().Get("Location"), cookie, nil)
			submitted := webRequest(t, handler, http.MethodPost, "/expenses/exp-test-001/submit", cookie, url.Values{
				"csrf": {extractCSRF(t, detail.Body.String())}, "version": {"1"}, "idempotency_key": {"submit-missing-" + test.field},
			})
			assertInlineError(t, submitted.Body.String(), test.errorID)
		})
	}
}

func TestAPIValidationIncludesStructuredFieldIdentity(t *testing.T) {
	handler := testServer(t)
	var input map[string]any
	if err := json.Unmarshal([]byte(expenseInput), &input); err != nil {
		t.Fatal(err)
	}
	input["lines"].([]any)[0].(map[string]any)["discount"] = "-1"
	encoded, _ := json.Marshal(input)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "", string(encoded))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("negative discount = %d %s", response.Code, response.Body.String())
	}
	errorDetail := body["error"].(map[string]any)
	if errorDetail["field"] != "discount" || errorDetail["line_index"] != float64(0) {
		t.Fatalf("structured line error = %+v", errorDetail)
	}
	input["lines"].([]any)[0].(map[string]any)["discount"] = "0"
	input["supplier_document_number"] = ""
	encoded, _ = json.Marshal(input)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "", string(encoded))
	if response.Code != http.StatusCreated {
		t.Fatal(response.Body.String())
	}
	id := expenseFrom(t, body)["id"].(string)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/"+id+"/submit", "preparer-token", "", `{"expected_version":1}`)
	errorDetail = body["error"].(map[string]any)
	if response.Code != http.StatusBadRequest || errorDetail["field"] != "supplier_document_number" {
		t.Fatalf("structured supplier error = %d %+v", response.Code, errorDetail)
	}
	if _, present := errorDetail["line_index"]; present {
		t.Fatalf("expense-level error unexpectedly has a line index: %+v", errorDetail)
	}
}

func validEditorForm(csrf string) url.Values {
	return url.Values{
		"csrf": {csrf}, "idempotency_key": {"domain-validation"}, "supplier_id": {"sup-validation"}, "supplier_name": {"Validation Supplier"},
		"document_date": {"2026-11-14"}, "supplier_document_number": {"VALIDATE-001"}, "withholding_rate": {"0"},
		"line_0_present": {"1"}, "line_0_description": {"Validated service"}, "line_0_category": {"SOFTWARE|Software"},
		"line_0_quantity": {"1"}, "line_0_unit": {"job"}, "line_0_unit_price": {"100.00"},
		"line_0_discount": {"0.00"}, "line_0_vat_treatment": {"excluded"}, "line_0_vat_rate": {"7"},
	}
}

func assertInlineError(t *testing.T, html, errorID string) {
	t.Helper()
	if !strings.Contains(html, `role="alert"`) || !strings.Contains(html, `id="`+errorID+`"`) || !strings.Contains(html, `aria-describedby="`+errorID+`"`) {
		t.Fatalf("inline error %s or summary missing: %s", errorID, html)
	}
}

func TestNonVATLineWithRateReturnsStructuredVATRateError(t *testing.T) {
	handler := testServer(t)
	var input map[string]any
	if err := json.Unmarshal([]byte(expenseInput), &input); err != nil {
		t.Fatal(err)
	}
	input["lines"].([]any)[0].(map[string]any)["vat_treatment"] = "none"
	encoded, _ := json.Marshal(input)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "", string(encoded))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("no-VAT line with rate = %d %s", response.Code, response.Body.String())
	}
	errorDetail := body["error"].(map[string]any)
	if errorDetail["field"] != "vat_rate" || errorDetail["line_index"] != float64(0) {
		t.Fatalf("VAT calculation error identity = %+v", errorDetail)
	}

	cookie := loginWeb(t, handler, "demo-preparer")
	page := webRequest(t, handler, http.MethodGet, "/expenses/new", cookie, nil)
	form := validEditorForm(extractCSRF(t, page.Body.String()))
	form.Set("line_0_vat_treatment", "none")
	webResponse := webRequest(t, handler, http.MethodPost, "/expenses", cookie, form)
	assertInlineError(t, webResponse.Body.String(), "error-line_0_vat_rate")
}

func TestBoostedDetailSubmissionFailureReturnsFullEditorPage(t *testing.T) {
	handler := testServer(t)
	cookie := loginWeb(t, handler, "demo-preparer")
	page := webRequest(t, handler, http.MethodGet, "/expenses/new", cookie, nil)
	form := validEditorForm(extractCSRF(t, page.Body.String()))
	form.Set("supplier_document_number", "")
	created := webRequest(t, handler, http.MethodPost, "/expenses", cookie, form)
	if created.Code != http.StatusSeeOther {
		t.Fatalf("partial create = %d", created.Code)
	}
	detail := webRequest(t, handler, http.MethodGet, created.Header().Get("Location"), cookie, nil)
	action := created.Header().Get("Location") + "/submit"
	body := strings.NewReader(url.Values{"csrf": {extractCSRF(t, detail.Body.String())}, "version": {"1"}, "idempotency_key": {"boosted-detail-submit"}}.Encode())
	request := httptest.NewRequest(http.MethodPost, action, body)
	request.AddCookie(cookie)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("HX-Request", "true")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if !strings.Contains(response.Body.String(), `class="nav"`) || !strings.Contains(response.Body.String(), `id="expense-editor"`) {
		t.Fatalf("boosted detail failure returned a fragment without the page shell: %s", response.Body.String())
	}
	assertInlineError(t, response.Body.String(), "error-supplier_document_number")
}
