package httpapi_test

import (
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
