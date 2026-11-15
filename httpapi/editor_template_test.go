package httpapi

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEveryValidatedEditorFieldHasAssociatedInlineError(t *testing.T) {
	server, err := New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	fields := []string{
		"supplier_name", "supplier_id", "document_date", "supplier_document_number", "withholding_rate",
		"line_0_description", "line_0_category", "line_0_quantity", "line_0_unit", "line_0_unit_price",
		"line_0_discount", "line_0_vat_treatment", "line_0_vat_rate",
	}
	errorsByField := map[string]string{}
	for _, field := range fields {
		errorsByField[field] = "error for " + field
	}
	response := httptest.NewRecorder()
	server.render(response, 200, "editor-form", pageData{Input: draftJSON{Lines: []lineJSON{{Number: 1}}}, FieldErrors: errorsByField, Error: "Validation summary"})
	html := response.Body.String()
	if !strings.Contains(html, `role="alert"`) {
		t.Fatal("validation summary is missing")
	}
	for _, field := range fields {
		if !strings.Contains(html, `id="error-`+field+`"`) {
			t.Errorf("%s has no inline error element", field)
		}
		if !strings.Contains(html, `aria-describedby="error-`+field+`"`) {
			t.Errorf("%s has no accessible error association", field)
		}
		if !strings.Contains(html, "error for "+field) {
			t.Errorf("%s has no rendered error message", field)
		}
	}
}
