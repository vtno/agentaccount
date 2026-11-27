package main

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"agentaccount/httpapi"
	"agentaccount/party"
	"agentaccount/sqlite"
)

func TestRealFiscalCLIThroughHTTP(t *testing.T) {
	binary := buildCLI(t)
	store, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateCompanyProfile(context.Background(), party.CompanyProfile{
		CompanyID: "cli-fiscal-company", LegalName: "CLI Fiscal Seller Co.", Address: "123 Fictional Road", TaxID: "0105556666666",
		Branch: "00000", OutputLanguage: "th",
	}); err != nil {
		t.Fatal(err)
	}
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"prep": {UserID: "cli-fiscal-preparer", CompanyID: "cli-fiscal-company", Role: party.RolePreparer},
		"appr": {UserID: "cli-fiscal-approver", CompanyID: "cli-fiscal-company", Role: party.RoleApprover},
	})
	handler, err := newHandler(store, auth, cliClock{}, &cliIDs{})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	run := func(token, stdin string, args ...string) (int, map[string]any, string, string) {
		return runCLI(t, binary, server.URL, token, stdin, args...)
	}

	customerInput := writeCLIInput(t, "fiscal-customer.json", `{"role":"customer","legal_name":"CLI Fiscal Customer บริษัท ตัวอย่าง","display_name":"CLI Customer","tax_id":"0105557777777","branch":"00000","address":"1 Fictional Road","default_payment_terms":""}`)
	code, body, stdout, stderr := run("prep", "", "contacts", "create", "--input", customerInput, "--idempotency-key", "cli-fiscal-customer")
	if code != 0 || stderr != "" {
		t.Fatalf("customer create = %d %s %s", code, stdout, stderr)
	}
	customerID := body["contact"].(map[string]any)["id"].(string)
	invoiceJSON := strings.NewReplacer("CUSTOMER_ID", customerID, "PROJECT_ID", "", `"type":"quotation"`, `"type":"invoice"`).Replace(salesCLIInput)
	invoiceInput := writeCLIInput(t, "fiscal-invoice.json", invoiceJSON)
	code, body, stdout, stderr = run("prep", "", "sales", "create", "--input", invoiceInput, "--idempotency-key", "cli-fiscal-invoice-create")
	invoice := requireSalesCLISuccess(t, code, body, stdout, stderr)
	invoiceID := invoice["id"].(string)
	code, body, stdout, stderr = run("prep", "", "sales", "issue", invoiceID, "--version", "1", "--number", "INV-FISCAL-CLI-001", "--idempotency-key", "cli-fiscal-invoice-issue")
	invoice = requireSalesCLISuccess(t, code, body, stdout, stderr)

	paymentJSON := fmt.Sprintf(`{"payment_date":"2026-11-15","method":"bank_transfer","reference":"CLI-FISCAL-PAYMENT","cash":"100.00","allocations":[{"invoice_id":%q,"cash":"100.00","confirmed_withholding":"0.00"}]}`, invoiceID)
	code, body, stdout, stderr = run("appr", paymentJSON, "payments", "incoming", "record", "--input", "-", "--idempotency-key", "cli-fiscal-payment")
	if code != 0 || stderr != "" {
		t.Fatalf("payment record = %d %s %s", code, stdout, stderr)
	}
	allocationID := body["payment"].(map[string]any)["allocations"].([]any)[0].(map[string]any)["id"].(string)
	receiptJSON := fmt.Sprintf(`{"source_invoice_id":%q,"allocation_ids":[%q],"document_date":"2026-11-16","reference":"CLI-RECEIPT","remarks":"Fictional CLI receipt"}`, invoiceID, allocationID)
	code, body, receiptOutput, stderr := run("prep", receiptJSON, "receipt", "create", "--input", "-", "--idempotency-key", "cli-fiscal-receipt-create")
	receipt := requireSalesCLISuccess(t, code, body, receiptOutput, stderr)
	if receipt["type"] != "receipt" || receipt["source_invoice_number"] != invoice["number"] || receipt["received_cash"] != "100.00" ||
		len(receipt["payment_allocations"].([]any)) != 1 || receipt["web_url"] != "/sales/"+receipt["id"].(string) {
		t.Fatalf("CLI receipt = %+v", receipt)
	}
	code, _, replayOutput, stderr := run("prep", receiptJSON, "receipt", "create", "--input", "-", "--idempotency-key", "cli-fiscal-receipt-create")
	if code != 0 || stderr != "" || replayOutput != receiptOutput {
		t.Fatalf("CLI receipt replay = %d %s %s", code, replayOutput, stderr)
	}
	receiptID := receipt["id"].(string)
	code, body, stdout, stderr = run("prep", "", "receipt", "list", "--output", "json")
	if code != 0 || stderr != "" || body["count"] != float64(1) || body["sales_documents"].([]any)[0].(map[string]any)["id"] != receiptID {
		t.Fatalf("receipt list = %d %s %s", code, stdout, stderr)
	}
	code, body, stdout, stderr = run("appr", "", "receipt", "get", receiptID)
	receipt = requireSalesCLISuccess(t, code, body, stdout, stderr)
	if receipt["received_cash"] != "100.00" || len(receipt["next_actions"].([]any)) != 0 {
		t.Fatalf("receipt get = %+v", receipt)
	}
	code, body, stdout, stderr = run("prep", "", "receipt", "issue", receiptID, "--version", "1", "--number", "RC-CLI-001", "--idempotency-key", "cli-fiscal-receipt-issue")
	receipt = requireSalesCLISuccess(t, code, body, stdout, stderr)
	if receipt["status"] != "issued" || receipt["number"] != "RC-CLI-001" {
		t.Fatalf("receipt issue = %+v", receipt)
	}
	code, body, stdout, stderr = run("appr", "", "receipt", "void", receiptID, "--version", "2", "--reason", "CLI receipt correction", "--idempotency-key", "cli-fiscal-receipt-void")
	receipt = requireSalesCLISuccess(t, code, body, stdout, stderr)
	if receipt["status"] != "void" || receipt["void_reason"] != "CLI receipt correction" {
		t.Fatalf("receipt void = %+v", receipt)
	}
	code, body, stdout, stderr = run("prep", "", "receipt", "audit", receiptID, "--output", "json")
	events := body["audit_events"].([]any)
	if code != 0 || stderr != "" || len(events) != 3 || events[0].(map[string]any)["action"] != "sales.create_receipt" ||
		events[1].(map[string]any)["action"] != "sales.issue" || events[2].(map[string]any)["action"] != "sales.void" {
		t.Fatalf("receipt audit = %d %+v %s", code, body, stderr)
	}

	taxJSON := fmt.Sprintf(`{"source_invoice_id":%q,"document_date":"2026-11-16","tax_date":"2026-11-15","reference":"CLI-TAX","remarks":"Fictional CLI tax invoice"}`, invoiceID)
	code, body, taxOutput, stderr := run("appr", taxJSON, "tax-invoice", "create", "--input", "-", "--idempotency-key", "cli-fiscal-tax-create")
	taxInvoice := requireSalesCLISuccess(t, code, body, taxOutput, stderr)
	if taxInvoice["type"] != "tax_invoice" || taxInvoice["tax_date"] != "2026-11-15" || taxInvoice["tax_timing_approved_by"] != "cli-fiscal-approver" {
		t.Fatalf("CLI tax invoice = %+v", taxInvoice)
	}
	code, _, replayOutput, stderr = run("appr", taxJSON, "tax-invoice", "create", "--input", "-", "--idempotency-key", "cli-fiscal-tax-create")
	if code != 0 || stderr != "" || replayOutput != taxOutput {
		t.Fatalf("CLI tax replay = %d %s %s", code, replayOutput, stderr)
	}
	taxID := taxInvoice["id"].(string)
	code, body, stdout, stderr = run("appr", "", "tax-invoice", "list")
	if code != 0 || stderr != "" || body["count"] != float64(1) || body["sales_documents"].([]any)[0].(map[string]any)["id"] != taxID {
		t.Fatalf("tax list = %d %s %s", code, stdout, stderr)
	}
	code, body, stdout, stderr = run("prep", "", "tax-invoice", "issue", taxID, "--version", "1", "--number", "TX-CLI-001", "--idempotency-key", "cli-fiscal-tax-issue")
	taxInvoice = requireSalesCLISuccess(t, code, body, stdout, stderr)
	if taxInvoice["status"] != "issued" || taxInvoice["number"] != "TX-CLI-001" {
		t.Fatalf("tax issue = %+v", taxInvoice)
	}
	code, body, stdout, stderr = run("appr", "", "tax-invoice", "void", taxID, "--version", "2", "--reason", "CLI tax correction", "--idempotency-key", "cli-fiscal-tax-void")
	taxInvoice = requireSalesCLISuccess(t, code, body, stdout, stderr)
	if taxInvoice["status"] != "void" || taxInvoice["void_reason"] != "CLI tax correction" {
		t.Fatalf("tax void = %+v", taxInvoice)
	}
	code, body, stdout, stderr = run("prep", "", "tax-invoice", "audit", taxID)
	events = body["audit_events"].([]any)
	if code != 0 || stderr != "" || len(events) != 3 || events[0].(map[string]any)["action"] != "sales.create_tax_invoice" ||
		events[2].(map[string]any)["action"] != "sales.void" {
		t.Fatalf("tax audit = %d %+v %s", code, body, stderr)
	}

	code, _, stdout, stderr = run("prep", taxJSON, "tax-invoice", "create", "--input", "-", "--idempotency-key", "cli-fiscal-tax-denied")
	requirePurchaseCLIError(t, code, 3, stdout, stderr, "permission_denied")
	code, _, stdout, stderr = run("appr", receiptJSON, "receipt", "create", "--input", "-", "--idempotency-key", "cli-fiscal-receipt-denied")
	requirePurchaseCLIError(t, code, 3, stdout, stderr, "permission_denied")
	code, _, stdout, stderr = run("prep", receiptJSON, "receipt", "create", "--input", "-")
	requirePurchaseCLIError(t, code, 2, stdout, stderr, "usage:")
	code, _, stdout, stderr = run("prep", `{"source_invoice_id":`, "receipt", "create", "--input", "-", "--idempotency-key", "cli-fiscal-invalid")
	requirePurchaseCLIError(t, code, 2, stdout, stderr, "invalid_json")
	code, _, stdout, stderr = run("prep", "")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "sales|receipt|tax-invoice|credit-note|debit-note|settings") {
		t.Fatalf("top-level fiscal usage = %d %s %s", code, stdout, stderr)
	}
}
