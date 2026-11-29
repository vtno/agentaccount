package xlsxexport_test

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/xlsxexport"

	"github.com/xuri/excelize/v2"
)

func workbookFixture() accounting.ExportData {
	return accounting.ExportData{
		Filter:       accounting.ExportFilter{PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30", DateBasis: "document_date", TimeZone: "Asia/Bangkok", SchemaVersion: "1.0", Granularity: "document_and_lines", DocumentTypes: []string{"expense"}, Statuses: []string{"approved"}},
		Metadata:     accounting.ExportMetadata{CompanyID: "company-a", CompanyLegalName: "บริษัท ทดสอบ จำกัด", CompanyTaxID: "0105551111111", GeneratedAt: time.Date(2026, 11, 15, 10, 30, 0, 0, time.UTC), SourceTimestamp: time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC), SourceRevision: "abc123"},
		Expenses:     []accounting.ExportExpense{{DocumentID: "exp-0001", DocumentNumber: "000042", DocumentDate: "2026-11-14", SupplierName: "=1+1", SupplierTaxID: "0012345678901", SupplierBranch: "00000", Project: "+Project", TaxableBaseSatang: 10000, VATSatang: 700, GrossSatang: 10700, OutstandingSatang: 10700, Category: "Software", SupplierDocumentNumber: "BILL-0001", InternalReference: "@internal", Status: "approved", Remarks: "-remark\twith tab", InternalNotes: "must stay private"}},
		ExpenseLines: []accounting.ExportExpenseLine{{DocumentID: "exp-0001", DocumentNumber: "000042", LineNumber: 1, Description: "=HYPERLINK(\"https://invalid.example\")", Category: "Software", AccountMapping: "5000-01", TaxableBaseSatang: 10000, VATSatang: 700, GrossSatang: 10700}},
		Tax:          []accounting.ExportTax{{DocumentID: "exp-0001", DocumentNumber: "000042", DocumentType: "expense", ComponentNumber: 1, TaxInvoiceNumber: "BILL-0001", TaxInvoiceDate: "2026-11-14", CounterpartyTaxID: "0012345678901", CounterpartyBranch: "00000", TaxTreatment: "excluded", TaxableBaseSatang: 10000, VATRateBasisPoints: 700, VATSatang: 700}},
		Summary: []accounting.ExportSummary{
			{Measure: "Issued sales", DateBasis: "document_date", Currency: "THB"}, {Measure: "Approved expenses", DateBasis: "document_date", Count: 1, AmountSatang: 10700, Currency: "THB"},
			{Measure: "Incoming cash", DateBasis: "payment_date", Currency: "THB"}, {Measure: "Outgoing cash", DateBasis: "payment_date", Currency: "THB"},
			{Measure: "Net cash movement", DateBasis: "payment_date", Currency: "THB"}, {Measure: "Confirmed withholding", DateBasis: "payment_date", Currency: "THB"},
			{Measure: "Outstanding receivable", DateBasis: "document_date", Currency: "THB"}, {Measure: "Outstanding payable", DateBasis: "document_date", Count: 1, AmountSatang: 10700, Currency: "THB"},
		},
	}
}

func renderWorkbook(t *testing.T, data accounting.ExportData) ([]byte, *excelize.File) {
	t.Helper()
	content, err := xlsxexport.NewRenderer().Render(context.Background(), data)
	if err != nil {
		t.Fatal(err)
	}
	file, err := excelize.OpenReader(bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	return content, file
}

func TestWorkbookLayoutTypesSafetyAndManifest(t *testing.T) {
	content, file := renderWorkbook(t, workbookFixture())
	if got := file.GetSheetList(); strings.Join(got, ",") != strings.Join(accounting.ExportSheets, ",") {
		t.Fatalf("sheets = %v", got)
	}
	for _, sheet := range accounting.ExportSheets {
		visible, err := file.GetSheetVisible(sheet)
		if err != nil || !visible {
			t.Fatalf("%s visible = %v, %v", sheet, visible, err)
		}
	}
	for cell, expected := range map[string]string{"A1": "Expense Summary", "H5": "Home Currency", "K5": "Source Currency", "C7": "000042", "D7": "0012345678901", "E7": "=1+1", "T7": ""} {
		value, err := file.GetCellValue("ExpenseReport", cell)
		if err != nil || value != expected {
			t.Errorf("ExpenseReport %s = %q, want %q (%v)", cell, value, expected, err)
		}
	}
	if formula, err := file.GetCellFormula("ExpenseReport", "E7"); err != nil || formula != "" {
		t.Fatalf("untrusted text became formula %q, %v", formula, err)
	}
	if formula, err := file.GetCellFormula("ExpenseLines", "D2"); err != nil || formula != "" {
		t.Fatalf("line text became formula %q, %v", formula, err)
	}
	if value, _ := file.GetCellValue("ExpenseReport", "H7", excelize.Options{RawCellValue: true}); value != "100.00" {
		t.Fatalf("raw money = %q", value)
	}
	if cellType, err := file.GetCellType("ExpenseReport", "H7"); err != nil || cellType != excelize.CellTypeUnset && cellType != excelize.CellTypeNumber {
		t.Fatalf("money type = %v, %v", cellType, err)
	}
	if value, _ := file.GetCellValue("ExpenseReport", "B7"); value != "2026-11-14" {
		t.Fatalf("native formatted date = %q", value)
	}
	if value, _ := file.GetCellValue("ExpenseReport", "M7"); value != "1.0000" {
		t.Fatalf("exchange rate = %q", value)
	}
	if value, _ := file.GetCellValue("ExpenseReport", "M7", excelize.Options{RawCellValue: true}); value != "1" {
		t.Fatalf("raw exchange rate = %q", value)
	}
	if value, _ := file.GetCellValue("Tax", "K2"); value != "7.00%" {
		t.Fatalf("VAT rate = %q", value)
	}
	for _, cell := range []string{"M2", "N2", "O2"} {
		if value, _ := file.GetCellValue("Tax", cell); value != "" {
			t.Fatalf("optional withholding %s = %q, want blank", cell, value)
		}
	}
	panes, err := file.GetPanes("ExpenseReport")
	if err != nil || !panes.Freeze || panes.YSplit != 6 {
		t.Fatalf("expense panes = %+v, %v", panes, err)
	}
	manifest, err := file.GetRows("Manifest")
	if err != nil || len(manifest) != 21 {
		t.Fatalf("manifest rows = %d, %v", len(manifest), err)
	}
	values := map[string]string{}
	for _, row := range manifest[1:] {
		values[row[0]] = row[1]
	}
	for key, expected := range map[string]string{"Schema version": "1.0", "Generated at": "2026-11-15T10:30:00Z", "Row count: ExpenseReport": "1", "Row count: Sales": "0", "Row count: Manifest": "20"} {
		if values[key] != expected {
			t.Errorf("manifest %s = %q, want %q", key, values[key], expected)
		}
	}
	archive, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range archive.File {
		if strings.Contains(entry.Name, "vbaProject") || strings.Contains(entry.Name, "externalLink") {
			t.Errorf("unsafe workbook part %s", entry.Name)
		}
		if !strings.HasSuffix(entry.Name, ".xml") && !strings.HasSuffix(entry.Name, ".rels") {
			continue
		}
		reader, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(body, []byte("<f>")) || bytes.Contains(body, []byte("<f ")) {
			t.Errorf("formula found in %s", entry.Name)
		}
	}
}

func TestWorkbookIncludesConfirmedNotesAndKeepsEmptySheets(t *testing.T) {
	data := workbookFixture()
	data.Filter.IncludeInternalNotes, data.Filter.ConfirmInternalNotes = true, true
	_, file := renderWorkbook(t, data)
	if value, _ := file.GetCellValue("ExpenseReport", "T7"); value != "must stay private" {
		t.Fatalf("confirmed notes = %q", value)
	}
	empty := workbookFixture()
	empty.Expenses, empty.ExpenseLines, empty.Tax = nil, nil, nil
	var err error
	empty.Summary, err = accounting.CalculateExportSummary(empty)
	if err != nil {
		t.Fatal(err)
	}
	_, emptyFile := renderWorkbook(t, empty)
	for _, sheet := range accounting.ExportSheets {
		rows, err := emptyFile.GetRows(sheet)
		if err != nil || len(rows) == 0 || len(rows[0]) == 0 {
			t.Fatalf("empty sheet %s lost headers: %v, %v", sheet, rows, err)
		}
	}
	if rows, _ := emptyFile.GetRows("ExpenseReport"); len(rows) != 6 {
		t.Fatalf("empty ExpenseReport rows = %d", len(rows))
	}
}
