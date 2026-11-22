package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/httpapi"
	"agentaccount/party"
	"agentaccount/sqlite"
)

type cliClock struct{}

func (cliClock) Now() time.Time { return time.Date(2026, 11, 15, 11, 0, 0, 0, time.UTC) }

type cliIDs struct{ n int }

func (g *cliIDs) NewID() (string, error) { g.n++; return fmt.Sprintf("exp-cli-%03d", g.n), nil }

func buildCLI(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "agentaccount")
	build := exec.Command("go", "build", "-o", binary, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, output)
	}
	return binary
}

func runCLI(t *testing.T, binary, baseURL, token, stdin string, args ...string) (int, map[string]any, string, string) {
	t.Helper()
	command := exec.Command(binary, args...)
	command.Env = append(os.Environ(), "AGENTACCOUNT_URL="+baseURL, "AGENTACCOUNT_TOKEN="+token, "AGENTACCOUNT_AGENT_ID=cli-e2e")
	command.Stdin = strings.NewReader(stdin)
	var stdout, stderr strings.Builder
	command.Stdout, command.Stderr = &stdout, &stderr
	err := command.Run()
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatalf("run CLI: %v", err)
	}
	var decoded map[string]any
	if stdout.Len() > 0 {
		if err := json.Unmarshal([]byte(stdout.String()), &decoded); err != nil {
			t.Fatalf("stdout is not one JSON result: %v\n%s\nstderr: %s", err, stdout.String(), stderr.String())
		}
	}
	return code, decoded, stdout.String(), stderr.String()
}

func writeCLIInput(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestServeHandlerWiresPurchaseOrders(t *testing.T) {
	store, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"prep": {UserID: "serve-preparer", CompanyID: "serve-company", Role: party.RolePreparer},
	})
	handler, err := newHandler(store, auth, cliClock{}, &cliIDs{})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/purchase-orders", strings.NewReader(`{"buyer":"Serve wiring","lines":[]}`))
	request.Header.Set("Authorization", "Bearer prep")
	request.Header.Set("Idempotency-Key", "serve-purchase-create")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("serve purchase create = %d %s", response.Code, response.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	record := body["purchase_order"].(map[string]any)
	if record["id"] != "exp-cli-001" || record["company_id"] != "serve-company" || record["status"] != "draft" || record["version"] != float64(1) {
		t.Fatalf("serve purchase response = %+v", record)
	}
}

func TestRealCLIExpensePurchaseLink(t *testing.T) {
	binary := buildCLI(t)
	store, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateCompanyProfile(context.Background(), party.CompanyProfile{CompanyID: "link-company", LegalName: "CLI Link Buyer", Address: "1 Fictional Road", TaxID: "0105555555555", Branch: "00000", OutputLanguage: "en"}); err != nil {
		t.Fatal(err)
	}
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"prep":  {UserID: "link-preparer", CompanyID: "link-company", Role: party.RolePreparer},
		"appr":  {UserID: "link-approver", CompanyID: "link-company", Role: party.RoleApprover},
		"other": {UserID: "other-preparer", CompanyID: "other-company", Role: party.RolePreparer},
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
	purchaseInput := writeCLIInput(t, "link-purchase.json", `{"supplier":{"supplier_id":"sup-cli-link","legal_name":"CLI Link Supplier","tax_id":"0105554444444","branch":"00000","address":""},"buyer":"Purchasing","document_date":"2026-11-14","due_date":"","credit_days":0,"project":"","reference":"","remarks":"","internal_notes":"","warehouse":"","withholding_rate":"0","lines":[{"number":1,"description":"Service","category_code":"SERVICES","category_name":"Services","quantity":"1","unit":"job","unit_price":"1000.00","discount":"0.00","vat_treatment":"none","vat_rate":"0"}]}`)
	code, createdPO, stdout, stderr := run("prep", "purchase", "create", "--input", purchaseInput, "--idempotency-key", "cli-link-po-create")
	if code != 0 || stdout == "" || stderr != "" {
		t.Fatalf("PO create code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	poID := createdPO["purchase_order"].(map[string]any)["id"].(string)
	code, _, stdout, stderr = run("prep", "purchase", "issue", poID, "--version", "1", "--number", "PO-CLI-LINK", "--idempotency-key", "cli-link-po-issue")
	if code != 0 {
		t.Fatalf("PO issue code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	expenseInput := writeCLIInput(t, "link-expense.json", `{"supplier":{"supplier_id":"sup-cli-link","legal_name":"CLI Link Supplier","tax_id":"0105554444444","branch":"00000","address":""},"document_date":"2026-11-14","supplier_document_number":"BILL-CLI-LINK","project":"","reference":"","remarks":"","internal_notes":"","withholding_rate":"0","lines":[{"number":1,"description":"Service","category_code":"SERVICES","category_name":"Services","quantity":"1","unit":"job","unit_price":"1000.00","discount":"0.00","vat_treatment":"none","vat_rate":"0"}]}`)
	code, created, _, _ := run("prep", "expense", "create", "--input", expenseInput, "--idempotency-key", "cli-link-expense-create")
	if code != 0 {
		t.Fatalf("expense create code=%d", code)
	}
	expenseID := created["expense"].(map[string]any)["id"].(string)
	code, linked, stdout, stderr := run("prep", "expense", "link", expenseID, "--purchase-order", poID, "--version", "1", "--idempotency-key", "cli-expense-link")
	if code != 0 || stdout == "" || stderr != "" || linked["expense"].(map[string]any)["purchase_order_id"] != poID || linked["expense"].(map[string]any)["version"] != float64(2) {
		t.Fatalf("link code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	original := linked
	code, unlinked, stdout, stderr := run("prep", "expense", "unlink", expenseID, "--purchase-order", "ignored", "--version", "2", "--idempotency-key", "cli-expense-unlink")
	if code != 0 || stdout == "" || stderr != "" || unlinked["expense"].(map[string]any)["purchase_order_id"] != "" || unlinked["expense"].(map[string]any)["version"] != float64(3) {
		t.Fatalf("unlink code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	code, replayed, stdout, stderr := run("prep", "expense", "link", expenseID, "--purchase-order", poID, "--version", "1", "--idempotency-key", "cli-expense-link")
	if code != 0 || stdout == "" || stderr != "" || !reflect.DeepEqual(replayed, original) {
		t.Fatalf("link replay code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	for _, test := range []struct {
		name string
		args []string
		code int
		text string
	}{
		{name: "zero version", args: []string{"expense", "link", expenseID, "--purchase-order", poID, "--version", "0", "--idempotency-key", "key"}, code: 2, text: "usage:"},
		{name: "blank key", args: []string{"expense", "link", expenseID, "--purchase-order", poID, "--version", "1", "--idempotency-key", " "}, code: 2, text: "usage:"},
		{name: "blank PO", args: []string{"expense", "link", expenseID, "--purchase-order", " ", "--version", "1", "--idempotency-key", "key"}, code: 2, text: "usage:"},
		{name: "unlink key", args: []string{"expense", "unlink", expenseID, "--version", "3", "--idempotency-key", ""}, code: 2, text: "usage:"},
		{name: "authentication", args: []string{"expense", "link", expenseID, "--purchase-order", poID, "--version", "1", "--idempotency-key", "auth-link"}, code: 3, text: "authentication_required"},
		{name: "changed replay", args: []string{"expense", "link", expenseID, "--purchase-order", poID, "--version", "3", "--idempotency-key", "cli-expense-link"}, code: 5, text: "conflict"},
		{name: "stale", args: []string{"expense", "unlink", expenseID, "--version", "2", "--idempotency-key", "stale-unlink"}, code: 5, text: "conflict"},
	} {
		t.Run(test.name, func(t *testing.T) {
			token := "prep"
			if test.name == "authentication" {
				token = "wrong"
			}
			code, _, stdout, stderr := run(token, test.args...)
			if code != test.code || stdout != "" || !strings.Contains(stderr, test.text) {
				t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
		})
	}
	code, _, stdout, stderr = run("appr", "expense", "link", expenseID, "--purchase-order", poID, "--version", "3", "--idempotency-key", "role-link")
	if code != 3 || stdout != "" || !strings.Contains(stderr, "permission_denied") {
		t.Fatalf("role code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	code, _, stdout, _ = run("other", "expense", "unlink", expenseID, "--version", "3", "--idempotency-key", "company-unlink")
	if code != 4 || stdout != "" {
		t.Fatalf("company code=%d stdout=%q", code, stdout)
	}
}

func TestRealCLIThroughHTTP(t *testing.T) {
	binary := buildCLI(t)
	store, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"prep":  {UserID: "cli-preparer", CompanyID: "cli-company", Role: party.RolePreparer},
		"appr":  {UserID: "cli-approver", CompanyID: "cli-company", Role: party.RoleApprover},
		"owner": {UserID: "cli-owner", CompanyID: "cli-company", Role: party.RoleOwner},
	})
	ids := &cliIDs{}
	service := accounting.NewExpensesWithPurchase(store, store, cliClock{}, ids)
	payments := accounting.NewPayments(store, cliClock{}, ids)
	handler, err := httpapi.NewWithPayments(service, payments, auth)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler.Handler())
	defer server.Close()
	input := filepath.Join(t.TempDir(), "expense.json")
	content := `{"supplier":{"supplier_id":"sup-cli","legal_name":"CLI Fictional Supplier บริษัท ตัวอย่าง","tax_id":"0105553333333","branch":"00000","address":""},"document_date":"2026-11-14","supplier_document_number":"CLI-001","project":"CLI Project","reference":"","remarks":"","internal_notes":"","withholding_rate":"3","lines":[{"number":1,"description":"Consulting","category_code":"PROFESSIONAL","category_name":"Professional services","quantity":"1","unit":"job","unit_price":"1000.00","discount":"0.00","vat_treatment":"excluded","vat_rate":"7"},{"number":2,"description":"Delivery","category_code":"DELIVERY","category_name":"Delivery","quantity":"1","unit":"trip","unit_price":"100.00","discount":"0.00","vat_treatment":"none","vat_rate":"0"}]}`
	if err := os.WriteFile(input, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(token string, args ...string) (int, map[string]any, string, string) {
		return runCLI(t, binary, server.URL, token, "", args...)
	}

	code, created, stdout, stderr := run("prep", "expense", "create", "--input", input, "--idempotency-key", "cli-create-1", "--output", "json")
	if code != 0 || stderr != "" {
		t.Fatalf("create code=%d stderr=%s", code, stderr)
	}
	record := created["expense"].(map[string]any)
	if record["id"] != "exp-cli-001" || record["totals"].(map[string]any)["gross"] != "1170.00" {
		t.Fatalf("created = %+v", record)
	}
	code, replay, _, _ := run("prep", "expense", "create", "--input", input, "--idempotency-key", "cli-create-1")
	if code != 0 || replay["expense"].(map[string]any)["id"] != record["id"] {
		t.Fatalf("create replay = %d %+v", code, replay)
	}
	if stdout == "" {
		t.Fatal("create emitted no JSON")
	}
	code, submitted, _, _ := run("prep", "expense", "submit", "exp-cli-001", "--version", "1", "--idempotency-key", "cli-submit-1")
	if code != 0 || submitted["expense"].(map[string]any)["status"] != "submitted" {
		t.Fatalf("submit = %d %+v", code, submitted)
	}
	code, approved, _, _ := run("appr", "expense", "approve", "exp-cli-001", "--version", "2", "--idempotency-key", "cli-approve-1")
	if code != 0 || approved["expense"].(map[string]any)["status"] != "approved" {
		t.Fatalf("approve = %d %+v", code, approved)
	}
	code, report, _, _ := run("prep", "expense", "approved-total", "--from", "2026-11-01", "--to", "2026-11-30")
	if code != 0 || report["report"].(map[string]any)["count"] != float64(1) || report["report"].(map[string]any)["totals"].(map[string]any)["gross"] != "1170.00" {
		t.Fatalf("report = %d %+v", code, report)
	}
	code, listed, _, _ := run("prep", "expense", "list", "--status", "approved", "--party", "sup-cli", "--project", "CLI Project", "--sort", "document_date_asc", "--page", "1", "--page-size", "1")
	if code != 0 || listed["count"] != float64(1) || listed["total"] != float64(1) || listed["page"] != float64(1) || listed["page_size"] != float64(1) || listed["sort"] != "document_date_asc" {
		t.Fatalf("list = %d %+v", code, listed)
	}
	code, fetched, _, _ := run("appr", "expense", "get", "exp-cli-001")
	if code != 0 || fetched["expense"].(map[string]any)["version"] != float64(3) {
		t.Fatalf("get = %d %+v", code, fetched)
	}

	writeInput := func(name, content string) string {
		return writeCLIInput(t, name, content)
	}
	firstPaymentInput := writeInput("payment-1.json", `{"payment_date":"2026-11-15","method":"bank_transfer","reference":"CLI-PAY-1","cash":"100.00","allocations":[{"expense_id":"exp-cli-001","cash":"100.00","confirmed_withholding":"0.00"}]}`)
	code, createdPayment, stdout, stderr := run("owner", "payment", "create", "--input", firstPaymentInput, "--idempotency-key", "cli-pay-1", "--output", "json")
	firstPayment := createdPayment["payment"].(map[string]any)
	if code != 0 || stderr != "" || stdout == "" || firstPayment["cash"] != "100.00" || firstPayment["status"] != "recorded" ||
		len(firstPayment["next_actions"].([]any)) != 1 || firstPayment["web_url"] != "/payments/"+firstPayment["id"].(string) ||
		firstPayment["allocations"].([]any)[0].(map[string]any)["web_url"] != "/expenses/exp-cli-001" {
		t.Fatalf("CLI payment create code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	firstPaymentID := firstPayment["id"].(string)
	code, replayedPayment, _, _ := run("owner", "payment", "create", "--input", firstPaymentInput, "--idempotency-key", "cli-pay-1")
	if code != 0 || replayedPayment["payment"].(map[string]any)["id"] != firstPaymentID {
		t.Fatalf("CLI payment replay = %d %+v", code, replayedPayment)
	}
	code, _, deniedOut, _ := run("prep", "payment", "create", "--input", firstPaymentInput, "--idempotency-key", "cli-pay-1")
	if code != 3 || deniedOut != "" {
		t.Fatalf("CLI denied payment replay code=%d stdout=%q", code, deniedOut)
	}
	changedPaymentInput := writeInput("payment-changed.json", `{"payment_date":"2026-11-15","method":"bank_transfer","reference":"CLI-PAY-CHANGED","cash":"100.00","allocations":[{"expense_id":"exp-cli-001","cash":"100.00","confirmed_withholding":"0.00"}]}`)
	code, _, paymentConflictOut, paymentConflictErr := run("owner", "payment", "create", "--input", changedPaymentInput, "--idempotency-key", "cli-pay-1")
	if code != 5 || paymentConflictOut != "" || !strings.Contains(paymentConflictErr, "conflict") {
		t.Fatalf("CLI payment conflict code=%d stdout=%q stderr=%q", code, paymentConflictOut, paymentConflictErr)
	}
	secondPaymentInput := writeInput("payment-2.json", `{"payment_date":"2026-11-15","method":"bank_transfer","reference":"CLI-PAY-2","cash":"1037.00","allocations":[{"expense_id":"exp-cli-001","cash":"1037.00","confirmed_withholding":"33.00","withholding_reference":"CLI-WHT-CERT"}]}`)
	code, secondPayment, _, _ := run("appr", "payment", "create", "--input", secondPaymentInput, "--idempotency-key", "cli-pay-2")
	if code != 0 || secondPayment["payment"].(map[string]any)["allocations"].([]any)[0].(map[string]any)["confirmed_withholding"] != "33.00" {
		t.Fatalf("CLI second payment = %d %+v", code, secondPayment)
	}
	code, fetchedPayment, _, _ := run("prep", "payment", "get", firstPaymentID, "--output", "json")
	if code != 0 || fetchedPayment["payment"].(map[string]any)["id"] != firstPaymentID || len(fetchedPayment["payment"].(map[string]any)["next_actions"].([]any)) != 0 {
		t.Fatalf("CLI payment get = %d %+v", code, fetchedPayment)
	}
	code, history, _, _ := run("prep", "payment", "history", "exp-cli-001", "--output", "json")
	if code != 0 || history["count"] != float64(2) {
		t.Fatalf("CLI payment history = %d %+v", code, history)
	}
	code, payableList, _, _ := run("prep", "payable", "list", "--party", "sup-cli", "--status", "settled", "--from", "2026-11-14", "--to", "2026-11-14", "--sort", "document_date_asc", "--page", "1", "--page-size", "1", "--output", "json")
	payable := payableList["payables"].([]any)[0].(map[string]any)
	if code != 0 || payableList["total"] != float64(1) || payable["gross"] != "1170.00" || payable["outstanding_total"] != "0.00" {
		t.Fatalf("CLI payable list = %d %+v", code, payableList)
	}
	code, reversedPayment, _, _ := run("owner", "payment", "reverse", firstPaymentID, "--reason", "Duplicate CLI transfer", "--idempotency-key", "cli-reverse-1", "--output", "json")
	reversal := reversedPayment["payment"].(map[string]any)["reversal"].(map[string]any)
	if code != 0 || reversal["allocations"].([]any)[0].(map[string]any)["cash"] != "-100.00" {
		t.Fatalf("CLI payment reverse = %d %+v", code, reversedPayment)
	}
	code, history, _, _ = run("prep", "payment", "history", "exp-cli-001")
	if code != 0 || history["payments"].([]any)[0].(map[string]any)["reversal"] == nil {
		t.Fatalf("CLI reversed history = %d %+v", code, history)
	}
	code, outstanding, _, _ := run("prep", "payable", "list", "--outstanding", "--party", "sup-cli", "--status", "partially_paid", "--sort", "outstanding_total_desc", "--page", "1", "--page-size", "1")
	payable = outstanding["payables"].([]any)[0].(map[string]any)
	if code != 0 || outstanding["outstanding_only"] != true || payable["outstanding_cash"] != "100.00" {
		t.Fatalf("CLI outstanding list = %d %+v", code, outstanding)
	}
	invalidPaymentInput := writeInput("payment-invalid.json", `{"payment_date":"2026-11-15","method":"bank_transfer","reference":"CLI-PAY-INVALID","cash":"2000.00","allocations":[{"expense_id":"exp-cli-001","cash":"2000.00","confirmed_withholding":"0.00"}]}`)
	code, _, invalidOut, invalidErr := run("appr", "payment", "create", "--input", invalidPaymentInput, "--idempotency-key", "cli-pay-invalid")
	if code != 2 || invalidOut != "" || !strings.Contains(invalidErr, "allocations[0].cash") {
		t.Fatalf("CLI payment validation code=%d stdout=%q stderr=%q", code, invalidOut, invalidErr)
	}
	code, _, missingPaymentOut, _ := run("prep", "payment", "get", "missing-payment")
	if code != 4 || missingPaymentOut != "" {
		t.Fatalf("CLI missing payment code=%d stdout=%q", code, missingPaymentOut)
	}

	withheldContent := strings.Replace(content, `"CLI-001"`, `"CLI-WHT-001"`, 1)
	withheldContent = strings.Replace(withheldContent, `"withholding_rate":"3"`, `"withholding_rate":"100"`, 1)
	withheldContent = strings.Replace(withheldContent, `"vat_treatment":"excluded","vat_rate":"7"`, `"vat_treatment":"none","vat_rate":"0"`, 1)
	withheldExpenseInput := writeInput("expense-withheld.json", withheldContent)
	code, withheldExpense, _, _ := run("prep", "expense", "create", "--input", withheldExpenseInput, "--idempotency-key", "cli-create-withheld")
	withheldExpenseID := withheldExpense["expense"].(map[string]any)["id"].(string)
	if code != 0 || withheldExpense["expense"].(map[string]any)["totals"].(map[string]any)["gross"] != "1100.00" {
		t.Fatalf("CLI withheld expense = %d %+v", code, withheldExpense)
	}
	code, _, _, _ = run("prep", "expense", "submit", withheldExpenseID, "--version", "1", "--idempotency-key", "cli-submit-withheld")
	if code != 0 {
		t.Fatalf("CLI withheld submit = %d", code)
	}
	code, _, _, _ = run("appr", "expense", "approve", withheldExpenseID, "--version", "2", "--idempotency-key", "cli-approve-withheld")
	if code != 0 {
		t.Fatalf("CLI withheld approve = %d", code)
	}
	withholdingInput := writeInput("withholding.json", fmt.Sprintf(`{"payment_date":"2026-11-15","reference":"CLI-WHT-SETTLEMENT","allocations":[{"expense_id":%q,"confirmed_withholding":"1100.00","withholding_reference":"CLI-WHT-FULL-CERT"}]}`, withheldExpenseID))
	code, withheldPayment, _, _ := run("owner", "payment", "settle-withholding", "--input", withholdingInput, "--idempotency-key", "cli-settle-withheld", "--output", "json")
	withheld := withheldPayment["payment"].(map[string]any)
	_, hasDirection := withheld["direction"]
	_, hasMethod := withheld["method"]
	if code != 0 || withheld["kind"] != "withholding_settlement" || withheld["cash"] != "0.00" || hasDirection || hasMethod {
		t.Fatalf("CLI withholding settlement = %d %+v", code, withheldPayment)
	}
	code, withheldHistory, _, _ := run("prep", "payment", "history", withheldExpenseID)
	if code != 0 || withheldHistory["count"] != float64(1) || withheldHistory["payments"].([]any)[0].(map[string]any)["kind"] != "withholding_settlement" {
		t.Fatalf("CLI withholding history = %d %+v", code, withheldHistory)
	}

	code, _, conflictOut, conflictErr := run("prep", "expense", "update", "exp-cli-001", "--input", input, "--version", "3")
	if code != 5 || conflictOut != "" || !strings.Contains(conflictErr, "invalid_transition") {
		t.Fatalf("conflict code=%d stdout=%q stderr=%q", code, conflictOut, conflictErr)
	}
	code, _, notFoundOut, _ := run("prep", "expense", "get", "missing")
	if code != 4 || notFoundOut != "" {
		t.Fatalf("not found code=%d stdout=%q", code, notFoundOut)
	}
	code, _, authOut, _ := run("wrong", "expense", "list")
	if code != 3 || authOut != "" {
		t.Fatalf("auth code=%d stdout=%q", code, authOut)
	}
}
