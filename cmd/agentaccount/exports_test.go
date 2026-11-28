package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentaccount/accounting"
	"agentaccount/httpapi"
	"agentaccount/party"
	"agentaccount/sqlite"

	"github.com/xuri/excelize/v2"
)

func TestRealAccountantExportCLIThroughHTTPAndSQLite(t *testing.T) {
	binary := buildCLI(t)
	store, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateCompanyProfile(context.Background(), party.CompanyProfile{
		CompanyID: "export-cli-company", LegalName: "CLI Export Buyer บริษัท ทดสอบ", Address: "1 Fictional Road", TaxID: "0105551111111", Branch: "00000", OutputLanguage: "th", TimeZone: "Asia/Bangkok",
	}); err != nil {
		t.Fatal(err)
	}
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"prep":  {UserID: "export-cli-preparer", CompanyID: "export-cli-company", Role: party.RolePreparer},
		"appr":  {UserID: "export-cli-approver", CompanyID: "export-cli-company", Role: party.RoleApprover},
		"owner": {UserID: "export-cli-owner", CompanyID: "export-cli-company", Role: party.RoleOwner},
		"other": {UserID: "export-cli-other", CompanyID: "export-cli-other-company", Role: party.RoleOwner},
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

	expenseInput := writeCLIInput(t, "export-expense.json", `{"supplier":{"supplier_id":"sup-export-cli","legal_name":"CLI Export Supplier บริษัท สมมุติ","tax_id":"0105553333333","branch":"00000","address":""},"document_date":"2026-11-14","supplier_document_number":"BILL-EXPORT-CLI","project":"Export CLI","reference":"","remarks":"","internal_notes":"Compiled private note","withholding_rate":"3","lines":[{"number":1,"description":"Consulting","category_code":"PROFESSIONAL","category_name":"Professional services","quantity":"1","unit":"job","unit_price":"1000.00","discount":"0.00","vat_treatment":"excluded","vat_rate":"7"}]}`)
	code, created, stdout, stderr := run("prep", "", "expense", "create", "--input", expenseInput, "--idempotency-key", "export-cli-expense-create")
	if code != 0 || stderr != "" {
		t.Fatalf("expense create code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	expenseID := created["expense"].(map[string]any)["id"].(string)
	code, _, stdout, stderr = run("prep", "", "expense", "submit", expenseID, "--version", "1", "--idempotency-key", "export-cli-expense-submit")
	if code != 0 {
		t.Fatalf("expense submit code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	code, _, stdout, stderr = run("appr", "", "expense", "approve", expenseID, "--version", "2", "--idempotency-key", "export-cli-expense-approve")
	if code != 0 {
		t.Fatalf("expense approve code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	filter := `{"period_start":"2026-11-01","period_end":"2026-11-30","date_basis":"document_date","time_zone":"Asia/Bangkok","schema_version":"1.0","granularity":"document_and_lines"}`
	code, preview, stdout, stderr := run("owner", filter, "export", "preview", "--input", "-", "--output", "json")
	if code != 0 || stderr != "" || preview["preview"].(map[string]any)["row_counts"].(map[string]any)["ExpenseReport"] != float64(1) {
		t.Fatalf("preview code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	filterInput := writeCLIInput(t, "export-filter.json", filter)
	code, created, stdout, stderr = run("owner", "", "export", "create", "--input", filterInput, "--idempotency-key", "export-cli-job", "--output", "json")
	if code != 0 || stderr != "" {
		t.Fatalf("export create code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	job := created["export"].(map[string]any)
	jobID := job["id"].(string)
	if job["status"] != "succeeded" || job["checksum_sha256"] == "" || job["row_counts"].(map[string]any)["Manifest"] != float64(20) {
		t.Fatalf("export job = %+v", job)
	}
	code, replayed, _, _ := run("owner", "", "export", "create", "--input", filterInput, "--idempotency-key", "export-cli-job")
	if code != 0 || replayed["export"].(map[string]any)["id"] != jobID {
		t.Fatalf("export replay code=%d body=%+v", code, replayed)
	}
	changedInput := writeCLIInput(t, "export-filter-changed.json", strings.Replace(filter, "2026-11-01", "2026-11-02", 1))
	code, _, stdout, stderr = run("owner", "", "export", "create", "--input", changedInput, "--idempotency-key", "export-cli-job")
	if code != 5 || stdout != "" || !strings.Contains(stderr, "conflict") {
		t.Fatalf("changed replay code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	code, fetched, stdout, stderr := run("owner", "", "export", "get", jobID, "--output", "json")
	if code != 0 || stderr != "" || fetched["export"].(map[string]any)["status"] != "succeeded" {
		t.Fatalf("export get code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	workbookPath := filepath.Join(t.TempDir(), "compiled-accountant.xlsx")
	code, metadata, stdout, stderr := run("owner", "", "export", "download", jobID, "--file", workbookPath, "--output", "json")
	if code != 0 || stderr != "" || !strings.HasSuffix(stdout, "\n") {
		t.Fatalf("download code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	content, err := os.ReadFile(workbookPath)
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(content))
	if metadata["export_id"] != jobID || metadata["path"] != workbookPath || metadata["sha256"] != digest || metadata["bytes"] != float64(len(content)) {
		t.Fatalf("download metadata = %+v", metadata)
	}
	file, err := excelize.OpenReader(bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if strings.Join(file.GetSheetList(), ",") != strings.Join(accounting.ExportSheets, ",") {
		t.Fatalf("compiled workbook sheets = %v", file.GetSheetList())
	}
	if value, _ := file.GetCellValue("ExpenseReport", "C7"); value != expenseID {
		t.Fatalf("compiled workbook expense = %q", value)
	}
	if value, _ := file.GetCellValue("ExpenseReport", "H7", excelize.Options{RawCellValue: true}); value != "1000.00" {
		t.Fatalf("compiled workbook amount = %q", value)
	}
	if value, _ := file.GetCellValue("ExpenseReport", "J7", excelize.Options{RawCellValue: true}); value != "1070.00" {
		t.Fatalf("compiled workbook gross = %q", value)
	}
	if value, _ := file.GetCellValue("ExpenseReport", "T7"); value != "" {
		t.Fatalf("compiled workbook notes = %q", value)
	}
	code, _, stdout, stderr = run("owner", "", "export", "download", jobID, "--file", workbookPath)
	if code != 5 || stdout != "" || !strings.Contains(stderr, "destination already exists") {
		t.Fatalf("no-clobber code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	request, err := http.NewRequest(http.MethodGet, server.URL+"/api/v1/exports/"+jobID+"/audit", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer owner")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var audit map[string]any
	if err := json.NewDecoder(response.Body).Decode(&audit); err != nil {
		t.Fatal(err)
	}
	events := audit["audit_events"].([]any)
	if response.StatusCode != http.StatusOK || len(events) != 4 || events[3].(map[string]any)["agent_id"] != "cli-e2e" {
		t.Fatalf("compiled CLI audit = %d %+v", response.StatusCode, audit)
	}

	for _, token := range []string{"prep", "appr"} {
		code, _, stdout, stderr = run(token, filter, "export", "preview", "--input", "-")
		if code != 3 || stdout != "" || !strings.Contains(stderr, "permission_denied") {
			t.Fatalf("%s export code=%d stdout=%q stderr=%q", token, code, stdout, stderr)
		}
	}
	code, _, stdout, _ = run("other", "", "export", "get", jobID)
	if code != 4 || stdout != "" {
		t.Fatalf("cross-company export code=%d stdout=%q", code, stdout)
	}
	code, _, stdout, _ = run("owner", "", "export", "create", "--input", filterInput)
	if code != 2 || stdout != "" {
		t.Fatalf("missing idempotency key code=%d stdout=%q", code, stdout)
	}
}
