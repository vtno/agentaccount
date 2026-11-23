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

func TestRealCLIIncomingPaymentsThroughHTTP(t *testing.T) {
	binary := buildCLI(t)
	store, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateCompanyProfile(context.Background(), party.CompanyProfile{CompanyID: "incoming-cli-company", LegalName: "Incoming CLI Seller", Address: "1 Fictional Road", TaxID: "0105552222222", Branch: "00000", OutputLanguage: "en"}); err != nil {
		t.Fatal(err)
	}
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"prep":  {UserID: "incoming-cli-preparer", CompanyID: "incoming-cli-company", Role: party.RolePreparer},
		"appr":  {UserID: "incoming-cli-approver", CompanyID: "incoming-cli-company", Role: party.RoleApprover},
		"other": {UserID: "incoming-cli-other", CompanyID: "incoming-cli-other", Role: party.RoleApprover},
	})
	handler, err := newHandler(store, auth, cliClock{}, &cliIDs{})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	run := func(token string, args ...string) (int, map[string]any, string, string) {
		return runCLI(t, binary, server.URL, token, "", args...)
	}

	contactInput := writeCLIInput(t, "incoming-contact.json", `{"role":"customer","legal_name":"Fictional Incoming Customer","display_name":"Incoming Customer","tax_id":"0105556666666","branch":"00000","address":"1 Fictional Road","email":"incoming@example.test","phone":"021234567","default_payment_terms":""}`)
	code, contact, _, _ := run("prep", "contacts", "create", "--input", contactInput, "--idempotency-key", "incoming-cli-contact")
	if code != 0 {
		t.Fatalf("create contact = %d %+v", code, contact)
	}
	customerID := contact["contact"].(map[string]any)["id"].(string)
	salesInput := writeCLIInput(t, "incoming-invoice.json", fmt.Sprintf(`{"type":"invoice","customer":{"customer_id":%q,"legal_name":"Fictional Incoming Customer","tax_id":"0105556666666","branch":"00000","address":"1 Fictional Road","email":"incoming@example.test","phone":"021234567"},"document_date":"2026-11-14","due_date":"2026-11-30","project_id":"","reference":"INV-CLI-INCOMING","remarks":"","internal_notes":"","withholding_rate":"3","lines":[{"number":1,"description":"Consulting","category_code":"SERVICES","category_name":"Services","quantity":"1","unit":"job","unit_price":"1000.00","discount":"0.00","vat_treatment":"excluded","vat_rate":"7"}]}`, customerID))
	code, created, stdout, stderr := run("prep", "sales", "create", "--input", salesInput, "--idempotency-key", "incoming-cli-invoice-create")
	if code != 0 {
		t.Fatalf("create invoice = %d stdout=%q stderr=%q", code, stdout, stderr)
	}
	invoiceID := created["sales_document"].(map[string]any)["id"].(string)
	code, _, _, _ = run("prep", "sales", "issue", invoiceID, "--version", "1", "--idempotency-key", "incoming-cli-invoice-issue")
	if code != 0 {
		t.Fatalf("issue invoice = %d", code)
	}

	previewInput := writeCLIInput(t, "incoming-preview.json", fmt.Sprintf(`{"invoice_id":%q,"cash":"100.00","confirmed_withholding":"0.00"}`, invoiceID))
	code, preview, stdout, stderr := run("appr", "payments", "incoming", "preview", "--input", previewInput)
	if code != 0 || stdout == "" || stderr != "" || preview["preview"].(map[string]any)["outstanding_cash"] != "940.00" {
		t.Fatalf("preview code=%d stdout=%q stderr=%q body=%+v", code, stdout, stderr, preview)
	}
	code, _, stdout, _ = run("prep", "payments", "incoming", "preview", "--input", previewInput)
	if code != 3 || stdout != "" {
		t.Fatalf("preview authorization code=%d stdout=%q", code, stdout)
	}

	recordInput := writeCLIInput(t, "incoming-record.json", fmt.Sprintf(`{"payment_date":"2026-11-15","method":"bank_transfer","reference":"INCOMING-CLI-001","cash":"100.00","allocations":[{"invoice_id":%q,"cash":"100.00","confirmed_withholding":"0.00"}]}`, invoiceID))
	code, recorded, stdout, stderr := run("appr", "payments", "incoming", "record", "--input", recordInput, "--idempotency-key", "incoming-cli-record")
	payment := recorded["payment"].(map[string]any)
	if code != 0 || stdout == "" || stderr != "" || payment["direction"] != "incoming" || payment["cash"] != "100.00" {
		t.Fatalf("record code=%d stdout=%q stderr=%q body=%+v", code, stdout, stderr, recorded)
	}
	paymentID := payment["id"].(string)
	if payment["web_url"] != "/payments/incoming/"+paymentID || payment["allocations"].([]any)[0].(map[string]any)["web_url"] != "/sales/"+invoiceID {
		t.Fatalf("canonical incoming web links = %+v", payment)
	}
	code, replay, _, _ := run("appr", "payments", "incoming", "record", "--input", recordInput, "--idempotency-key", "incoming-cli-record")
	if code != 0 || replay["payment"].(map[string]any)["id"] != paymentID {
		t.Fatalf("record replay code=%d body=%+v", code, replay)
	}
	code, _, stdout, _ = run("prep", "payments", "incoming", "record", "--input", recordInput, "--idempotency-key", "incoming-cli-record")
	if code != 3 || stdout != "" {
		t.Fatalf("record replay authorization code=%d stdout=%q", code, stdout)
	}
	changedInput := writeCLIInput(t, "incoming-changed.json", strings.Replace(fmt.Sprintf(`{"payment_date":"2026-11-15","method":"bank_transfer","reference":"INCOMING-CLI-CHANGED","cash":"100.00","allocations":[{"invoice_id":%q,"cash":"100.00","confirmed_withholding":"0.00"}]}`, invoiceID), "\n", "", -1))
	code, _, stdout, stderr = run("appr", "payments", "incoming", "record", "--input", changedInput, "--idempotency-key", "incoming-cli-record")
	if code != 5 || stdout != "" || !strings.Contains(stderr, "conflict") {
		t.Fatalf("record conflict code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	code, fetched, _, _ := run("prep", "payments", "incoming", "get", paymentID)
	if code != 0 || fetched["payment"].(map[string]any)["id"] != paymentID {
		t.Fatalf("get code=%d body=%+v", code, fetched)
	}
	code, history, _, _ := run("prep", "payments", "incoming", "history", invoiceID)
	if code != 0 || history["count"] != float64(1) {
		t.Fatalf("history code=%d body=%+v", code, history)
	}

	code, balance, stdout, stderr := run("prep", "payments", "incoming", "balance", invoiceID)
	if code != 0 || stdout == "" || stderr != "" || balance["balance"].(map[string]any)["cash_received"] != "100.00" || balance["balance"].(map[string]any)["outstanding_cash"] != "940.00" {
		t.Fatalf("balance code=%d stdout=%q stderr=%q body=%+v", code, stdout, stderr, balance)
	}

	code, reversed, _, _ := run("appr", "payments", "incoming", "reverse", paymentID, "--reason", "Duplicate customer transfer", "--idempotency-key", "incoming-cli-reverse")
	reversal := reversed["payment"].(map[string]any)["reversal"].(map[string]any)
	if code != 0 || reversal["allocations"].([]any)[0].(map[string]any)["cash"] != "-100.00" {
		t.Fatalf("reverse code=%d body=%+v", code, reversed)
	}
	code, reverseReplay, _, _ := run("appr", "payments", "incoming", "reverse", paymentID, "--reason", "Duplicate customer transfer", "--idempotency-key", "incoming-cli-reverse")
	if code != 0 || reverseReplay["payment"].(map[string]any)["reversal"].(map[string]any)["id"] != reversal["id"] {
		t.Fatalf("reverse replay code=%d body=%+v", code, reverseReplay)
	}
	code, _, stdout, _ = run("appr", "payments", "incoming", "reverse", paymentID, "--reason", "Again", "--idempotency-key", "incoming-cli-reverse-2")
	if code != 5 || stdout != "" {
		t.Fatalf("second reverse code=%d stdout=%q", code, stdout)
	}

	overpayInput := writeCLIInput(t, "incoming-overpay.json", fmt.Sprintf(`{"payment_date":"2026-11-15","method":"bank_transfer","reference":"INCOMING-CLI-OVERPAY","cash":"2000.00","allocations":[{"invoice_id":%q,"cash":"2000.00","confirmed_withholding":"0.00"}]}`, invoiceID))
	code, _, stdout, stderr = run("appr", "payments", "incoming", "record", "--input", overpayInput, "--idempotency-key", "incoming-cli-overpay")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "allocations[0].cash") {
		t.Fatalf("overpay code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	code, _, stdout, _ = run("other", "payments", "incoming", "get", paymentID)
	if code != 4 || stdout != "" {
		t.Fatalf("cross-company get code=%d stdout=%q", code, stdout)
	}
	code, _, stdout, _ = run("wrong", "payments", "incoming", "get", paymentID)
	if code != 3 || stdout != "" {
		t.Fatalf("authentication code=%d stdout=%q", code, stdout)
	}
	code, _, stdout, stderr = run("appr", "payments", "incoming", "record", "--input", recordInput)
	if code != 2 || stdout != "" || !strings.Contains(stderr, "usage:") {
		t.Fatalf("missing key code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}
