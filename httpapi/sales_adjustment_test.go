package httpapi_test

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func adjustmentSourceFixture(t *testing.T, handler http.Handler, sourceType string) map[string]any {
	t.Helper()
	invoice := issueSalesActionFixture(t, handler, "adjustment-source-"+sourceType, "invoice")
	if sourceType == "invoice" {
		return invoice
	}
	invoiceID := invoice["id"].(string)
	input := fmt.Sprintf(`{"source_invoice_id":%q,"document_date":"2026-11-16","tax_date":"2026-11-16","reference":"TAX-ADJ-SOURCE"}`, invoiceID)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/tax-invoices", "approver-token", "adjustment-tax-source-create", input)
	if response.Code != http.StatusCreated {
		t.Fatalf("create adjustment tax source = %d %s", response.Code, response.Body.String())
	}
	taxInvoice := salesFrom(t, body)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+taxInvoice["id"].(string)+"/issue", "preparer-token", "adjustment-tax-source-issue", `{"expected_version":1,"number":"TX-ADJ-001"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("issue adjustment tax source = %d %s", response.Code, response.Body.String())
	}
	return salesFrom(t, body)
}

func adjustmentInput(sourceID, documentType string) string {
	if documentType == "debit_note" {
		return fmt.Sprintf(`{"source_document_id":%q,"document_date":"2026-11-17","tax_date":"2026-11-17","reference":"DN-REF","remarks":"Fictional debit adjustment","internal_notes":"Agent review only","reason":"Additional service and material","lines":[{"source_line_number":1,"number":1,"description":"Additional planning / งานเพิ่มเติม","category_code":"SERVICES","category_name":"Services","quantity":"0.25","unit":"day","unit_price":"500.00","discount":"0.00","vat_treatment":"excluded","vat_rate":"7"},{"source_line_number":0,"number":2,"description":"Extra manual","category_code":"SUPPLIES","category_name":"Supplies","quantity":"1","unit":"book","unit_price":"40.00","discount":"0.00","vat_treatment":"none","vat_rate":"0"}]}`, sourceID)
	}
	return fmt.Sprintf(`{"source_document_id":%q,"document_date":"2026-11-17","tax_date":"2026-11-17","reference":"CN-REF","remarks":"Fictional credit adjustment","internal_notes":"Agent review only","reason":"Returned partial service","lines":[{"source_line_number":1,"number":1,"description":"Returned workshop time / คืนค่าบริการ","category_code":"SERVICES","category_name":"Services","quantity":"0.5","unit":"day","unit_price":"500.00","discount":"0.00","vat_treatment":"excluded","vat_rate":"7"}]}`, sourceID)
}

func assertAdjustmentSchema(t *testing.T, record, source map[string]any, documentType string) {
	t.Helper()
	if record["source_document_id"] != source["id"] || record["source_document_type"] != source["type"] ||
		record["source_document_number"] != source["number"] || record["source_document_web_url"] != "/sales/"+source["id"].(string) ||
		record["adjustment_reason"] == "" || record["web_url"] != "/sales/"+record["id"].(string) {
		t.Fatalf("adjustment source/reason = %+v", record)
	}
	if _, ok := record["next_actions"].([]any); !ok {
		t.Fatalf("next_actions is not an array: %+v", record["next_actions"])
	}
	original := record["adjustment_original_totals"].(map[string]any)
	difference := record["adjustment_difference_totals"].(map[string]any)
	revised := record["adjustment_revised_totals"].(map[string]any)
	signed := record["adjustment_signed_totals"].(map[string]any)
	if original["gross"] != "1160.00" || original["withholding"] != "32.70" || record["totals"].(map[string]any)["gross"] != difference["gross"] {
		t.Fatalf("adjustment totals = original %+v difference %+v", original, difference)
	}
	lines := record["adjustment_lines"].([]any)
	first := lines[0].(map[string]any)
	originalLine := first["original_line"].(map[string]any)
	originalLineTotals := first["original_totals"].(map[string]any)
	if first["line_number"] != float64(1) || first["source_line_number"] != float64(1) || originalLine["quantity"] != "2" || originalLineTotals["gross"] != "1070.00" {
		t.Fatalf("first source-line snapshot = %+v", first)
	}
	if documentType == "credit_note" {
		if record["adjustment_sign"] != float64(-1) || difference["gross"] != "267.50" || difference["withholding"] != "7.50" || difference["net"] != "260.00" ||
			revised["gross"] != "892.50" || revised["withholding"] != "25.20" || signed["gross"] != "-267.50" || signed["net"] != "-260.00" ||
			len(lines) != 1 || first["difference_totals"].(map[string]any)["gross"] != "267.50" || first["revised_totals"].(map[string]any)["gross"] != "802.50" {
			t.Fatalf("credit totals = difference %+v revised %+v signed %+v lines %+v", difference, revised, signed, lines)
		}
		return
	}
	if record["adjustment_sign"] != float64(1) || difference["gross"] != "173.75" || difference["withholding"] != "4.95" || difference["net"] != "168.80" ||
		revised["gross"] != "1333.75" || revised["withholding"] != "37.65" || signed["gross"] != "173.75" || signed["net"] != "168.80" ||
		len(lines) != 2 || first["difference_totals"].(map[string]any)["gross"] != "133.75" || first["revised_totals"].(map[string]any)["gross"] != "1203.75" {
		t.Fatalf("debit totals = difference %+v revised %+v signed %+v lines %+v", difference, revised, signed, lines)
	}
	added := lines[1].(map[string]any)
	if added["source_line_number"] != float64(0) || added["difference_totals"].(map[string]any)["gross"] != "40.00" || added["revised_totals"].(map[string]any)["gross"] != "40.00" {
		t.Fatalf("added debit line = %+v", added)
	}
	if _, ok := added["original_line"]; ok {
		t.Fatalf("added debit line has original_line: %+v", added)
	}
	if _, ok := added["original_totals"]; ok {
		t.Fatalf("added debit line has original_totals: %+v", added)
	}
}

func TestHTTPSalesAdjustmentLifecycleReplayAndSchema(t *testing.T) {
	for _, test := range []struct {
		documentType, sourceType, collection, number string
	}{
		{documentType: "credit_note", sourceType: "invoice", collection: "/api/v1/credit-notes", number: "CN-API-001"},
		{documentType: "debit_note", sourceType: "tax_invoice", collection: "/api/v1/debit-notes", number: "DN-API-001"},
	} {
		t.Run(test.documentType, func(t *testing.T) {
			handler := testServer(t)
			source := adjustmentSourceFixture(t, handler, test.sourceType)
			for _, field := range []string{"source_document_id", "adjustment_reason", "adjustment_original_totals", "adjustment_lines"} {
				if _, ok := source[field]; ok {
					t.Fatalf("ordinary source unexpectedly has %q: %+v", field, source)
				}
			}
			input := adjustmentInput(source["id"].(string), test.documentType)
			response, body := apiRequest(t, handler, http.MethodPost, test.collection, "preparer-token", "adjustment-create", input)
			created := salesFrom(t, body)
			if response.Code != http.StatusCreated || created["type"] != test.documentType || created["status"] != "draft" || created["version"] != float64(1) {
				t.Fatalf("create adjustment = %d %s", response.Code, response.Body.String())
			}
			assertAdjustmentSchema(t, created, source, test.documentType)
			actions := created["next_actions"].([]any)
			if len(actions) != 1 || actions[0].(map[string]any)["action"] != "issue" {
				t.Fatalf("adjustment draft actions = %+v", actions)
			}
			response, replayedBody := apiRequest(t, handler, http.MethodPost, test.collection, "preparer-token", "adjustment-create", input)
			if response.Code != http.StatusCreated || !reflect.DeepEqual(body, replayedBody) {
				t.Fatalf("adjustment create replay = %d %s", response.Code, response.Body.String())
			}
			response, _ = apiRequest(t, handler, http.MethodPost, test.collection, "preparer-token", "adjustment-create", strings.Replace(input, "Agent review only", "Changed payload", 1))
			if response.Code != http.StatusConflict {
				t.Fatalf("changed create replay = %d %s", response.Code, response.Body.String())
			}

			id := created["id"].(string)
			response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/sales?type="+test.documentType, "preparer-token", "", "")
			if response.Code != http.StatusOK || body["count"] != float64(1) {
				t.Fatalf("adjustment list = %d %s", response.Code, response.Body.String())
			}
			assertAdjustmentSchema(t, body["sales_documents"].([]any)[0].(map[string]any), source, test.documentType)
			response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/sales/"+id, "preparer-token", "", "")
			if response.Code != http.StatusOK {
				t.Fatalf("adjustment get = %d %s", response.Code, response.Body.String())
			}
			assertAdjustmentSchema(t, salesFrom(t, body), source, test.documentType)
			response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/issue", "preparer-token", "adjustment-stale-issue", `{"expected_version":2}`)
			if response.Code != http.StatusConflict || errorFrom(t, body)["current_version"] != float64(1) {
				t.Fatalf("stale adjustment issue = %d %s", response.Code, response.Body.String())
			}
			issueInput := fmt.Sprintf(`{"expected_version":1,"number":%q}`, test.number)
			response, issuedBody := apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/issue", "preparer-token", "adjustment-issue", issueInput)
			issued := salesFrom(t, issuedBody)
			if response.Code != http.StatusOK || issued["status"] != "issued" || issued["version"] != float64(2) || issued["number"] != test.number || len(issued["next_actions"].([]any)) != 0 {
				t.Fatalf("issue adjustment = %d %s", response.Code, response.Body.String())
			}
			assertAdjustmentSchema(t, issued, source, test.documentType)
			response, replayedBody = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/issue", "preparer-token", "adjustment-issue", issueInput)
			if response.Code != http.StatusOK || !reflect.DeepEqual(issuedBody, replayedBody) {
				t.Fatalf("adjustment issue replay = %d %s", response.Code, response.Body.String())
			}
			response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/sales/"+id, "approver-token", "", "")
			issued = salesFrom(t, body)
			actions = issued["next_actions"].([]any)
			if response.Code != http.StatusOK || len(actions) != 1 || actions[0].(map[string]any)["action"] != "void" {
				t.Fatalf("issued adjustment actions = %d %s", response.Code, response.Body.String())
			}
			voidInput := `{"expected_version":2,"reason":"Adjustment entered in error"}`
			response, voidedBody := apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/void", "approver-token", "adjustment-void", voidInput)
			voided := salesFrom(t, voidedBody)
			if response.Code != http.StatusOK || voided["status"] != "void" || voided["version"] != float64(3) || voided["void_reason"] != "Adjustment entered in error" || len(voided["next_actions"].([]any)) != 0 {
				t.Fatalf("void adjustment = %d %s", response.Code, response.Body.String())
			}
			assertAdjustmentSchema(t, voided, source, test.documentType)
			response, replayedBody = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/void", "approver-token", "adjustment-void", voidInput)
			if response.Code != http.StatusOK || !reflect.DeepEqual(voidedBody, replayedBody) {
				t.Fatalf("adjustment void replay = %d %s", response.Code, response.Body.String())
			}
			response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/sales/"+id+"/audit", "preparer-token", "", "")
			events := body["audit_events"].([]any)
			if response.Code != http.StatusOK || len(events) != 3 || events[0].(map[string]any)["action"] != "sales.create_adjustment" ||
				events[1].(map[string]any)["action"] != "sales.issue" || events[2].(map[string]any)["action"] != "sales.void" {
				t.Fatalf("adjustment audit = %d %s", response.Code, response.Body.String())
			}
		})
	}
}

func TestHTTPSalesAdjustmentValidationAuthorizationAndMethods(t *testing.T) {
	handler := testServer(t)
	source := adjustmentSourceFixture(t, handler, "invoice")
	input := adjustmentInput(source["id"].(string), "credit_note")
	for _, collection := range []string{"/api/v1/credit-notes", "/api/v1/debit-notes"} {
		response, body := apiRequest(t, handler, http.MethodPost, collection, "preparer-token", "", input)
		if response.Code != http.StatusBadRequest || errorFrom(t, body)["field"] != "idempotency_key" {
			t.Fatalf("%s missing key = %d %s", collection, response.Code, response.Body.String())
		}
		response, body = apiRequest(t, handler, http.MethodGet, collection, "preparer-token", "", "")
		if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != http.MethodPost || errorFrom(t, body)["code"] != "method_not_allowed" {
			t.Fatalf("%s GET = %d Allow=%q %s", collection, response.Code, response.Header().Get("Allow"), response.Body.String())
		}
	}
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/credit-notes", "approver-token", "adjustment-role-denied", input)
	if response.Code != http.StatusForbidden || errorFrom(t, body)["code"] != "permission_denied" {
		t.Fatalf("approver create adjustment = %d %s", response.Code, response.Body.String())
	}
	draftSource := createSalesActionFixture(t, handler, "adjustment-draft-source", "invoice")
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/credit-notes", "preparer-token", "adjustment-draft-source-rejected", adjustmentInput(draftSource["id"].(string), "credit_note"))
	if response.Code != http.StatusBadRequest || errorFrom(t, body)["field"] != "source_document_id" {
		t.Fatalf("draft adjustment source = %d %s", response.Code, response.Body.String())
	}

	for _, test := range []struct {
		name, input, code, field string
		lineIndex                any
	}{
		{name: "malformed", input: `{"source_document_id":`, code: "invalid_json"},
		{name: "caller type", input: strings.TrimSuffix(input, "}") + `,"type":"debit_note"}`, code: "invalid_json"},
		{name: "numeric money", input: strings.Replace(input, `"unit_price":"500.00"`, `"unit_price":500.00`, 1), code: "validation_failed", field: "unit_price", lineIndex: float64(0)},
		{name: "typed source line", input: strings.Replace(input, `"source_line_number":1`, `"source_line_number":"1"`, 1), code: "validation_failed", field: "source_line_number", lineIndex: float64(0)},
		{name: "unknown line field", input: strings.Replace(input, `"source_line_number":1`, `"source_line_number":1,"unexpected":true`, 1), code: "invalid_json"},
		{name: "typed tax date", input: strings.Replace(input, `"tax_date":"2026-11-17"`, `"tax_date":20261117`, 1), code: "validation_failed", field: "tax_date"},
		{name: "invalid date", input: strings.Replace(input, `"document_date":"2026-11-17"`, `"document_date":"17/11/2026"`, 1), code: "validation_failed", field: "document_date"},
		{name: "blank reason", input: strings.Replace(input, "Returned partial service", " ", 1), code: "validation_failed", field: "reason"},
		{name: "credit added line", input: strings.Replace(input, `"source_line_number":1`, `"source_line_number":0`, 1), code: "validation_failed", field: "source_line_number", lineIndex: float64(0)},
	} {
		t.Run(test.name, func(t *testing.T) {
			response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/credit-notes", "preparer-token", "adjustment-invalid-"+test.name, test.input)
			detail := errorFrom(t, body)
			if response.Code != http.StatusBadRequest || detail["code"] != test.code || (test.field != "" && detail["field"] != test.field) ||
				(test.lineIndex != nil && detail["line_index"] != test.lineIndex) {
				t.Fatalf("invalid adjustment = %d %s", response.Code, response.Body.String())
			}
		})
	}
}
