package main

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"agentaccount/httpapi"
	"agentaccount/party"
	"agentaccount/sqlite"
)

const salesCLIInput = `{
  "type":"quotation",
  "customer":{"customer_id":"CUSTOMER_ID","legal_name":"CLI Fictional Customer บริษัท ตัวอย่าง","tax_id":"0105557777777","branch":"00000","address":"1 Fictional Road","email":"cli-customer@example.test","phone":"021234567"},
  "document_date":"2026-11-14","due_date":"2026-11-30","project_id":"PROJECT_ID","reference":"QT-CLI-042","remarks":"Synthetic CLI sale","internal_notes":"","withholding_rate":"3",
  "lines":[
    {"number":1,"description":"Planning workshop","category_code":"SERVICES","category_name":"Services","quantity":"2","unit":"day","unit_price":"500.00","discount":"0.00","vat_treatment":"excluded","vat_rate":"7"},
    {"number":2,"description":"Printed manual","category_code":"SUPPLIES","category_name":"Supplies","quantity":"1","unit":"book","unit_price":"100.00","discount":"10.00","vat_treatment":"none","vat_rate":"0"}
  ]
}`

func salesCLIFrom(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	record, ok := body["sales_document"].(map[string]any)
	if !ok {
		t.Fatalf("missing sales_document: %+v", body)
	}
	return record
}

func requireSalesCLISuccess(t *testing.T, code int, body map[string]any, stdout, stderr string) map[string]any {
	t.Helper()
	if code != 0 || stdout == "" || stderr != "" {
		t.Fatalf("exit = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}
	return salesCLIFrom(t, body)
}

func TestRealSalesCLIThroughHTTP(t *testing.T) {
	binary := buildCLI(t)
	code, _, stdout, stderr := runCLI(t, binary, "http://127.0.0.1:1", "prep", "")
	requirePurchaseCLIError(t, code, 2, stdout, stderr, "purchase|sales")

	store, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateCompanyProfile(context.Background(), party.CompanyProfile{
		CompanyID: "cli-sales-company", LegalName: "CLI Fictional Seller Co.", Address: "123 Fictional Road", TaxID: "0105556666666",
		Branch: "00000", OutputLanguage: "th",
	}); err != nil {
		t.Fatal(err)
	}
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"prep":  {UserID: "cli-sales-preparer", CompanyID: "cli-sales-company", Role: party.RolePreparer},
		"appr":  {UserID: "cli-sales-approver", CompanyID: "cli-sales-company", Role: party.RoleApprover},
		"other": {UserID: "cli-other-preparer", CompanyID: "cli-other-company", Role: party.RolePreparer},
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

	customerInput := writeCLIInput(t, "sales-customer.json", `{"role":"customer","legal_name":"CLI Fictional Customer บริษัท ตัวอย่าง","display_name":"CLI Customer","tax_id":"0105557777777","branch":"00000","address":"1 Fictional Road","email":"cli-customer@example.test","phone":"021234567","default_payment_terms":""}`)
	code, body, stdout, stderr := run("prep", "", "contacts", "create", "--input", customerInput, "--idempotency-key", "cli-sales-customer")
	if code != 0 || stderr != "" {
		t.Fatalf("customer create = %d %s %s", code, stdout, stderr)
	}
	customerID := body["contact"].(map[string]any)["id"].(string)
	projectInput := writeCLIInput(t, "sales-project.json", `{"name":"CLI Sales Project","code":"SALES","active":true}`)
	code, body, stdout, stderr = run("prep", "", "projects", "create", "--input", projectInput, "--idempotency-key", "cli-sales-project")
	if code != 0 || stderr != "" {
		t.Fatalf("project create = %d %s %s", code, stdout, stderr)
	}
	projectID := body["project"].(map[string]any)["id"].(string)
	inputJSON := strings.NewReplacer("CUSTOMER_ID", customerID, "PROJECT_ID", projectID).Replace(salesCLIInput)
	input := writeCLIInput(t, "sales.json", inputJSON)

	code, body, createdJSON, stderr := run("prep", "", "sales", "create", "--input", input, "--idempotency-key", "cli-sales-create", "--output", "json")
	created := requireSalesCLISuccess(t, code, body, createdJSON, stderr)
	for _, field := range []string{"id", "company_id", "type", "number", "version", "status", "customer", "project_id", "lines", "totals", "web_url", "next_actions"} {
		if _, ok := created[field]; !ok {
			t.Fatalf("create schema missing %q: %+v", field, created)
		}
	}
	if created["web_url"] != "/sales/"+created["id"].(string) {
		t.Fatalf("create web_url = %v", created["web_url"])
	}
	if created["company_id"] != "cli-sales-company" || created["version"] != float64(1) || created["status"] != "draft" ||
		created["totals"].(map[string]any)["gross"] != "1160.00" || len(created["lines"].([]any)) != 2 {
		t.Fatalf("created sale = %+v", created)
	}
	id := created["id"].(string)
	code, _, replayJSON, stderr := run("prep", "", "sales", "create", "--input", input, "--idempotency-key", "cli-sales-create")
	if code != 0 || stderr != "" || replayJSON != createdJSON {
		t.Fatalf("create replay = %d %s %s", code, replayJSON, stderr)
	}

	updateInput := strings.Replace(inputJSON, `"reference":"QT-CLI-042"`, `"expected_version":999,"reference":"QT-CLI-UPDATED"`, 1)
	code, body, updatedJSON, stderr := run("prep", updateInput, "sales", "update", id, "--version", "1", "--input", "-", "--idempotency-key", "cli-sales-update")
	updated := requireSalesCLISuccess(t, code, body, updatedJSON, stderr)
	if updated["version"] != float64(2) || updated["reference"] != "QT-CLI-UPDATED" {
		t.Fatalf("updated sale = %+v", updated)
	}
	code, _, replayJSON, stderr = run("prep", updateInput, "sales", "update", id, "--version", "1", "--input", "-", "--idempotency-key", "cli-sales-update")
	if code != 0 || stderr != "" || replayJSON != updatedJSON {
		t.Fatalf("update replay = %d %s %s", code, replayJSON, stderr)
	}

	code, body, listJSON, stderr := run("prep", "", "sales", "list", "--type", "quotation")
	if code != 0 || stderr != "" || body["count"] != float64(1) || body["sales_documents"].([]any)[0].(map[string]any)["id"] != id {
		t.Fatalf("list = %d %s %s", code, listJSON, stderr)
	}
	code, body, getJSON, stderr := run("appr", "", "sales", "get", id)
	fetched := requireSalesCLISuccess(t, code, body, getJSON, stderr)
	if fetched["version"] != float64(2) || fetched["reference"] != "QT-CLI-UPDATED" {
		t.Fatalf("get = %+v", fetched)
	}

	code, body, issuedJSON, stderr := run("prep", "", "sales", "issue", id, "--version", "2", "--number", "QT-CLI-001", "--reason", "Ready", "--idempotency-key", "cli-sales-issue")
	issued := requireSalesCLISuccess(t, code, body, issuedJSON, stderr)
	if issued["status"] != "sent" || issued["version"] != float64(3) || issued["number"] != "QT-CLI-001" {
		t.Fatalf("CLI issue = %+v", issued)
	}
	code, _, replayJSON, stderr = run("prep", "", "sales", "issue", id, "--version", "2", "--number", "QT-CLI-001", "--reason", "Ready", "--idempotency-key", "cli-sales-issue")
	if code != 0 || stderr != "" || replayJSON != issuedJSON {
		t.Fatalf("CLI issue replay = %d %s %s", code, replayJSON, stderr)
	}
	code, body, acceptedJSON, stderr := run("appr", "", "sales", "accept", id, "--version", "3", "--idempotency-key", "cli-sales-accept")
	accepted := requireSalesCLISuccess(t, code, body, acceptedJSON, stderr)
	if accepted["status"] != "accepted" || accepted["version"] != float64(4) {
		t.Fatalf("CLI accept = %+v", accepted)
	}
	code, body, convertedJSON, stderr := run("prep", "", "sales", "convert", id, "--version", "4", "--idempotency-key", "cli-sales-convert")
	converted := requireSalesCLISuccess(t, code, body, convertedJSON, stderr)
	if converted["type"] != "invoice" || converted["source_quotation_id"] != id || converted["status"] != "draft" {
		t.Fatalf("CLI convert = %+v", converted)
	}

	code, body, _, stderr = run("prep", "", "sales", "create", "--input", input, "--idempotency-key", "cli-sales-reject-create")
	rejectDraft := requireSalesCLISuccess(t, code, body, createdJSON, stderr)
	rejectID := rejectDraft["id"].(string)
	code, body, _, stderr = run("prep", "", "sales", "issue", rejectID, "--version", "1", "--idempotency-key", "cli-sales-reject-issue")
	requireSalesCLISuccess(t, code, body, createdJSON, stderr)
	code, body, rejectedJSON, stderr := run("appr", "", "sales", "reject", rejectID, "--version", "2", "--reason", "Customer declined", "--idempotency-key", "cli-sales-reject")
	rejected := requireSalesCLISuccess(t, code, body, rejectedJSON, stderr)
	if rejected["status"] != "rejected" || rejected["rejection_reason"] != "Customer declined" {
		t.Fatalf("CLI reject = %+v", rejected)
	}

	invoiceInput := writeCLIInput(t, "sales-invoice.json", strings.Replace(inputJSON, `"type":"quotation"`, `"type":"invoice"`, 1))
	code, body, _, stderr = run("prep", "", "sales", "create", "--input", invoiceInput, "--idempotency-key", "cli-sales-void-create")
	voidDraft := requireSalesCLISuccess(t, code, body, createdJSON, stderr)
	voidID := voidDraft["id"].(string)
	code, body, _, stderr = run("prep", "", "sales", "issue", voidID, "--version", "1", "--idempotency-key", "cli-sales-void-issue")
	requireSalesCLISuccess(t, code, body, createdJSON, stderr)
	code, body, voidedJSON, stderr := run("appr", "", "sales", "void", voidID, "--version", "2", "--reason", "Cancelled", "--idempotency-key", "cli-sales-void")
	voided := requireSalesCLISuccess(t, code, body, voidedJSON, stderr)
	if voided["status"] != "void" || voided["void_reason"] != "Cancelled" {
		t.Fatalf("CLI void = %+v", voided)
	}
	code, _, stdout, stderr = run("prep", "", "sales", "accept", id, "--version", "4", "--idempotency-key", "cli-sales-denied-accept")
	requirePurchaseCLIError(t, code, 3, stdout, stderr, "permission_denied")
	code, _, stdout, stderr = run("prep", "", "sales", "issue", id, "--version", "2", "--idempotency-key", "cli-sales-stale-issue")
	requirePurchaseCLIError(t, code, 5, stdout, stderr, "conflict")

	code, _, stdout, stderr = run("prep", updateInput, "sales", "update", id, "--version", "1", "--input", "-", "--idempotency-key", "cli-sales-stale")
	requirePurchaseCLIError(t, code, 5, stdout, stderr, "conflict")
	code, _, stdout, stderr = run("appr", inputJSON, "sales", "create", "--input", "-", "--idempotency-key", "cli-sales-denied")
	requirePurchaseCLIError(t, code, 3, stdout, stderr, "permission_denied")
	code, _, stdout, stderr = run("other", "", "sales", "get", id)
	requirePurchaseCLIError(t, code, 4, stdout, stderr, "not_found")
	code, _, stdout, stderr = run("wrong", "", "sales", "list")
	requirePurchaseCLIError(t, code, 3, stdout, stderr, "authentication_required")
	code, _, stdout, stderr = run("prep", `{"lines":`, "sales", "create", "--input", "-")
	requirePurchaseCLIError(t, code, 2, stdout, stderr, "invalid_json")
	code, _, stdout, stderr = run("prep", "", "sales", "issue", id)
	requirePurchaseCLIError(t, code, 2, stdout, stderr, "usage:")
}
