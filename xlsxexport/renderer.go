package xlsxexport

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"time"

	"agentaccount/accounting"
	"agentaccount/money"

	"github.com/xuri/excelize/v2"
)

type Renderer struct{}

func NewRenderer() *Renderer { return &Renderer{} }

type workbookStyles struct {
	title   int
	company int
	header  int
	group   int
	date    int
	money   int
	rate    int
	decimal int
	integer int
}

type sheetWriter struct {
	file   *excelize.File
	sheet  string
	styles workbookStyles
	err    error
}

func (r *Renderer) Render(ctx context.Context, data accounting.ExportData) ([]byte, error) {
	if err := data.Validate(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file := excelize.NewFile()
	defer file.Close()
	styles, err := makeWorkbookStyles(file)
	if err != nil {
		return nil, err
	}
	writer := sheetWriter{file: file, styles: styles}
	if err := file.SetSheetName("Sheet1", "ExpenseReport"); err != nil {
		return nil, err
	}
	writer.sheet = "ExpenseReport"
	writer.expenseReport(data)
	for _, sheet := range accounting.ExportSheets[1:] {
		if _, err := file.NewSheet(sheet); err != nil {
			return nil, err
		}
	}
	writer.sheet = "Sales"
	writer.sales(data.Sales)
	writer.sheet = "ExpenseLines"
	writer.expenseLines(data.ExpenseLines)
	writer.sheet = "Payments"
	writer.payments(data.Payments)
	writer.sheet = "Tax"
	writer.tax(data.Tax)
	writer.sheet = "Summary"
	writer.summary(data.Summary)
	writer.sheet = "Manifest"
	writer.manifest(data)
	if writer.err != nil {
		return nil, writer.err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var output bytes.Buffer
	if err := file.Write(&output); err != nil {
		return nil, fmt.Errorf("write XLSX workbook: %w", err)
	}
	return output.Bytes(), nil
}

func makeWorkbookStyles(file *excelize.File) (workbookStyles, error) {
	var styles workbookStyles
	var err error
	add := func(style *excelize.Style, destination *int) bool {
		if err != nil {
			return false
		}
		*destination, err = file.NewStyle(style)
		return err == nil
	}
	add(&excelize.Style{Font: &excelize.Font{Bold: true, Size: 16, Color: "17365D"}}, &styles.title)
	add(&excelize.Style{Font: &excelize.Font{Bold: true, Size: 12, Color: "17365D"}}, &styles.company)
	add(&excelize.Style{Font: &excelize.Font{Bold: true, Color: "FFFFFF"}, Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"1F4E78"}}, Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true}}, &styles.header)
	add(&excelize.Style{Font: &excelize.Font{Bold: true, Color: "17365D"}, Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"D9EAF7"}}, Alignment: &excelize.Alignment{Horizontal: "center"}}, &styles.group)
	add(&excelize.Style{CustomNumFmt: stringPointer("yyyy-mm-dd")}, &styles.date)
	add(&excelize.Style{CustomNumFmt: stringPointer("#,##0.00;[Red]-#,##0.00")}, &styles.money)
	add(&excelize.Style{CustomNumFmt: stringPointer("0.00%")}, &styles.rate)
	add(&excelize.Style{CustomNumFmt: stringPointer("0.0000")}, &styles.decimal)
	add(&excelize.Style{CustomNumFmt: stringPointer("0")}, &styles.integer)
	return styles, err
}

func stringPointer(value string) *string { return &value }

func (w *sheetWriter) cell(column, row int) string {
	name, err := excelize.CoordinatesToCellName(column, row)
	if err != nil && w.err == nil {
		w.err = err
	}
	return name
}

func (w *sheetWriter) text(column, row int, value string) {
	if w.err != nil || value == "" {
		return
	}
	w.err = w.file.SetCellStr(w.sheet, w.cell(column, row), value)
}

func (w *sheetWriter) number(column, row int, value string, style int) {
	if w.err != nil {
		return
	}
	cell := w.cell(column, row)
	if err := w.file.SetCellDefault(w.sheet, cell, value); err != nil {
		w.err = err
		return
	}
	if style != 0 {
		w.err = w.file.SetCellStyle(w.sheet, cell, cell, style)
	}
}

func (w *sheetWriter) money(column, row int, satang int64) {
	w.number(column, row, money.THB(satang).String(), w.styles.money)
}

func (w *sheetWriter) integer(column, row int, value int) {
	w.number(column, row, strconv.Itoa(value), w.styles.integer)
}

func (w *sheetWriter) rate(column, row int, basisPoints int64) {
	value := strconv.FormatInt(basisPoints, 10)
	for len(value) < 5 {
		value = "0" + value
	}
	value = value[:len(value)-4] + "." + value[len(value)-4:]
	w.number(column, row, value, w.styles.rate)
}

func (w *sheetWriter) date(column, row int, value string) {
	if w.err != nil || value == "" {
		return
	}
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		w.err = fmt.Errorf("%s row %d: invalid date: %w", w.sheet, row, err)
		return
	}
	cell := w.cell(column, row)
	if err := w.file.SetCellValue(w.sheet, cell, parsed); err != nil {
		w.err = err
		return
	}
	w.err = w.file.SetCellStyle(w.sheet, cell, cell, w.styles.date)
}

func (w *sheetWriter) headers(row int, headers []string) {
	for index, header := range headers {
		w.text(index+1, row, header)
		cell := w.cell(index+1, row)
		if w.err == nil {
			w.err = w.file.SetCellStyle(w.sheet, cell, cell, w.styles.header)
		}
	}
}

func (w *sheetWriter) supportingSheet(headers []string, widths map[string]float64) {
	w.headers(1, headers)
	if w.err != nil {
		return
	}
	last := w.cell(len(headers), 1)
	w.err = w.file.AutoFilter(w.sheet, "A1:"+last, nil)
	if w.err == nil {
		w.err = w.file.SetPanes(w.sheet, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})
	}
	for column, width := range widths {
		if w.err == nil {
			w.err = w.file.SetColWidth(w.sheet, column, column, width)
		}
	}
}

func (w *sheetWriter) expenseReport(data accounting.ExportData) {
	w.text(1, 1, "Expense Summary")
	w.text(1, 2, data.Metadata.CompanyLegalName)
	w.text(1, 3, "Tax ID: "+data.Metadata.CompanyTaxID)
	w.text(1, 4, "Period: "+data.Filter.PeriodStart+" to "+data.Filter.PeriodEnd)
	w.text(8, 5, "Home Currency")
	w.text(11, 5, "Source Currency")
	for _, cell := range []string{"A1", "A2"} {
		style := w.styles.company
		if cell == "A1" {
			style = w.styles.title
		}
		if w.err == nil {
			w.err = w.file.SetCellStyle(w.sheet, cell, cell, style)
		}
	}
	for _, merge := range [][2]string{{"H5", "J5"}, {"K5", "N5"}} {
		if w.err == nil {
			w.err = w.file.MergeCell(w.sheet, merge[0], merge[1])
		}
		if w.err == nil {
			w.err = w.file.SetCellStyle(w.sheet, merge[0], merge[1], w.styles.group)
		}
	}
	w.headers(6, []string{"No.", "Document Date", "Document No.", "Tax ID", "Supplier", "Project", "Head Office/Branch", "Amount", "VAT", "Grand Total", "Currency", "Exchange rate as of", "Exchange rate", "Grand Total", "Expense Category", "Reference Document", "Internal Reference", "Status", "Remarks", "Notes (for internal use)"})
	for index, row := range data.Expenses {
		if w.err != nil {
			return
		}
		line := index + 7
		w.integer(1, line, index+1)
		w.date(2, line, row.DocumentDate)
		w.text(3, line, row.DocumentNumber)
		w.text(4, line, row.SupplierTaxID)
		w.text(5, line, row.SupplierName)
		w.text(6, line, row.Project)
		w.text(7, line, row.SupplierBranch)
		w.money(8, line, row.TaxableBaseSatang)
		w.money(9, line, row.VATSatang)
		w.money(10, line, row.GrossSatang)
		w.text(11, line, "THB")
		w.date(12, line, row.DocumentDate)
		w.number(13, line, "1", w.styles.decimal)
		w.money(14, line, row.GrossSatang)
		w.text(15, line, row.Category)
		w.text(16, line, row.SupplierDocumentNumber)
		w.text(17, line, row.InternalReference)
		w.text(18, line, row.Status)
		w.text(19, line, row.Remarks)
		if data.Filter.IncludeInternalNotes {
			w.text(20, line, row.InternalNotes)
		}
	}
	if w.err == nil {
		w.err = w.file.SetPanes(w.sheet, &excelize.Panes{Freeze: true, YSplit: 6, TopLeftCell: "A7", ActivePane: "bottomLeft"})
	}
	if w.err == nil {
		w.err = w.file.AutoFilter(w.sheet, "A6:T6", nil)
	}
	for column, width := range map[string]float64{"A": 8, "B": 15, "C": 22, "D": 18, "E": 32, "F": 18, "G": 20, "H": 16, "I": 14, "J": 16, "K": 12, "L": 20, "M": 16, "N": 16, "O": 22, "P": 24, "Q": 24, "R": 14, "S": 36, "T": 36} {
		if w.err == nil {
			w.err = w.file.SetColWidth(w.sheet, column, column, width)
		}
	}
}

func (w *sheetWriter) sales(rows []accounting.ExportSale) {
	w.supportingSheet([]string{"Document ID", "Document No.", "Document Type", "Issue Date", "Tax Date", "Customer", "Tax ID", "Head Office/Branch", "Project", "Source Document No.", "Status", "Currency", "Subtotal", "Discount", "Taxable Base", "VAT", "Grand Total", "Expected Withholding", "Net Due", "Amount Received", "Outstanding", "Adjustment Sign", "Adjustment Reason"}, map[string]float64{"A": 24, "B": 20, "F": 32, "J": 22, "W": 40})
	for index, row := range rows {
		line := index + 2
		w.text(1, line, row.DocumentID)
		w.text(2, line, row.DocumentNumber)
		w.text(3, line, row.DocumentType)
		w.date(4, line, row.IssueDate)
		w.date(5, line, row.TaxDate)
		w.text(6, line, row.Customer)
		w.text(7, line, row.CustomerTaxID)
		w.text(8, line, row.CustomerBranch)
		w.text(9, line, row.Project)
		w.text(10, line, row.SourceDocumentNumber)
		w.text(11, line, row.Status)
		w.text(12, line, "THB")
		for column, value := range map[int]int64{13: row.SubtotalSatang, 14: row.DiscountSatang, 15: row.TaxableBaseSatang, 16: row.VATSatang, 17: row.GrossSatang, 18: row.WithholdingSatang, 19: row.NetDueSatang, 20: row.ReceivedSatang, 21: row.OutstandingSatang} {
			w.money(column, line, value)
		}
		if row.DocumentType != "invoice" {
			w.integer(22, line, row.AdjustmentSign)
		}
		w.text(23, line, row.AdjustmentReason)
	}
}

func (w *sheetWriter) expenseLines(rows []accounting.ExportExpenseLine) {
	w.supportingSheet([]string{"Document ID", "Document No.", "Line No.", "Description", "Linked PO No.", "Category", "Account Mapping", "Taxable Base", "VAT", "Grand Total"}, map[string]float64{"A": 24, "B": 20, "D": 40, "E": 20, "F": 22, "G": 24})
	for index, row := range rows {
		line := index + 2
		w.text(1, line, row.DocumentID)
		w.text(2, line, row.DocumentNumber)
		w.integer(3, line, row.LineNumber)
		w.text(4, line, row.Description)
		w.text(5, line, row.LinkedPONumber)
		w.text(6, line, row.Category)
		w.text(7, line, row.AccountMapping)
		w.money(8, line, row.TaxableBaseSatang)
		w.money(9, line, row.VATSatang)
		w.money(10, line, row.GrossSatang)
	}
}

func (w *sheetWriter) payments(rows []accounting.ExportPayment) {
	w.supportingSheet([]string{"Payment ID", "Payment Date", "Direction", "Method", "Document ID", "Document No.", "Cash Amount", "Withholding Amount", "Payment Reference", "Reversed Payment ID"}, map[string]float64{"A": 24, "B": 16, "E": 24, "F": 20, "I": 28, "J": 24})
	for index, row := range rows {
		line := index + 2
		w.text(1, line, row.PaymentID)
		w.date(2, line, row.PaymentDate)
		w.text(3, line, row.Direction)
		w.text(4, line, row.Method)
		w.text(5, line, row.DocumentID)
		w.text(6, line, row.DocumentNumber)
		w.money(7, line, row.CashSatang)
		w.money(8, line, row.WithholdingSatang)
		w.text(9, line, row.PaymentReference)
		w.text(10, line, row.ReversedPaymentID)
	}
}

func (w *sheetWriter) tax(rows []accounting.ExportTax) {
	w.supportingSheet([]string{"Document ID", "Document No.", "Document Type", "Tax Component No.", "Tax Invoice No.", "Tax Invoice Date", "Counterparty Tax ID", "Head Office/Branch", "Tax Treatment", "Taxable Base", "VAT Rate", "VAT Amount", "Withholding Base", "Withholding Rate", "Withholding Amount"}, map[string]float64{"A": 24, "B": 20, "E": 22, "G": 20, "H": 20})
	for index, row := range rows {
		line := index + 2
		w.text(1, line, row.DocumentID)
		w.text(2, line, row.DocumentNumber)
		w.text(3, line, row.DocumentType)
		w.integer(4, line, row.ComponentNumber)
		w.text(5, line, row.TaxInvoiceNumber)
		w.date(6, line, row.TaxInvoiceDate)
		w.text(7, line, row.CounterpartyTaxID)
		w.text(8, line, row.CounterpartyBranch)
		w.text(9, line, row.TaxTreatment)
		w.money(10, line, row.TaxableBaseSatang)
		w.rate(11, line, row.VATRateBasisPoints)
		w.money(12, line, row.VATSatang)
		if row.WithholdingRateBasisPoints != 0 || row.WithholdingBaseSatang != 0 || row.WithholdingSatang != 0 {
			w.money(13, line, row.WithholdingBaseSatang)
			w.rate(14, line, row.WithholdingRateBasisPoints)
			w.money(15, line, row.WithholdingSatang)
		}
	}
}

func (w *sheetWriter) summary(rows []accounting.ExportSummary) {
	w.supportingSheet([]string{"Measure", "Date Basis", "Count", "Amount", "Currency"}, map[string]float64{"A": 32, "B": 20, "C": 12, "D": 20, "E": 12})
	for index, row := range rows {
		line := index + 2
		w.text(1, line, row.Measure)
		w.text(2, line, row.DateBasis)
		w.integer(3, line, row.Count)
		w.money(4, line, row.AmountSatang)
		w.text(5, line, row.Currency)
	}
}

func (w *sheetWriter) manifest(data accounting.ExportData) {
	w.supportingSheet([]string{"Key", "Value"}, map[string]float64{"A": 32, "B": 100})
	for index, entry := range data.ManifestEntries() {
		w.text(1, index+2, entry.Key)
		w.text(2, index+2, entry.Value)
	}
}
