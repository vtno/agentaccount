package httpapi_test

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func fiscalPaymentFixture(t *testing.T, handler http.Handler, invoiceID, key, cash string) (map[string]any, map[string]any) {
	t.Helper()
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming", "approver-token", key, incomingPaymentFixture(invoiceID, cash, "0.00"))
	if response.Code != http.StatusCreated {
		t.Fatalf("record fiscal payment = %d %s", response.Code, response.Body.String())
	}
	record := paymentFrom(t, body)
	allocations := record["allocations"].([]any)
	return record, allocations[0].(map[string]any)
}

func receiptInput(invoiceID string, allocationIDs ...string) string {
	quoted := make([]string, len(allocationIDs))
	for i, id := range allocationIDs {
		quoted[i] = fmt.Sprintf("%q", id)
	}
	return fmt.Sprintf(`{"source_invoice_id":%q,"allocation_ids":[%s],"document_date":"2026-11-16","reference":"RECEIPT-REF","remarks":"Fictional receipt"}`, invoiceID, strings.Join(quoted, ","))
}

func TestHTTPReceiptLifecycleReplayListAndAudit(t *testing.T) {
	handler := testServer(t)
	invoice := issueSalesActionFixture(t, handler, "fiscal-receipt-http", "invoice")
	invoiceID := invoice["id"].(string)
	_, allocation := fiscalPaymentFixture(t, handler, invoiceID, "fiscal-receipt-payment", "100.00")
	allocationID := allocation["id"].(string)
	input := receiptInput(invoiceID, allocationID)

	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/receipts", "preparer-token", "fiscal-receipt-create", input)
	created := salesFrom(t, body)
	if response.Code != http.StatusCreated || created["type"] != "receipt" || created["status"] != "draft" || created["version"] != float64(1) ||
		created["source_invoice_id"] != invoiceID || created["source_invoice_number"] != invoice["number"] || created["source_invoice_web_url"] != "/sales/"+invoiceID ||
		created["received_cash"] != "100.00" || created["received_withholding"] != "0.00" {
		t.Fatalf("create receipt = %d %s", response.Code, response.Body.String())
	}
	if created["source_invoice_issued_at"] == "" || created["source_invoice_issued_at"] != invoice["issued_at"] {
		t.Fatalf("source issue snapshot = %+v", created)
	}
	payments := created["payment_allocations"].([]any)
	payment := payments[0].(map[string]any)
	if len(payments) != 1 || payment["allocation_id"] != allocationID || payment["cash"] != "100.00" || payment["web_url"] == "" {
		t.Fatalf("receipt payments = %+v", payments)
	}
	actions := created["next_actions"].([]any)
	if len(actions) != 1 || actions[0].(map[string]any)["action"] != "issue" {
		t.Fatalf("receipt draft actions = %+v", actions)
	}
	response, replayedBody := apiRequest(t, handler, http.MethodPost, "/api/v1/receipts", "preparer-token", "fiscal-receipt-create", input)
	if response.Code != http.StatusCreated || !reflect.DeepEqual(body, replayedBody) {
		t.Fatalf("receipt replay = %d %s", response.Code, response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/receipts", "preparer-token", "fiscal-receipt-create", strings.Replace(input, "Fictional receipt", "Changed", 1))
	if response.Code != http.StatusConflict {
		t.Fatalf("receipt replay conflict = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/sales?type=receipt", "preparer-token", "", "")
	if response.Code != http.StatusOK || body["count"] != float64(1) || body["sales_documents"].([]any)[0].(map[string]any)["id"] != created["id"] {
		t.Fatalf("receipt list = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/sales", "preparer-token", "", "")
	if response.Code != http.StatusOK || body["count"] != float64(1) || body["sales_documents"].([]any)[0].(map[string]any)["type"] != "invoice" {
		t.Fatalf("ordinary sales aggregation included fiscal copy = %d %s", response.Code, response.Body.String())
	}

	id := created["id"].(string)
	issueInput := `{"expected_version":1,"number":"RC-FISCAL-001"}`
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/issue", "preparer-token", "fiscal-receipt-issue", issueInput)
	issued := salesFrom(t, body)
	if response.Code != http.StatusOK || issued["status"] != "issued" || issued["number"] != "RC-FISCAL-001" || issued["received_cash"] != "100.00" {
		t.Fatalf("issue receipt = %d %s", response.Code, response.Body.String())
	}
	voidInput := `{"expected_version":2,"reason":"Fiscal void test"}`
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/void", "approver-token", "fiscal-receipt-void", voidInput)
	voided := salesFrom(t, body)
	if response.Code != http.StatusOK || voided["status"] != "void" || voided["void_reason"] != "Fiscal void test" || len(voided["payment_allocations"].([]any)) != 1 {
		t.Fatalf("void receipt = %d %s", response.Code, response.Body.String())
	}
	response, replayedBody = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/void", "approver-token", "fiscal-receipt-void", voidInput)
	if response.Code != http.StatusOK || !reflect.DeepEqual(body, replayedBody) {
		t.Fatalf("receipt void replay = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/sales/"+id+"/audit", "preparer-token", "", "")
	events := body["audit_events"].([]any)
	if response.Code != http.StatusOK || len(events) != 3 || events[0].(map[string]any)["action"] != "sales.create_receipt" ||
		events[1].(map[string]any)["action"] != "sales.issue" || events[2].(map[string]any)["action"] != "sales.void" {
		t.Fatalf("receipt audit = %d %s", response.Code, response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/void", "approver-token", "fiscal-receipt-second-void", `{"expected_version":3,"reason":"Again"}`)
	if response.Code != http.StatusConflict {
		t.Fatalf("second receipt void = %d %s", response.Code, response.Body.String())
	}
}

func TestHTTPReceiptValidatesActualPaymentHistoryAfterReversal(t *testing.T) {
	handler := testServer(t)
	invoice := issueSalesActionFixture(t, handler, "fiscal-reversal-http", "invoice")
	invoiceID := invoice["id"].(string)
	first, firstAllocation := fiscalPaymentFixture(t, handler, invoiceID, "fiscal-reversal-payment-1", "100.00")
	_, secondAllocation := fiscalPaymentFixture(t, handler, invoiceID, "fiscal-reversal-payment-2", "50.00")
	firstAllocationID := firstAllocation["id"].(string)
	secondAllocationID := secondAllocation["id"].(string)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/receipts", "preparer-token", "fiscal-reversal-original", receiptInput(invoiceID, firstAllocationID))
	if response.Code != http.StatusCreated {
		t.Fatalf("original receipt = %d %s", response.Code, response.Body.String())
	}
	original := salesFrom(t, body)
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming/"+first["id"].(string)+"/reverse", "approver-token", "fiscal-reversal-reverse", `{"reason":"Reverse first allocation"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("reverse payment = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/receipts", "preparer-token", "fiscal-reversal-rejected", receiptInput(invoiceID, firstAllocationID))
	if response.Code != http.StatusBadRequest || errorFrom(t, body)["field"] != "payment_allocations" {
		t.Fatalf("reversed allocation receipt = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/sales/"+original["id"].(string), "preparer-token", "", "")
	if response.Code != http.StatusOK || salesFrom(t, body)["received_cash"] != "100.00" {
		t.Fatalf("reversal changed receipt snapshot = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/receipts", "preparer-token", "fiscal-reversal-remaining", receiptInput(invoiceID, secondAllocationID))
	if response.Code != http.StatusCreated || salesFrom(t, body)["received_cash"] != "50.00" {
		t.Fatalf("remaining allocation receipt = %d %s", response.Code, response.Body.String())
	}
	for name, input := range map[string]string{
		"unknown":   receiptInput(invoiceID, "missing-allocation"),
		"duplicate": receiptInput(invoiceID, secondAllocationID, secondAllocationID),
		"none":      receiptInput(invoiceID),
	} {
		response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/receipts", "preparer-token", "fiscal-reversal-invalid-"+name, input)
		if response.Code != http.StatusBadRequest || errorFrom(t, body)["field"] != "payment_allocations" {
			t.Fatalf("%s allocation = %d %s", name, response.Code, response.Body.String())
		}
	}
}

func TestHTTPTaxInvoiceLifecyclePermissionsAndValidation(t *testing.T) {
	handler := testServer(t)
	invoice := issueSalesActionFixture(t, handler, "fiscal-tax-http", "invoice")
	invoiceID := invoice["id"].(string)
	input := fmt.Sprintf(`{"source_invoice_id":%q,"document_date":"2026-11-16","tax_date":"2026-11-15","reference":"TAX-REF","remarks":"Fictional tax invoice"}`, invoiceID)
	response, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/tax-invoices", "preparer-token", "fiscal-tax-denied", input)
	if response.Code != http.StatusForbidden {
		t.Fatalf("preparer tax invoice = %d %s", response.Code, response.Body.String())
	}
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/tax-invoices", "approver-token", "fiscal-tax-create", input)
	created := salesFrom(t, body)
	if response.Code != http.StatusCreated || created["type"] != "tax_invoice" || created["tax_date"] != "2026-11-15" ||
		created["tax_timing_approved_by"] != "user-approver" || created["source_invoice_id"] != invoiceID || len(created["next_actions"].([]any)) != 0 {
		t.Fatalf("create tax invoice = %d %s", response.Code, response.Body.String())
	}
	response, replayedBody := apiRequest(t, handler, http.MethodPost, "/api/v1/tax-invoices", "approver-token", "fiscal-tax-create", input)
	if response.Code != http.StatusCreated || !reflect.DeepEqual(body, replayedBody) {
		t.Fatalf("tax replay = %d %s", response.Code, response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/tax-invoices", "approver-token", "fiscal-tax-create", strings.Replace(input, "2026-11-15", "2026-11-14", 1))
	if response.Code != http.StatusConflict {
		t.Fatalf("tax replay conflict = %d %s", response.Code, response.Body.String())
	}
	id := created["id"].(string)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/issue", "preparer-token", "fiscal-tax-issue", `{"expected_version":1,"number":"TX-FISCAL-001"}`)
	issued := salesFrom(t, body)
	if response.Code != http.StatusOK || issued["status"] != "issued" || issued["tax_date"] != "2026-11-15" || issued["number"] != "TX-FISCAL-001" {
		t.Fatalf("issue tax invoice = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/sales?type=tax_invoice", "approver-token", "", "")
	if response.Code != http.StatusOK || body["count"] != float64(1) {
		t.Fatalf("tax list = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/sales/"+id+"/audit", "other-token", "", "")
	if response.Code != http.StatusNotFound {
		t.Fatalf("cross-company audit = %d %s", response.Code, response.Body.String())
	}

	for _, test := range []struct {
		name, path, token, key, input string
		status                        int
		field                         string
	}{
		{"missing tax date", "/api/v1/tax-invoices", "approver-token", "fiscal-tax-missing-date", fmt.Sprintf(`{"source_invoice_id":%q,"document_date":"2026-11-16"}`, invoiceID), http.StatusBadRequest, "tax_date"},
		{"bad tax date", "/api/v1/tax-invoices", "approver-token", "fiscal-tax-bad-date", fmt.Sprintf(`{"source_invoice_id":%q,"tax_date":"15/11/2026"}`, invoiceID), http.StatusBadRequest, "tax_date"},
		{"receipt key", "/api/v1/receipts", "preparer-token", "", receiptInput(invoiceID, "allocation"), http.StatusBadRequest, "idempotency_key"},
		{"tax key", "/api/v1/tax-invoices", "approver-token", "", input, http.StatusBadRequest, "idempotency_key"},
		{"typed allocations", "/api/v1/receipts", "preparer-token", "fiscal-receipt-typed", fmt.Sprintf(`{"source_invoice_id":%q,"allocation_ids":"allocation"}`, invoiceID), http.StatusBadRequest, "allocation_ids"},
	} {
		response, body = apiRequest(t, handler, http.MethodPost, test.path, test.token, test.key, test.input)
		if response.Code != test.status || errorFrom(t, body)["field"] != test.field {
			t.Fatalf("%s = %d %s", test.name, response.Code, response.Body.String())
		}
	}
	response, _ = apiRequest(t, handler, http.MethodGet, "/api/v1/receipts", "preparer-token", "", "")
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("receipt collection GET = %d", response.Code)
	}
}

func TestHTTPFiscalDocumentsAfterOverdueInvoiceDueDate(t *testing.T) {
	handler := testServer(t)
	invoice := issueSalesActionFixture(t, handler, "fiscal-overdue-http", "invoice")
	invoiceID := invoice["id"].(string)
	if invoice["due_date"] != "2026-11-30" {
		t.Fatalf("unexpected fixture due_date = %v", invoice["due_date"])
	}
	_, allocation := fiscalPaymentFixture(t, handler, invoiceID, "fiscal-overdue-payment", "100.00")
	allocationID := allocation["id"].(string)

	receiptBody := fmt.Sprintf(`{"source_invoice_id":%q,"allocation_ids":[%q],"document_date":"2026-12-09","reference":"RC-OVERDUE","remarks":"Paid after due date"}`, invoiceID, allocationID)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/receipts", "preparer-token", "fiscal-overdue-receipt-create", receiptBody)
	if response.Code != http.StatusCreated {
		t.Fatalf("create overdue receipt = %d %s", response.Code, response.Body.String())
	}
	receipt := salesFrom(t, body)
	if receipt["document_date"] != "2026-12-09" || receipt["due_date"] != "" {
		t.Fatalf("overdue receipt dates = document %v, due %v", receipt["document_date"], receipt["due_date"])
	}
	receiptID := receipt["id"].(string)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+receiptID+"/issue", "preparer-token", "fiscal-overdue-receipt-issue", `{"expected_version":1,"number":"RC-OVERDUE-001"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("issue overdue receipt = %d %s", response.Code, response.Body.String())
	}
	issuedReceipt := salesFrom(t, body)
	if issuedReceipt["status"] != "issued" || issuedReceipt["document_date"] != "2026-12-09" || issuedReceipt["due_date"] != "" {
		t.Fatalf("issued overdue receipt = %+v", issuedReceipt)
	}

	taxInvoiceBody := fmt.Sprintf(`{"source_invoice_id":%q,"document_date":"2026-12-09","tax_date":"2026-12-09","reference":"TX-OVERDUE","remarks":"Tax invoice after due date"}`, invoiceID)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/tax-invoices", "approver-token", "fiscal-overdue-tax-create", taxInvoiceBody)
	if response.Code != http.StatusCreated {
		t.Fatalf("create overdue tax invoice = %d %s", response.Code, response.Body.String())
	}
	taxInvoice := salesFrom(t, body)
	if taxInvoice["document_date"] != "2026-12-09" || taxInvoice["tax_date"] != "2026-12-09" || taxInvoice["due_date"] != "" {
		t.Fatalf("overdue tax invoice dates = document %v, tax %v, due %v", taxInvoice["document_date"], taxInvoice["tax_date"], taxInvoice["due_date"])
	}
	taxInvoiceID := taxInvoice["id"].(string)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+taxInvoiceID+"/issue", "preparer-token", "fiscal-overdue-tax-issue", `{"expected_version":1,"number":"TX-OVERDUE-001"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("issue overdue tax invoice = %d %s", response.Code, response.Body.String())
	}
	issuedTaxInvoice := salesFrom(t, body)
	if issuedTaxInvoice["status"] != "issued" || issuedTaxInvoice["document_date"] != "2026-12-09" || issuedTaxInvoice["tax_date"] != "2026-12-09" || issuedTaxInvoice["due_date"] != "" {
		t.Fatalf("issued overdue tax invoice = %+v", issuedTaxInvoice)
	}
}
