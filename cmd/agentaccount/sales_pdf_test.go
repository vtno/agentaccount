package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"agentaccount/httpapi"
	"agentaccount/party"
	"agentaccount/sqlite"
)

func TestRealSalesAndFiscalPDFCLIThroughHTTPAndSQLite(t *testing.T) {
	binary := buildCLI(t)
	store, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateCompanyProfile(context.Background(), party.CompanyProfile{
		CompanyID: "cli-sales-pdf-company", LegalName: "CLI PDF Seller บริษัท ผู้ขายจำลอง", Address: "123 Fictional Road", TaxID: "0105556666666",
		Branch: "00000", OutputLanguage: "th", IncludeSignature: true, IncludeStamp: true,
	}); err != nil {
		t.Fatal(err)
	}
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"prep":  {UserID: "cli-sales-pdf-preparer", CompanyID: "cli-sales-pdf-company", Role: party.RolePreparer},
		"appr":  {UserID: "cli-sales-pdf-approver", CompanyID: "cli-sales-pdf-company", Role: party.RoleApprover},
		"owner": {UserID: "cli-sales-pdf-owner", CompanyID: "cli-sales-pdf-company", Role: party.RoleOwner},
		"other": {UserID: "cli-sales-pdf-other", CompanyID: "cli-sales-pdf-other-company", Role: party.RolePreparer},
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
	contactCode, contactBody, contactStdout, contactStderr := run("prep", `{"role":"customer","legal_name":"CLI PDF Customer บริษัท ลูกค้าจำลอง","display_name":"CLI PDF Customer","tax_id":"0105557777777","branch":"00000","address":"1 Fictional Road","default_payment_terms":""}`, "contacts", "create", "--input", "-", "--idempotency-key", "cli-pdf-customer")
	if contactCode != 0 || contactStderr != "" {
		t.Fatalf("customer = %d %s %s", contactCode, contactStdout, contactStderr)
	}
	customerID := contactBody["contact"].(map[string]any)["id"].(string)
	createAndIssue := func(key, documentType, number string) map[string]any {
		t.Helper()
		input := strings.NewReplacer("CUSTOMER_ID", customerID, "PROJECT_ID", "", `"type":"quotation"`, `"type":"`+documentType+`"`, `"internal_notes":""`, `"internal_notes":"secret CLI internal note"`).Replace(salesCLIInput)
		code, body, stdout, stderr := run("prep", input, "sales", "create", "--input", "-", "--idempotency-key", key+"-create")
		created := requireSalesCLISuccess(t, code, body, stdout, stderr)
		id := created["id"].(string)
		code, body, stdout, stderr = run("prep", "", "sales", "issue", id, "--version", "1", "--number", number, "--idempotency-key", key+"-issue")
		return requireSalesCLISuccess(t, code, body, stdout, stderr)
	}

	quotation := createAndIssue("cli-pdf-quotation", "quotation", "QT-CLI-PDF-001")
	invoice := createAndIssue("cli-pdf-invoice", "invoice", "INV-CLI-PDF-001")
	invoiceID := invoice["id"].(string)
	paymentJSON := fmt.Sprintf(`{"payment_date":"2026-11-15","method":"bank_transfer","reference":"CLI-PDF-PAYMENT","cash":"100.00","allocations":[{"invoice_id":%q,"cash":"100.00","confirmed_withholding":"10.00","withholding_reference":"CLI-PDF-WHT"}]}`, invoiceID)
	code, body, stdout, stderr := run("appr", paymentJSON, "payments", "incoming", "record", "--input", "-", "--idempotency-key", "cli-pdf-payment")
	if code != 0 || stderr != "" {
		t.Fatalf("payment = %d %s %s", code, stdout, stderr)
	}
	allocationID := body["payment"].(map[string]any)["allocations"].([]any)[0].(map[string]any)["id"].(string)
	receiptJSON := fmt.Sprintf(`{"source_invoice_id":%q,"allocation_ids":[%q],"document_date":"2026-11-16","reference":"CLI-PDF-RECEIPT","remarks":"Fictional CLI receipt"}`, invoiceID, allocationID)
	code, body, stdout, stderr = run("prep", receiptJSON, "receipt", "create", "--input", "-", "--idempotency-key", "cli-pdf-receipt-create")
	receipt := requireSalesCLISuccess(t, code, body, stdout, stderr)
	receiptID := receipt["id"].(string)
	code, body, stdout, stderr = run("prep", "", "receipt", "issue", receiptID, "--version", "1", "--number", "REC-CLI-PDF-001", "--idempotency-key", "cli-pdf-receipt-issue")
	receipt = requireSalesCLISuccess(t, code, body, stdout, stderr)

	taxJSON := fmt.Sprintf(`{"source_invoice_id":%q,"document_date":"2026-11-16","tax_date":"2026-11-15","reference":"CLI-PDF-TAX","remarks":"Fictional CLI tax invoice"}`, invoiceID)
	code, body, stdout, stderr = run("appr", taxJSON, "tax-invoice", "create", "--input", "-", "--idempotency-key", "cli-pdf-tax-create")
	taxInvoice := requireSalesCLISuccess(t, code, body, stdout, stderr)
	taxID := taxInvoice["id"].(string)
	code, body, stdout, stderr = run("prep", "", "tax-invoice", "issue", taxID, "--version", "1", "--number", "TAX-CLI-PDF-001", "--idempotency-key", "cli-pdf-tax-issue")
	taxInvoice = requireSalesCLISuccess(t, code, body, stdout, stderr)

	adjustments := make([]map[string]any, 0, 2)
	for _, documentType := range []string{"credit_note", "debit_note"} {
		kind := strings.Replace(documentType, "_", "-", 1)
		code, body, stdout, stderr = run("prep", adjustmentCLIInput(invoiceID, documentType), kind, "create", "--input", "-", "--idempotency-key", "cli-pdf-"+kind+"-create")
		created := requireSalesCLISuccess(t, code, body, stdout, stderr)
		id := created["id"].(string)
		number := "CN-CLI-PDF-001"
		if documentType == "debit_note" {
			number = "DN-CLI-PDF-001"
		}
		code, body, stdout, stderr = run("prep", "", kind, "issue", id, "--version", "1", "--number", number, "--idempotency-key", "cli-pdf-"+kind+"-issue")
		adjustments = append(adjustments, requireSalesCLISuccess(t, code, body, stdout, stderr))
	}

	documents := []struct {
		kind, prefix, title string
		record              map[string]any
		expected            []string
	}{
		{"sales", "quotation", "QUOTATION", quotation, nil},
		{"sales", "invoice", "INVOICE", invoice, []string{"1,160.00"}},
		{"receipt", "receipt", "RECEIPT", receipt, []string{"CLI-PDF-PAYMENT", "CLI-PDF-WHT", "100.00", "10.00", "OUTSTANDING CASH AT ISSUE", "1,027.30", "OUTSTANDING WITHHOLDING AT ISSUE", "22.70", "OUTSTANDING TOTAL AT ISSUE", "1,050.00"}},
		{"tax-invoice", "tax-invoice", "TAX INVOICE", taxInvoice, []string{"INV-CLI-PDF-001"}},
		{"credit-note", "credit-note", "CREDIT NOTE", adjustments[0], []string{"-267.50", "Returned service"}},
		{"debit-note", "debit-note", "DEBIT NOTE", adjustments[1], []string{"173.75", "Additional work"}},
	}
	downloadDir := t.TempDir()
	var firstInvoiceBytes []byte
	var firstInvoicePath string
	for _, document := range documents {
		t.Run(document.prefix, func(t *testing.T) {
			id := document.record["id"].(string)
			number := document.record["number"].(string)
			path := filepath.Join(downloadDir, document.prefix+".pdf")
			code, metadata, stdout, stderr := run("prep", "", document.kind, "pdf", id, "--file", path, "--output", "json")
			if code != 0 || stderr != "" || len(metadata) != 7 {
				t.Fatalf("PDF CLI = %d %s %s", code, stdout, stderr)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256(data)
			filename := document.prefix + "-" + number + ".pdf"
			if metadata["sales_document_id"] != id || metadata["filename"] != filename || metadata["path"] != path || metadata["bytes"] != float64(len(data)) ||
				metadata["sha256"] != fmt.Sprintf("%x", digest) || metadata["web_url"] != "/sales/"+id || metadata["copy"] != false {
				t.Fatalf("metadata = %+v", metadata)
			}
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Fatalf("PDF mode = %v, %v", info, err)
			}
			assertSalesCLIPDF(t, path, append([]string{document.title, number, "บริษัท"}, document.expected...)...)
			if document.prefix == "invoice" {
				firstInvoiceBytes = bytes.Clone(data)
				firstInvoicePath = path
			}
		})
	}

	copyPath := filepath.Join(downloadDir, "invoice-copy.pdf")
	code, metadata, stdout, stderr := run("prep", "", "sales", "pdf", invoiceID, "--file", copyPath, "--copy")
	if code != 0 || stderr != "" || metadata["copy"] != true || metadata["filename"] != "invoice-INV-CLI-PDF-001-copy.pdf" {
		t.Fatalf("copy = %d %+v %s", code, metadata, stderr)
	}
	assertSalesCLIPDF(t, copyPath, "COPY", "INV-CLI-PDF-001")

	companyInput := `{"legal_name":"Updated CLI PDF Seller","address":"999 Changed Road","tax_id":"0105556666666","branch":"00001","output_language":"en","currency":"THB","time_zone":"Asia/Bangkok","contact_email":"changed@example.test","website":"https://changed.example.test","include_signature":false,"include_stamp":false}`
	code, _, stdout, stderr = run("owner", companyInput, "settings", "update", "company", "--version", "1", "--input", "-", "--idempotency-key", "cli-pdf-company-update")
	if code != 0 || stderr != "" {
		t.Fatalf("company update = %d %s %s", code, stdout, stderr)
	}
	stablePath := filepath.Join(downloadDir, "invoice-after-company-update.pdf")
	code, _, stdout, stderr = run("prep", "", "sales", "pdf", invoiceID, "--file", stablePath)
	if code != 0 || stderr != "" {
		t.Fatalf("stable download = %d %s %s", code, stdout, stderr)
	}
	stableBytes, err := os.ReadFile(stablePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(firstInvoiceBytes, stableBytes) {
		t.Fatal("issued invoice bytes changed after a real company-profile update")
	}
	assertSalesCLIPDF(t, stablePath, "CLI PDF Seller")
	if text := salesCLIPDFText(t, stablePath); strings.Contains(text, "Updated CLI PDF Seller") || strings.Contains(text, "secret CLI internal note") {
		t.Fatalf("issued PDF used changed master data or leaked notes:\n%s", text)
	}

	code, _, stdout, stderr = run("prep", "", "sales", "pdf", invoiceID, "--file", firstInvoicePath)
	requirePurchaseCLIError(t, code, 5, stdout, stderr, "destination already exists")
	code, _, stdout, stderr = run("other", "", "sales", "pdf", invoiceID, "--file", filepath.Join(t.TempDir(), "other.pdf"))
	requirePurchaseCLIError(t, code, 4, stdout, stderr, "not_found")
	code, _, stdout, stderr = run("wrong", "", "receipt", "pdf", receiptID, "--file", filepath.Join(t.TempDir(), "auth.pdf"))
	requirePurchaseCLIError(t, code, 3, stdout, stderr, "authentication_required")
}

func assertSalesCLIPDF(t *testing.T, path string, expected ...string) {
	t.Helper()
	text := salesCLIPDFText(t, path)
	for _, value := range expected {
		if !strings.Contains(text, value) {
			t.Errorf("%s missing %q:\n%s", filepath.Base(path), value, text)
		}
	}
	if strings.Contains(text, "Review before issue") || strings.Contains(text, "secret CLI internal note") {
		t.Fatalf("internal note leaked into %s", path)
	}
	for _, tool := range []string{"pdfinfo", "pdffonts"} {
		if _, err := exec.LookPath(tool); err != nil {
			return
		}
	}
	info, err := exec.Command("pdfinfo", path).CombinedOutput()
	if err != nil || !bytes.Contains(info, []byte("(A4)")) {
		t.Fatalf("pdfinfo %s: %v\n%s", path, err, info)
	}
	fonts, err := exec.Command("pdffonts", path).CombinedOutput()
	if err != nil || !bytes.Contains(bytes.ToLower(fonts), []byte("notosansthai")) || !bytes.Contains(fonts, []byte("yes no  yes")) {
		t.Fatalf("pdffonts %s: %v\n%s", path, err, fonts)
	}
}

func salesCLIPDFText(t *testing.T, path string) string {
	t.Helper()
	tool, err := exec.LookPath("pdftotext")
	if err != nil {
		t.Skip("pdftotext unavailable")
	}
	output, err := exec.Command(tool, "-layout", path, "-").CombinedOutput()
	if err != nil {
		t.Fatalf("pdftotext %s: %v\n%s", path, err, output)
	}
	return string(output)
}
