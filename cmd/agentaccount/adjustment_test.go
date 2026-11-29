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

func adjustmentCLIInput(sourceID, documentType string) string {
	if documentType == "debit_note" {
		return fmt.Sprintf(`{"source_document_id":%q,"document_date":"2026-11-17","tax_date":"2026-11-17","reference":"DN-CLI-REF","remarks":"Fictional CLI debit","internal_notes":"Review before issue","reason":"Additional work / งานเพิ่มเติม","lines":[{"source_line_number":1,"number":1,"description":"Additional planning","category_code":"SERVICES","category_name":"Services","quantity":"0.25","unit":"day","unit_price":"500.00","discount":"0.00","vat_treatment":"excluded","vat_rate":"7"},{"source_line_number":0,"number":2,"description":"Extra manual / คู่มือเพิ่มเติม","category_code":"SUPPLIES","category_name":"Supplies","quantity":"1","unit":"book","unit_price":"40.00","discount":"0.00","vat_treatment":"none","vat_rate":"0"}]}`, sourceID)
	}
	return fmt.Sprintf(`{"source_document_id":%q,"document_date":"2026-11-17","tax_date":"2026-11-17","reference":"CN-CLI-REF","remarks":"Fictional CLI credit","internal_notes":"Review before issue","reason":"Returned service / คืนค่าบริการ","lines":[{"source_line_number":1,"number":1,"description":"Returned planning time","category_code":"SERVICES","category_name":"Services","quantity":"0.5","unit":"day","unit_price":"500.00","discount":"0.00","vat_treatment":"excluded","vat_rate":"7"}]}`, sourceID)
}

func TestRealAdjustmentCLIThroughHTTP(t *testing.T) {
	binary := buildCLI(t)
	store, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateCompanyProfile(context.Background(), party.CompanyProfile{
		CompanyID: "cli-adjustment-company", LegalName: "CLI Adjustment Seller บริษัท ตัวอย่าง", Address: "123 Fictional Road", TaxID: "0105556666666",
		Branch: "00000", OutputLanguage: "th",
	}); err != nil {
		t.Fatal(err)
	}
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"prep": {UserID: "cli-adjustment-preparer", CompanyID: "cli-adjustment-company", Role: party.RolePreparer},
		"appr": {UserID: "cli-adjustment-approver", CompanyID: "cli-adjustment-company", Role: party.RoleApprover},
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

	customerInput := writeCLIInput(t, "adjustment-customer.json", `{"role":"customer","legal_name":"CLI Adjustment Customer บริษัท ลูกค้าจำลอง","display_name":"CLI Adjustment Customer","tax_id":"0105557777777","branch":"00000","address":"1 Fictional Road","default_payment_terms":""}`)
	code, body, stdout, stderr := run("prep", "", "contacts", "create", "--input", customerInput, "--idempotency-key", "cli-adjustment-customer")
	if code != 0 || stderr != "" {
		t.Fatalf("customer create = %d %s %s", code, stdout, stderr)
	}
	customerID := body["contact"].(map[string]any)["id"].(string)
	invoiceJSON := strings.NewReplacer("CUSTOMER_ID", customerID, "PROJECT_ID", "", `"type":"quotation"`, `"type":"invoice"`).Replace(salesCLIInput)
	invoiceInput := writeCLIInput(t, "adjustment-invoice.json", invoiceJSON)
	code, body, stdout, stderr = run("prep", "", "sales", "create", "--input", invoiceInput, "--idempotency-key", "cli-adjustment-invoice-create")
	invoice := requireSalesCLISuccess(t, code, body, stdout, stderr)
	invoiceID := invoice["id"].(string)
	code, body, stdout, stderr = run("prep", "", "sales", "issue", invoiceID, "--version", "1", "--number", "INV-ADJ-CLI-001", "--idempotency-key", "cli-adjustment-invoice-issue")
	invoice = requireSalesCLISuccess(t, code, body, stdout, stderr)

	taxJSON := fmt.Sprintf(`{"source_invoice_id":%q,"document_date":"2026-11-16","tax_date":"2026-11-16","reference":"TX-ADJ-CLI"}`, invoiceID)
	code, body, stdout, stderr = run("appr", taxJSON, "tax-invoice", "create", "--input", "-", "--idempotency-key", "cli-adjustment-tax-create")
	taxInvoice := requireSalesCLISuccess(t, code, body, stdout, stderr)
	taxID := taxInvoice["id"].(string)
	code, body, stdout, stderr = run("prep", "", "tax-invoice", "issue", taxID, "--version", "1", "--number", "TX-ADJ-CLI-001", "--idempotency-key", "cli-adjustment-tax-issue")
	taxInvoice = requireSalesCLISuccess(t, code, body, stdout, stderr)

	for _, test := range []struct {
		kind, documentType, number, expectedGross string
		source                                    map[string]any
	}{
		{kind: "credit-note", documentType: "credit_note", number: "CN-CLI-001", expectedGross: "267.50", source: invoice},
		{kind: "debit-note", documentType: "debit_note", number: "DN-CLI-001", expectedGross: "173.75", source: taxInvoice},
	} {
		t.Run(test.kind, func(t *testing.T) {
			input := adjustmentCLIInput(test.source["id"].(string), test.documentType)
			inputPath := "-"
			stdin := input
			if test.kind == "credit-note" {
				inputPath = writeCLIInput(t, "credit-note.json", input)
				stdin = ""
			}
			createArgs := []string{test.kind, "create", "--input", inputPath, "--idempotency-key", "cli-" + test.kind + "-create", "--output", "json"}
			code, body, createdJSON, stderr := run("prep", stdin, createArgs...)
			created := requireSalesCLISuccess(t, code, body, createdJSON, stderr)
			if created["type"] != test.documentType || created["status"] != "draft" || created["source_document_id"] != test.source["id"] ||
				created["source_document_type"] != test.source["type"] || created["source_document_number"] != test.source["number"] ||
				created["source_document_web_url"] != "/sales/"+test.source["id"].(string) || created["adjustment_original_totals"].(map[string]any)["gross"] != "1160.00" ||
				created["adjustment_difference_totals"].(map[string]any)["gross"] != test.expectedGross || created["totals"].(map[string]any)["gross"] != test.expectedGross {
				t.Fatalf("CLI adjustment create = %+v", created)
			}
			code, _, replayJSON, stderr := run("prep", stdin, createArgs...)
			if code != 0 || stderr != "" || replayJSON != createdJSON {
				t.Fatalf("CLI adjustment create replay = %d %s %s", code, replayJSON, stderr)
			}
			code, _, stdout, stderr = run("appr", stdin, createArgs...)
			requirePurchaseCLIError(t, code, 3, stdout, stderr, "permission_denied")
			changedInput := strings.Replace(input, "Review before issue", "Changed replay", 1)
			if inputPath != "-" {
				changedPath := writeCLIInput(t, test.kind+"-changed.json", changedInput)
				createArgs[3] = changedPath
				changedInput = ""
			}
			code, _, stdout, stderr = run("prep", changedInput, createArgs...)
			requirePurchaseCLIError(t, code, 5, stdout, stderr, "conflict")

			id := created["id"].(string)
			code, body, stdout, stderr = run("prep", "", test.kind, "list", "--output", "json")
			if code != 0 || stderr != "" || body["count"] != float64(1) || body["sales_documents"].([]any)[0].(map[string]any)["id"] != id {
				t.Fatalf("adjustment list = %d %s %s", code, stdout, stderr)
			}
			code, body, stdout, stderr = run("prep", "", test.kind, "get", id)
			created = requireSalesCLISuccess(t, code, body, stdout, stderr)
			if len(created["adjustment_lines"].([]any)) == 0 || len(created["next_actions"].([]any)) != 1 {
				t.Fatalf("adjustment get = %+v", created)
			}
			code, body, stdout, stderr = run("prep", "", test.kind, "issue", id, "--version", "1", "--number", test.number, "--idempotency-key", "cli-"+test.kind+"-issue")
			issued := requireSalesCLISuccess(t, code, body, stdout, stderr)
			if issued["status"] != "issued" || issued["number"] != test.number || issued["version"] != float64(2) {
				t.Fatalf("adjustment issue = %+v", issued)
			}
			code, _, stdout, stderr = run("prep", "", test.kind, "issue", id, "--version", "1", "--number", test.number, "--idempotency-key", "cli-"+test.kind+"-stale-issue")
			requirePurchaseCLIError(t, code, 5, stdout, stderr, "conflict")
			code, body, stdout, stderr = run("appr", "", test.kind, "void", id, "--version", "2", "--reason", "CLI adjustment correction", "--idempotency-key", "cli-"+test.kind+"-void")
			voided := requireSalesCLISuccess(t, code, body, stdout, stderr)
			if voided["status"] != "void" || voided["void_reason"] != "CLI adjustment correction" || voided["version"] != float64(3) {
				t.Fatalf("adjustment void = %+v", voided)
			}
			code, body, stdout, stderr = run("prep", "", test.kind, "audit", id, "--output", "json")
			events := body["audit_events"].([]any)
			if code != 0 || stderr != "" || len(events) != 3 || events[0].(map[string]any)["action"] != "sales.create_adjustment" ||
				events[1].(map[string]any)["action"] != "sales.issue" || events[2].(map[string]any)["action"] != "sales.void" {
				t.Fatalf("adjustment audit = %d %+v %s", code, body, stderr)
			}
			code, _, stdout, stderr = run("appr", "", test.kind, "void", id, "--version", "3", "--idempotency-key", "cli-"+test.kind+"-missing-reason")
			requirePurchaseCLIError(t, code, 2, stdout, stderr, "usage:")
			code, _, stdout, stderr = run("prep", "", test.kind, "update", id, "--input", inputPath)
			requirePurchaseCLIError(t, code, 2, stdout, stderr, "usage:")
		})
	}

	code, _, stdout, stderr = run("prep", `{"source_document_id":`, "credit-note", "create", "--input", "-", "--idempotency-key", "cli-adjustment-malformed")
	requirePurchaseCLIError(t, code, 2, stdout, stderr, "invalid_json")
	code, _, stdout, stderr = run("prep", "", "debit-note", "create", "--input", "-")
	requirePurchaseCLIError(t, code, 2, stdout, stderr, "usage:")
	code, _, stdout, stderr = run("wrong", "", "debit-note", "list")
	requirePurchaseCLIError(t, code, 3, stdout, stderr, "authentication_required")
	code, _, stdout, stderr = run("prep", "")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "tax-invoice|credit-note|debit-note|settings") {
		t.Fatalf("top-level adjustment usage = %d %s %s", code, stdout, stderr)
	}
}
