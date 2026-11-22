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

const purchaseCLIInput = `{
	"supplier":{"supplier_id":"sup-cli","legal_name":"CLI Fictional Supplier บริษัท ตัวอย่าง","tax_id":"0105553333333","branch":"00000","address":"1 Fictional Road"},
	"buyer":"CLI Purchasing","document_date":"2026-11-14","due_date":"2026-11-20","credit_days":6,
	"project":"CLI Project","reference":"PO-CLI-042","remarks":"Synthetic CLI purchase","internal_notes":"","warehouse":"Bangkok","withholding_rate":"3",
	"lines":[
		{"number":1,"description":"Planning workshop","category_code":"SERVICES","category_name":"Services","quantity":"2","unit":"day","unit_price":"500.00","discount":"0.00","vat_treatment":"excluded","vat_rate":"7"},
		{"number":2,"description":"Printed manual","category_code":"SUPPLIES","category_name":"Supplies","quantity":"1","unit":"book","unit_price":"100.00","discount":"10.00","vat_treatment":"none","vat_rate":"0"}
	]
}`

func purchaseCLIFrom(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	record, ok := body["purchase_order"].(map[string]any)
	if !ok {
		t.Fatalf("missing purchase_order: %+v", body)
	}
	return record
}

func requirePurchaseCLISuccess(t *testing.T, code int, body map[string]any, stdout, stderr string) map[string]any {
	t.Helper()
	if code != 0 || stdout == "" || stderr != "" {
		t.Fatalf("exit = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}
	return purchaseCLIFrom(t, body)
}

func requirePurchaseCLIError(t *testing.T, code, want int, stdout, stderr, contains string) {
	t.Helper()
	if code != want || stdout != "" || !strings.Contains(stderr, contains) {
		t.Fatalf("exit = %d, want %d, stdout = %q, stderr = %q", code, want, stdout, stderr)
	}
}

func TestRealPurchaseCLIThroughHTTP(t *testing.T) {
	binary := buildCLI(t)
	code, _, stdout, stderr := runCLI(t, binary, "http://127.0.0.1:1", "prep", "")
	requirePurchaseCLIError(t, code, 2, stdout, stderr, "expense|payment|payments|payable|purchase")

	store, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateCompanyProfile(context.Background(), party.CompanyProfile{
		CompanyID: "cli-purchase-company", LegalName: "CLI Fictional Buyer Co.", Address: "123 Fictional Road", TaxID: "0105551111111",
		Branch: "00000", OutputLanguage: "th", IncludeSignature: true, IncludeStamp: true,
	}); err != nil {
		t.Fatal(err)
	}
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"prep":  {UserID: "cli-purchase-preparer", CompanyID: "cli-purchase-company", Role: party.RolePreparer},
		"appr":  {UserID: "cli-purchase-approver", CompanyID: "cli-purchase-company", Role: party.RoleApprover},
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

	input := writeCLIInput(t, "purchase.json", purchaseCLIInput)
	code, body, createdJSON, stderr := run("prep", "", "purchase", "create", "--input", input, "--idempotency-key", "cli-purchase-create", "--output", "json")
	created := requirePurchaseCLISuccess(t, code, body, createdJSON, stderr)
	for _, field := range []string{"id", "company_id", "number", "version", "status", "issuer", "supplier", "lines", "totals", "receipts", "web_url", "next_actions"} {
		if _, ok := created[field]; !ok {
			t.Fatalf("create schema missing %q: %+v", field, created)
		}
	}
	if created["company_id"] != "cli-purchase-company" || created["version"] != float64(1) || created["status"] != "draft" ||
		created["totals"].(map[string]any)["gross"] != "1160.00" || len(created["lines"].([]any)) != 2 || len(created["receipts"].([]any)) != 0 {
		t.Fatalf("created purchase = %+v", created)
	}
	id := created["id"].(string)
	code, replayed, replayJSON, stderr := run("prep", "", "purchase", "create", "--input", input, "--idempotency-key", "cli-purchase-create")
	requirePurchaseCLISuccess(t, code, replayed, replayJSON, stderr)
	if replayJSON != createdJSON {
		t.Fatalf("create replay changed server JSON:\n%s\n%s", createdJSON, replayJSON)
	}

	updateInput := strings.Replace(purchaseCLIInput, `"reference":"PO-CLI-042"`, `"expected_version":999,"reference":"PO-CLI-UPDATED"`, 1)
	code, body, updatedJSON, stderr := run("prep", updateInput, "purchase", "update", id, "--version", "1", "--input", "-", "--idempotency-key", "cli-purchase-update")
	updated := requirePurchaseCLISuccess(t, code, body, updatedJSON, stderr)
	if updated["version"] != float64(2) || updated["reference"] != "PO-CLI-UPDATED" {
		t.Fatalf("updated purchase = %+v", updated)
	}
	code, replayed, replayJSON, stderr = run("prep", updateInput, "purchase", "update", id, "--version", "1", "--input", "-", "--idempotency-key", "cli-purchase-update")
	requirePurchaseCLISuccess(t, code, replayed, replayJSON, stderr)
	if replayJSON != updatedJSON {
		t.Fatal("update replay changed server JSON")
	}

	code, body, listJSON, stderr := run("prep", "", "purchase", "list", "--status", "draft", "--query", "PO-CLI", "--party", "sup-cli", "--project", "CLI Project",
		"--from", "2026-11-01", "--to", "2026-11-30", "--sort", "document_date_asc", "--page", "1", "--page-size", "1")
	if code != 0 || stderr != "" || body["count"] != float64(1) || body["total"] != float64(1) || body["page"] != float64(1) ||
		body["page_size"] != float64(1) || body["sort"] != "document_date_asc" || purchaseCLIFrom(t, map[string]any{"purchase_order": body["purchase_orders"].([]any)[0]})["id"] != id {
		t.Fatalf("list: exit = %d, stdout = %s, stderr = %s", code, listJSON, stderr)
	}
	code, body, getJSON, stderr := run("appr", "", "purchase", "get", id)
	fetched := requirePurchaseCLISuccess(t, code, body, getJSON, stderr)
	if fetched["version"] != float64(2) || fetched["reference"] != "PO-CLI-UPDATED" {
		t.Fatalf("get = %+v", fetched)
	}

	code, body, issuedJSON, stderr := run("prep", "", "purchase", "issue", id, "--version", "2", "--number", "PO-CLI-001", "--reason", "Ready to order", "--idempotency-key", "cli-purchase-issue")
	issued := requirePurchaseCLISuccess(t, code, body, issuedJSON, stderr)
	if issued["version"] != float64(3) || issued["status"] != "issued" || issued["number"] != "PO-CLI-001" || issued["issued_by"] != "cli-purchase-preparer" {
		t.Fatalf("issued = %+v", issued)
	}
	code, replayed, replayJSON, stderr = run("prep", "", "purchase", "issue", id, "--version", "2", "--number", "PO-CLI-001", "--reason", "Ready to order", "--idempotency-key", "cli-purchase-issue")
	requirePurchaseCLISuccess(t, code, replayed, replayJSON, stderr)
	if replayJSON != issuedJSON {
		t.Fatal("issue replay changed server JSON")
	}

	firstReceipt := `{"expected_version":999,"receipt_date":"2026-11-15","warehouse":"Bangkok","note":"Partial delivery / รับสินค้าบางส่วน","lines":[{"line_number":1,"quantity":"0.75","warehouse":"A-01"},{"line_number":2,"quantity":"0.25"}]}`
	firstReceiptPath := writeCLIInput(t, "receipt-1.json", firstReceipt)
	code, body, firstJSON, stderr := run("prep", "", "purchase", "receive", id, "--version", "3", "--input", firstReceiptPath, "--idempotency-key", "cli-purchase-receive-1")
	firstOrder := requirePurchaseCLISuccess(t, code, body, firstJSON, stderr)
	receipt := body["goods_receipt"].(map[string]any)
	remaining := body["remaining_quantities"].([]any)
	if firstOrder["version"] != float64(4) || len(firstOrder["receipts"].([]any)) != 1 || receipt["status"] != "received" || receipt["purchase_order_id"] != id ||
		len(remaining) != 2 || remaining[0].(map[string]any)["quantity"] != "1.25" || remaining[1].(map[string]any)["quantity"] != "0.75" {
		t.Fatalf("first receiving = %+v", body)
	}
	code, replayed, replayJSON, stderr = run("prep", "", "purchase", "receive", id, "--version", "3", "--input", firstReceiptPath, "--idempotency-key", "cli-purchase-receive-1")
	requirePurchaseCLISuccess(t, code, replayed, replayJSON, stderr)
	if replayJSON != firstJSON {
		t.Fatal("receive replay changed server JSON")
	}

	secondReceipt := `{"receipt_date":"2026-11-16","note":"Second partial delivery","lines":[{"line_number":1,"quantity":"0.25","warehouse":"A-02"}]}`
	code, body, secondJSON, stderr := run("prep", secondReceipt, "purchase", "receive", id, "--version", "4", "--input", "-", "--idempotency-key", "cli-purchase-receive-2")
	secondOrder := requirePurchaseCLISuccess(t, code, body, secondJSON, stderr)
	remaining = body["remaining_quantities"].([]any)
	if secondOrder["version"] != float64(5) || len(secondOrder["receipts"].([]any)) != 2 ||
		remaining[0].(map[string]any)["quantity"] != "1" || remaining[1].(map[string]any)["quantity"] != "0.75" {
		t.Fatalf("second receiving = %+v", body)
	}

	code, _, deniedOut, deniedErr := run("appr", secondReceipt, "purchase", "receive", id, "--version", "5", "--input", "-", "--idempotency-key", "cli-purchase-receive-denied")
	requirePurchaseCLIError(t, code, 3, deniedOut, deniedErr, "permission_denied")
	code, _, staleOut, staleErr := run("prep", secondReceipt, "purchase", "receive", id, "--version", "3", "--input", "-", "--idempotency-key", "cli-purchase-receive-stale")
	requirePurchaseCLIError(t, code, 5, staleOut, staleErr, "conflict")
	code, _, deniedOut, deniedErr = run("prep", "", "purchase", "close", id, "--version", "5", "--reason", "Not allowed", "--idempotency-key", "cli-purchase-close-denied")
	requirePurchaseCLIError(t, code, 3, deniedOut, deniedErr, "permission_denied")

	code, body, closedJSON, stderr := run("appr", "", "purchase", "close", id, "--version", "5", "--reason", "Receiving complete for this order", "--idempotency-key", "cli-purchase-close")
	closed := requirePurchaseCLISuccess(t, code, body, closedJSON, stderr)
	if closed["version"] != float64(6) || closed["status"] != "closed" || closed["closed_by"] != "cli-purchase-approver" ||
		closed["close_reason"] != "Receiving complete for this order" || len(closed["receipts"].([]any)) != 2 {
		t.Fatalf("closed = %+v", closed)
	}
	code, replayed, replayJSON, stderr = run("appr", "", "purchase", "close", id, "--version", "5", "--reason", "Receiving complete for this order", "--idempotency-key", "cli-purchase-close")
	requirePurchaseCLISuccess(t, code, replayed, replayJSON, stderr)
	if replayJSON != closedJSON {
		t.Fatal("close replay changed server JSON")
	}

	code, _, notFoundOut, notFoundErr := run("prep", "", "purchase", "get", "missing-purchase")
	requirePurchaseCLIError(t, code, 4, notFoundOut, notFoundErr, "not_found")
	code, _, authOut, authErr := run("wrong", "", "purchase", "list")
	requirePurchaseCLIError(t, code, 3, authOut, authErr, "authentication_required")
	code, _, invalidOut, invalidErr := run("prep", `{"lines":`, "purchase", "create", "--input", "-")
	requirePurchaseCLIError(t, code, 2, invalidOut, invalidErr, "invalid_json")
	code, _, roleOut, roleErr := run("appr", purchaseCLIInput, "purchase", "create", "--input", "-", "--idempotency-key", "cli-purchase-role-denied")
	requirePurchaseCLIError(t, code, 3, roleOut, roleErr, "permission_denied")
	code, body, reportJSON, stderr := run("appr", "", "expense", "approved-total")
	if code != 0 || stderr != "" || body["report"].(map[string]any)["count"] != float64(0) {
		t.Fatalf("purchase created approved expense: exit = %d, stdout = %s, stderr = %s", code, reportJSON, stderr)
	}

	voidInput := strings.Replace(purchaseCLIInput, "PO-CLI-042", "PO-VOID-042", 1)
	code, body, voidDraftJSON, stderr := run("prep", voidInput, "purchase", "create", "--input", "-", "--idempotency-key", "cli-purchase-void-create")
	voidDraft := requirePurchaseCLISuccess(t, code, body, voidDraftJSON, stderr)
	voidID := voidDraft["id"].(string)
	code, body, voidIssueJSON, stderr := run("prep", "", "purchase", "issue", voidID, "--version", "1", "--idempotency-key", "cli-purchase-void-issue")
	voidIssued := requirePurchaseCLISuccess(t, code, body, voidIssueJSON, stderr)
	if voidIssued["status"] != "issued" || voidIssued["number"] == "" {
		t.Fatalf("automatic issue = %+v", voidIssued)
	}
	code, body, voidedJSON, stderr := run("appr", "", "purchase", "void", voidID, "--version", "2", "--reason", "Supplier cancelled / ซัพพลายเออร์ยกเลิก", "--idempotency-key", "cli-purchase-void")
	voided := requirePurchaseCLISuccess(t, code, body, voidedJSON, stderr)
	if voided["version"] != float64(3) || voided["status"] != "void" || voided["void_reason"] != "Supplier cancelled / ซัพพลายเออร์ยกเลิก" {
		t.Fatalf("voided = %+v", voided)
	}
	code, replayed, replayJSON, stderr = run("appr", "", "purchase", "void", voidID, "--version", "2", "--reason", "Supplier cancelled / ซัพพลายเออร์ยกเลิก", "--idempotency-key", "cli-purchase-void")
	requirePurchaseCLISuccess(t, code, replayed, replayJSON, stderr)
	if replayJSON != voidedJSON {
		t.Fatal("void replay changed server JSON")
	}
	code, _, conflictOut, conflictErr := run("appr", "", "purchase", "void", voidID, "--version", "2", "--reason", "Changed", "--idempotency-key", "cli-purchase-void")
	requirePurchaseCLIError(t, code, 5, conflictOut, conflictErr, "conflict")

	server.Close()
	code, _, transportOut, transportErr := run("prep", "", "purchase", "get", id)
	requirePurchaseCLIError(t, code, 1, transportOut, transportErr, "request failed:")
}
