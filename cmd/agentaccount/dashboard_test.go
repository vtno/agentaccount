package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentaccount/httpapi"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/sqlite"

	"github.com/xuri/excelize/v2"
)

func TestRealDashboardCLIAndXLSXReconciliationThroughHTTP(t *testing.T) {
	binary := buildCLI(t)
	store, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateCompanyProfile(context.Background(), party.CompanyProfile{
		CompanyID: "dash-cli-company", LegalName: "CLI Dashboard Co. บริษัท ทดสอบ", Address: "1 Fictional Road", TaxID: "0105551111111", Branch: "00000", OutputLanguage: "th", TimeZone: "Asia/Bangkok",
	}); err != nil {
		t.Fatal(err)
	}
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"prep":  {UserID: "dash-cli-preparer", CompanyID: "dash-cli-company", Role: party.RolePreparer},
		"appr":  {UserID: "dash-cli-approver", CompanyID: "dash-cli-company", Role: party.RoleApprover},
		"owner": {UserID: "dash-cli-owner", CompanyID: "dash-cli-company", Role: party.RoleOwner},
		"other": {UserID: "dash-cli-other", CompanyID: "dash-cli-other-company", Role: party.RoleOwner},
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

	// 1. Issued Purchase Order (open commitment, excluded from approved expenses).
	poInput := writeCLIInput(t, "dash-po.json", purchaseCLIInput)
	code, body, stdout, stderr := run("prep", "", "purchase", "create", "--input", poInput, "--idempotency-key", "dash-cli-po-create")
	if code != 0 || stderr != "" {
		t.Fatalf("po create = %d %s %s", code, stdout, stderr)
	}
	poID := body["purchase_order"].(map[string]any)["id"].(string)
	code, poBody, stdout, stderr := run("prep", "", "purchase", "issue", poID, "--version", "1", "--idempotency-key", "dash-cli-po-issue")
	if code != 0 || stderr != "" {
		t.Fatalf("po issue = %d %s %s", code, stdout, stderr)
	}
	poGross := poBody["purchase_order"].(map[string]any)["totals"].(map[string]any)["gross"].(string)

	// 2. Approved expense + partial outgoing cash & confirmed WHT, plus draft + submitted expenses.
	expenseJSON := `{"supplier":{"supplier_id":"sup-dash-cli","legal_name":"CLI Dashboard Supplier บริษัท สมมุติ","tax_id":"0105553333333","branch":"00000","address":""},"document_date":"2026-11-14","supplier_document_number":"BILL-DASH-CLI","project":"Dashboard CLI","reference":"","remarks":"","internal_notes":"Private note","withholding_rate":"3","lines":[{"number":1,"description":"Consulting","category_code":"PROFESSIONAL","category_name":"Professional services","quantity":"1","unit":"job","unit_price":"1000.00","discount":"0.00","vat_treatment":"excluded","vat_rate":"7"}]}`
	expInput := writeCLIInput(t, "dash-expense-approved.json", expenseJSON)
	code, createdExp, stdout, stderr := run("prep", "", "expense", "create", "--input", expInput, "--idempotency-key", "dash-cli-exp-create")
	if code != 0 {
		t.Fatalf("expense create = %d %s %s", code, stdout, stderr)
	}
	expID := createdExp["expense"].(map[string]any)["id"].(string)
	if code, _, stdout, stderr := run("prep", "", "expense", "submit", expID, "--version", "1", "--idempotency-key", "dash-cli-exp-submit"); code != 0 {
		t.Fatalf("expense submit = %d %s %s", code, stdout, stderr)
	}
	if code, _, stdout, stderr := run("appr", "", "expense", "approve", expID, "--version", "2", "--idempotency-key", "dash-cli-exp-approve"); code != 0 {
		t.Fatalf("expense approve = %d %s %s", code, stdout, stderr)
	}
	outPayInput := writeCLIInput(t, "dash-out-pay.json", fmt.Sprintf(`{"payment_date":"2026-11-15","method":"bank_transfer","reference":"OUT-DASH-CLI","cash":"200.00","allocations":[{"expense_id":%q,"cash":"200.00","confirmed_withholding":"10.00","withholding_reference":"WHT-OUT-001"}]}`, expID))
	if code, _, stdout, stderr := run("appr", "", "payment", "create", "--input", outPayInput, "--idempotency-key", "dash-cli-out-pay"); code != 0 {
		t.Fatalf("outgoing payment = %d %s %s", code, stdout, stderr)
	}
	if code, _, stdout, stderr := run("prep", "", "expense", "create", "--input", expInput, "--idempotency-key", "dash-cli-draft-exp"); code != 0 {
		t.Fatalf("draft expense = %d %s %s", code, stdout, stderr)
	}
	subInput := writeCLIInput(t, "dash-expense-sub.json", strings.Replace(expenseJSON, "BILL-DASH-CLI", "BILL-DASH-SUB", 1))
	code, subBody, stdout, stderr := run("prep", "", "expense", "create", "--input", subInput, "--idempotency-key", "dash-cli-sub-exp")
	if code != 0 {
		t.Fatalf("sub create = %d %s %s", code, stdout, stderr)
	}
	subID := subBody["expense"].(map[string]any)["id"].(string)
	if code, _, stdout, stderr := run("prep", "", "expense", "submit", subID, "--version", "1", "--idempotency-key", "dash-cli-sub-submit"); code != 0 {
		t.Fatalf("sub submit = %d %s %s", code, stdout, stderr)
	}

	// 3. Issued invoice + incoming partial cash & confirmed WHT + credit note on different tax_date + overdue invoice.
	custInput := writeCLIInput(t, "dash-customer.json", `{"role":"customer","legal_name":"CLI Dashboard Customer บริษัท ตัวอย่าง","display_name":"Dash Customer","tax_id":"0105557777777","branch":"00000","address":"1 Fictional Road","email":"dash-customer@example.test","phone":"021234567","default_payment_terms":""}`)
	code, custBody, stdout, stderr := run("prep", "", "contacts", "create", "--input", custInput, "--idempotency-key", "dash-cli-customer")
	if code != 0 {
		t.Fatalf("customer create = %d %s %s", code, stdout, stderr)
	}
	customerID := custBody["contact"].(map[string]any)["id"].(string)
	invJSON := strings.NewReplacer("CUSTOMER_ID", customerID, "PROJECT_ID", "", `"type":"quotation"`, `"type":"invoice"`).Replace(salesCLIInput)
	invFile := writeCLIInput(t, "dash-inv.json", invJSON)
	code, invBody, stdout, stderr := run("prep", "", "sales", "create", "--input", invFile, "--idempotency-key", "dash-cli-inv-create")
	if code != 0 {
		t.Fatalf("invoice create = %d %s %s", code, stdout, stderr)
	}
	invID := invBody["sales_document"].(map[string]any)["id"].(string)
	invGross, err := money.Parse(invBody["sales_document"].(map[string]any)["totals"].(map[string]any)["gross"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if code, _, stdout, stderr := run("prep", "", "sales", "issue", invID, "--version", "1", "--idempotency-key", "dash-cli-inv-issue"); code != 0 {
		t.Fatalf("invoice issue = %d %s %s", code, stdout, stderr)
	}
	inPayFile := writeCLIInput(t, "dash-in-pay.json", fmt.Sprintf(`{"payment_date":"2026-11-15","method":"bank_transfer","reference":"IN-DASH-CLI","cash":"300.00","allocations":[{"invoice_id":%q,"cash":"300.00","confirmed_withholding":"15.00","withholding_reference":"WHT-IN-001"}]}`, invID))
	if code, _, stdout, stderr := run("appr", "", "payments", "incoming", "record", "--input", inPayFile, "--idempotency-key", "dash-cli-in-pay"); code != 0 {
		t.Fatalf("incoming payment = %d %s %s", code, stdout, stderr)
	}
	cnJSON := strings.Replace(adjustmentCLIInput(invID, "credit_note"), `"document_date":"2026-11-17"`, `"document_date":"2026-11-15"`, 1)
	cnFile := writeCLIInput(t, "dash-cn.json", cnJSON)
	code, cnBody, stdout, stderr := run("prep", "", "credit-note", "create", "--input", cnFile, "--idempotency-key", "dash-cli-cn-create")
	if code != 0 {
		t.Fatalf("cn create = %d %s %s", code, stdout, stderr)
	}
	cnID := cnBody["sales_document"].(map[string]any)["id"].(string)
	if code, _, stdout, stderr := run("prep", "", "credit-note", "issue", cnID, "--version", "1", "--idempotency-key", "dash-cli-cn-issue"); code != 0 {
		t.Fatalf("cn issue = %d %s %s", code, stdout, stderr)
	}

	overdueJSON := strings.NewReplacer(`"document_date":"2026-11-14"`, `"document_date":"2026-10-01"`, `"due_date":"2026-11-30"`, `"due_date":"2026-10-15"`).Replace(invJSON)
	overdueFile := writeCLIInput(t, "dash-overdue.json", overdueJSON)
	code, overdueBody, stdout, stderr := run("prep", "", "sales", "create", "--input", overdueFile, "--idempotency-key", "dash-cli-overdue-create")
	if code != 0 {
		t.Fatalf("overdue create = %d %s %s", code, stdout, stderr)
	}
	overdueID := overdueBody["sales_document"].(map[string]any)["id"].(string)
	if code, _, stdout, stderr := run("prep", "", "sales", "issue", overdueID, "--version", "1", "--idempotency-key", "dash-cli-overdue-issue"); code != 0 {
		t.Fatalf("overdue issue = %d %s %s", code, stdout, stderr)
	}

	// 4. Create & download accountant XLSX export for identical window.
	filter := `{"period_start":"2026-11-01","period_end":"2026-11-30","date_basis":"document_date","time_zone":"Asia/Bangkok","schema_version":"1.0","granularity":"document_and_lines"}`
	code, exportBody, stdout, stderr := run("owner", filter, "export", "create", "--input", "-", "--idempotency-key", "dash-cli-export")
	if code != 0 {
		t.Fatalf("export create = %d %s %s", code, stdout, stderr)
	}
	jobID := exportBody["export"].(map[string]any)["id"].(string)
	xlsxPath := filepath.Join(t.TempDir(), "dash-reconcile.xlsx")
	if code, _, stdout, stderr := run("owner", "", "export", "download", jobID, "--file", xlsxPath); code != 0 {
		t.Fatalf("export download = %d %s %s", code, stdout, stderr)
	}
	content, err := os.ReadFile(xlsxPath)
	if err != nil {
		t.Fatal(err)
	}
	workbook, err := excelize.OpenReader(bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	defer workbook.Close()

	// 5. Run agentaccount dashboard get and reconcile every Summary row with the XLSX workbook!
	code, dashBody, stdout, stderr := run("owner", "", "dashboard", "get", "--from", "2026-11-01", "--to", "2026-11-30", "--date-basis", "document_date", "--time-zone", "Asia/Bangkok", "--output", "json")
	if code != 0 || stderr != "" || !strings.HasSuffix(stdout, "\n") {
		t.Fatalf("dashboard get = %d stdout=%q stderr=%q", code, stdout, stderr)
	}
	dash := dashBody["dashboard"].(map[string]any)
	measures := dash["measures"].(map[string]any)
	if measures["open_purchase_commitments"].(map[string]any)["excluded_from_expenses"] != true ||
		measures["open_purchase_commitments"].(map[string]any)["gross"] != poGross ||
		measures["approved_expenses"].(map[string]any)["gross"] != "1070.00" ||
		measures["cash_movement"].(map[string]any)["is_bank_balance"] != false ||
		measures["cash_movement"].(map[string]any)["net_cash_movement"] != "100.00" {
		t.Fatalf("cli dashboard measures = %+v", measures)
	}
	receivables := measures["outstanding_receivables"].(map[string]any)
	wantInvOutstanding := money.THB(invGross.Satang() - 31500).String()
	if receivables["outstanding_total"] != wantInvOutstanding {
		t.Fatalf("receivables outstanding_total = %v, want %s", receivables["outstanding_total"], wantInvOutstanding)
	}
	summary := dash["export_summary"].([]any)
	if len(summary) != 8 {
		t.Fatalf("expected 8 summary rows, got %d", len(summary))
	}
	for i, raw := range summary {
		item := raw.(map[string]any)
		row := i + 2
		xlsxMeasure, _ := workbook.GetCellValue("Summary", fmt.Sprintf("A%d", row))
		xlsxBasis, _ := workbook.GetCellValue("Summary", fmt.Sprintf("B%d", row))
		xlsxCount, _ := workbook.GetCellValue("Summary", fmt.Sprintf("C%d", row), excelize.Options{RawCellValue: true})
		xlsxAmount, _ := workbook.GetCellValue("Summary", fmt.Sprintf("D%d", row), excelize.Options{RawCellValue: true})
		parsed, err := money.Parse(item["amount"].(string))
		if err != nil {
			t.Fatal(err)
		}
		if xlsxMeasure != item["measure"] || xlsxBasis != item["date_basis"] ||
			xlsxCount != fmt.Sprintf("%d", int(item["count"].(float64))) ||
			xlsxAmount != parsed.String() {
			t.Fatalf("XLSX Summary row %d (%s/%s/%s/%s) != CLI dashboard (%+v)", row, xlsxMeasure, xlsxBasis, xlsxCount, xlsxAmount, item)
		}
		if item["measure"] == "Outstanding receivable" && receivables["net_after_adjustments"] != parsed.String() {
			t.Fatalf("receivables net_after_adjustments %v != XLSX Summary %s", receivables["net_after_adjustments"], parsed.String())
		}
	}
	if queues := dash["queues"].(map[string]any); queues["recent_exports"].(map[string]any)["total_count"] != float64(1) ||
		queues["overdue_invoices"].(map[string]any)["total_count"] != float64(1) ||
		queues["drafts"].(map[string]any)["total_count"] != float64(1) ||
		queues["expenses_awaiting_review"].(map[string]any)["total_count"] != float64(1) {
		t.Fatalf("cli owner queues = %+v", queues)
	}

	// Verify tax_date basis & role gating + company isolation.
	code, taxBody, stdout, stderr := run("appr", "", "dashboard", "get", "--from", "2026-11-17", "--to", "2026-11-17", "--date-basis", "tax_date")
	if code != 0 || stderr != "" {
		t.Fatalf("approver tax_date dashboard = %d %s %s", code, stdout, stderr)
	}
	taxDash := taxBody["dashboard"].(map[string]any)
	if _, hasExports := taxDash["queues"].(map[string]any)["recent_exports"]; hasExports {
		t.Fatalf("approver unexpectedly saw recent_exports")
	}
	taxMeasures := taxDash["measures"].(map[string]any)
	if taxMeasures["issued_sales"].(map[string]any)["credit_note_count"] != float64(1) {
		t.Fatalf("tax_date sales = %+v", taxMeasures)
	}
	if taxMeasures["approved_expenses"].(map[string]any)["date_basis"] != "document_date" ||
		taxMeasures["outstanding_payables"].(map[string]any)["date_basis"] != "document_date" {
		t.Fatalf("tax_date expense measures must stay document_date: %+v", taxMeasures)
	}
	for _, rawRow := range taxDash["export_summary"].([]any) {
		row := rawRow.(map[string]any)
		if (row["measure"] == "Approved expenses" || row["measure"] == "Outstanding payable") && row["date_basis"] != "document_date" {
			t.Fatalf("tax_date export_summary %v lost document_date basis: %+v", row["measure"], row)
		}
	}
	if code, _, stdout, _ := run("other", "", "dashboard", "get"); code != 4 || stdout != "" {
		t.Fatalf("other company code=%d stdout=%q, want exit 4", code, stdout)
	}
}
