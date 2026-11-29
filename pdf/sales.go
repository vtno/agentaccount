package pdf

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"agentaccount/accounting"
	"agentaccount/money"
	"agentaccount/sales"
)

var _ accounting.SalesPDFRenderer = (*Renderer)(nil)

func (r *Renderer) RenderSales(document sales.Document, copy bool) ([]byte, error) {
	title, err := salesDocumentTitle(document.Type)
	if err != nil {
		return nil, err
	}
	totals, err := document.Totals()
	if err != nil {
		return nil, fmt.Errorf("calculate sales PDF totals: %w", err)
	}
	lineTotals, err := salesPDFLineTotals(document)
	if err != nil {
		return nil, err
	}
	layout := &salesLayout{document: document, totals: totals, lineTotals: lineTotals, copy: copy, title: title}
	if document.Type == sales.TypeReceipt && document.Status != sales.StatusDraft {
		if document.ReceiptBalance == nil {
			return nil, fmt.Errorf("sales receipt %s has no invoice balance snapshot", document.ID)
		}
		layout.receiptOutstandingTotal, err = document.ReceiptBalance.OutstandingTotal()
		if err != nil {
			return nil, fmt.Errorf("calculate receipt outstanding total: %w", err)
		}
	}
	if document.IsAdjustment() {
		layout.adjustmentSign, _ = document.Type.AdjustmentSign()
		layout.original, layout.revised, layout.difference, err = document.AdjustmentTotals()
		if err != nil {
			return nil, fmt.Errorf("calculate sales adjustment PDF totals: %w", err)
		}
		layout.signed, err = document.SignedAdjustmentTotals()
		if err != nil {
			return nil, fmt.Errorf("calculate signed sales adjustment PDF totals: %w", err)
		}
	}

	created := document.CreatedAt
	if !document.IssuedAt.IsZero() {
		created = document.IssuedAt
	}
	doc, base, err := newPDFDocument(title+" "+salesDocumentNumber(document), document.Issuer.LegalName, created)
	if err != nil {
		return nil, fmt.Errorf("render sales PDF: %w", err)
	}
	layout.pageLayout = base
	doc.SetHeaderFunc(layout.header)
	doc.SetFooterFunc(layout.footer)
	layout.render()
	if err := doc.Error(); err != nil {
		return nil, fmt.Errorf("render sales PDF: %w", err)
	}
	var output bytes.Buffer
	if err := doc.Output(&output); err != nil {
		return nil, fmt.Errorf("render sales PDF: %w", err)
	}
	if err := doc.Error(); err != nil {
		return nil, fmt.Errorf("render sales PDF: %w", err)
	}
	return output.Bytes(), nil
}

func salesPDFLineTotals(document sales.Document) ([]sales.LineTotals, error) {
	lineTotals, err := document.LineTotals()
	if err != nil {
		return nil, fmt.Errorf("calculate sales PDF line totals: %w", err)
	}
	if len(lineTotals) == len(document.Lines) {
		return lineTotals, nil
	}
	if document.Status != sales.StatusDraft || document.IsAdjustment() {
		return nil, fmt.Errorf("sales PDF has %d lines but %d line totals", len(document.Lines), len(lineTotals))
	}
	aligned := make([]sales.LineTotals, len(document.Lines))
	complete := 0
	for i, line := range document.Lines {
		if !line.Complete() {
			continue
		}
		if complete >= len(lineTotals) {
			return nil, fmt.Errorf("sales PDF line totals do not match complete draft lines")
		}
		aligned[i] = lineTotals[complete]
		complete++
	}
	if complete != len(lineTotals) {
		return nil, fmt.Errorf("sales PDF line totals do not match complete draft lines")
	}
	return aligned, nil
}

func salesDocumentTitle(documentType sales.Type) (string, error) {
	switch documentType {
	case sales.TypeQuotation:
		return "ใบเสนอราคา / QUOTATION", nil
	case sales.TypeInvoice:
		return "ใบแจ้งหนี้ / INVOICE", nil
	case sales.TypeReceipt:
		return "ใบเสร็จรับเงิน / RECEIPT", nil
	case sales.TypeTaxInvoice:
		return "ใบกำกับภาษี / TAX INVOICE", nil
	case sales.TypeCreditNote:
		return "ใบลดหนี้ / CREDIT NOTE", nil
	case sales.TypeDebitNote:
		return "ใบเพิ่มหนี้ / DEBIT NOTE", nil
	default:
		return "", sales.NewValidationError(-1, "type", fmt.Errorf("%w: unsupported PDF document type", sales.ErrInvalid))
	}
}

func salesDocumentNumber(document sales.Document) string {
	if strings.TrimSpace(document.Number) != "" {
		return strings.TrimSpace(document.Number)
	}
	return "DRAFT-" + document.ID
}

type salesLayout struct {
	*pageLayout
	document                sales.Document
	totals                  sales.Totals
	lineTotals              []sales.LineTotals
	original                sales.Totals
	revised                 sales.Totals
	difference              sales.Totals
	signed                  sales.Totals
	adjustmentSign          int
	receiptOutstandingTotal money.Money
	copy                    bool
	title                   string
}

func (l *salesLayout) header() {
	label := salesStatusLabel(l.document.Status)
	if label == "" {
		return
	}
	d := l.doc
	d.SetTextColor(215, 70, 70)
	d.TransformBegin()
	d.TransformRotate(35, pageWidth/2, pageHeight/2)
	l.drawCell(25, 140, 160, 20, label, "B", 48, "", 0, "C", false)
	d.TransformEnd()
	d.SetTextColor(35, 42, 52)
}

func (l *salesLayout) footer() {
	d := l.doc
	d.SetY(-15)
	d.SetDrawColor(100, 110, 120)
	d.Line(margin, d.GetY(), pageWidth-margin, d.GetY())
	d.SetTextColor(75, 82, 90)
	left := "Sales document • THB • Expected net is not actual cash received"
	if l.document.Type == sales.TypeReceipt {
		left = "Receipt • THB • Actual payment allocations only"
	}
	d.SetXY(margin, -13)
	l.cell(145, 5, left, "", 7.5, "", 0, "L", false)
	l.cell(37, 5, fmt.Sprintf("Page %d of {nb}", d.PageNo()), "", 7.5, "", 0, "R", false)
	d.SetTextColor(35, 42, 52)
}

func (l *salesLayout) render() {
	l.doc.AddPage()
	l.heading()
	l.metadata()
	l.parties()
	l.tableHeader()
	for i, line := range l.document.Lines {
		l.tableLine(line, l.lineTotals[i])
	}
	if l.document.Type == sales.TypeReceipt {
		l.paymentAllocations()
	}
	l.summary()
	if l.document.Remarks != "" {
		l.labeledBlock("Remarks / หมายเหตุ", l.document.Remarks)
	}
	if l.document.AdjustmentReason != "" {
		l.labeledBlock("Adjustment reason / เหตุผลการปรับปรุง", l.document.AdjustmentReason)
	}
	if l.document.RejectionReason != "" {
		l.labeledBlock("Rejection reason", l.document.RejectionReason)
	}
	if l.document.VoidReason != "" {
		l.labeledBlock("Void reason", l.document.VoidReason)
	}
	if l.document.Issuer.IncludeSignature || l.document.Issuer.IncludeStamp {
		l.signatures()
	}
}

func (l *salesLayout) heading() {
	d := l.doc
	hasLogo := l.image(l.document.Assets.Logo, margin, 10, 24, 16)
	if label := salesStatusLabel(l.document.Status); label != "" {
		x, width := margin, 75.0
		if hasLogo {
			x, width = margin+27, 50.0
		}
		d.SetTextColor(190, 35, 35)
		l.drawCell(x, 12, width, 7, label, "B", 12, "", 0, "L", false)
		d.SetTextColor(35, 42, 52)
	}
	l.drawCell(margin, 11, contentWide, 9, l.title, "B", 16, "", 0, "R", false)
	copyLabel := "ต้นฉบับ / ORIGINAL"
	if l.copy {
		copyLabel = "สำเนา / COPY"
	}
	l.drawCell(margin, 22, contentWide, 5, copyLabel, "B", 9, "", 0, "R", false)
	d.SetY(31)
}

func (l *salesLayout) metadata() {
	values := [][2]string{{"Document number / เลขที่เอกสาร", salesDocumentNumber(l.document)}, {"Document date / วันที่", formatDate(l.document.DocumentDate)}}
	if !l.document.DueDate.IsZero() {
		values = append(values, [2]string{"Due date / วันครบกำหนด", formatDate(l.document.DueDate)})
	}
	if l.document.SourceQuotationID != "" {
		values = append(values, [2]string{"Source quotation", l.document.SourceQuotationID})
	}
	if l.document.SourceInvoiceID != "" {
		source := joinNonEmpty(" / ", l.document.SourceInvoiceNumber, l.document.SourceInvoiceID)
		values = append(values, [2]string{"Source invoice / ใบแจ้งหนี้อ้างอิง", source})
		if !l.document.SourceInvoiceIssuedAt.IsZero() {
			values = append(values, [2]string{"Source issue date", formatDate(l.document.SourceInvoiceIssuedAt)})
		}
	}
	if l.document.SourceDocumentID != "" {
		source := joinNonEmpty(" / ", string(l.document.SourceDocumentType), l.document.SourceDocumentNumber, l.document.SourceDocumentID)
		values = append(values, [2]string{"Adjusted source / เอกสารต้นทาง", source})
		if !l.document.SourceDocumentIssuedAt.IsZero() {
			values = append(values, [2]string{"Source issue date", formatDate(l.document.SourceDocumentIssuedAt)})
		}
	}
	if !l.document.TaxDate.IsZero() {
		values = append(values, [2]string{"Tax date / วันที่ภาษี", formatDate(l.document.TaxDate)})
	}
	if l.document.ProjectID != "" || l.document.Reference != "" {
		values = append(values, [2]string{"Project / reference", joinNonEmpty(" / ", l.document.ProjectID, l.document.Reference)})
	}
	for _, value := range values {
		lines := l.wrap(value[1], 124, "", 8)
		height := float64(len(lines)) * 4.7
		l.ensureSpace(height)
		y := l.doc.GetY()
		l.drawCell(margin, y, 58, 4.7, value[0], "B", 7.5, "", 0, "L", false)
		l.textAt(margin+58, y, lines, 124, 4.7, "", 8)
		l.doc.SetY(y + height)
	}
	l.doc.Ln(4)
}

func (l *salesLayout) parties() {
	issuer := joinNonEmpty("\n", l.document.Issuer.LegalName, l.document.Issuer.Address,
		joinNonEmpty(" / ", "Tax ID "+l.document.Issuer.TaxID, "Branch "+l.document.Issuer.Branch),
		joinNonEmpty(" / ", l.document.Issuer.ContactEmail, l.document.Issuer.Website))
	customer := joinNonEmpty("\n", l.document.Customer.LegalName, "Customer ID "+l.document.Customer.CustomerID, l.document.Customer.Address,
		joinNonEmpty(" / ", "Tax ID "+l.document.Customer.TaxID, "Branch "+l.document.Customer.Branch),
		joinNonEmpty(" / ", l.document.Customer.Email, l.document.Customer.Phone))
	left := l.wrap(issuer, 84, "", 7.7)
	right := l.wrap(customer, 84, "", 7.7)
	height := float64(max(len(left), len(right)))*4.2 + 8
	l.ensureSpace(height)
	y := l.doc.GetY()
	d := l.doc
	d.SetFillColor(241, 245, 248)
	d.Rect(margin, y, 89, height, "F")
	d.Rect(margin+93, y, 89, height, "F")
	l.drawCell(margin+2, y+1.5, 84, 4.5, "ISSUER / ผู้ออกเอกสาร", "B", 8, "", 0, "L", false)
	l.drawCell(margin+95, y+1.5, 84, 4.5, "CUSTOMER / ลูกค้า", "B", 8, "", 0, "L", false)
	l.textAt(margin+2, y+7, left, 84, 4.2, "", 7.7)
	l.textAt(margin+95, y+7, right, 84, 4.2, "", 7.7)
	d.SetY(y + height + 4)
}

var salesTableColumns = []struct {
	title string
	width float64
	align string
}{
	{"#", 8, "C"},
	{"Description", 61, "L"},
	{"Quantity / unit", 20, "R"},
	{"Unit price", 26, "R"},
	{"Discount", 20, "R"},
	{"VAT", 15, "R"},
	{"Base (THB)", 32, "R"},
}

func (l *salesLayout) tableHeader() {
	d := l.doc
	l.ensureSpace(8)
	d.SetFillColor(225, 234, 240)
	d.SetX(margin)
	for i, column := range salesTableColumns {
		title := column.title
		if i == len(salesTableColumns)-1 && l.document.IsAdjustment() {
			title = "Difference (THB)"
		}
		l.cell(column.width, 7, title, "B", 6.8, "1", 0, column.align, true)
	}
	d.Ln(-1)
}

func (l *salesLayout) tableLine(line sales.Line, totals sales.LineTotals) {
	d := l.doc
	quantity := line.Quantity.String()
	if line.Unit != "" {
		quantity += " " + line.Unit
	}
	description := line.Description
	if l.document.IsAdjustment() && line.Number <= len(l.document.AdjustmentLines) {
		adjustment := l.document.AdjustmentLines[line.Number-1]
		if adjustment.SourceLineNumber > 0 {
			description += "\nSource line " + strconv.Itoa(adjustment.SourceLineNumber) + "; revised base " + formatMoney(adjustment.RevisedTotals.Base)
		} else {
			description += "\nNew line; revised base " + formatMoney(adjustment.RevisedTotals.Base)
		}
	}
	vat := line.VATRate.String() + "%"
	if line.VATTreatment == "none" {
		vat = "none"
	}
	sign := money.Money(l.adjustmentSignOrOne())
	values := []string{strconv.Itoa(line.Number), description, quantity, formatMoney(sign * line.UnitPrice), formatMoney(sign * line.Discount), vat, formatMoney(sign * totals.Base)}
	cells := make([][]string, len(values))
	sizes := make([]float64, len(values))
	rows := 0
	for i, value := range values {
		sizes[i] = 6.6
		if i == 1 {
			sizes[i] = 7.4
		}
		cells[i] = l.wrap(value, salesTableColumns[i].width-3, "", sizes[i])
		rows = max(rows, len(cells[i]))
	}
	for start := 0; start < rows; {
		availableRows := int((bodyBottom - d.GetY() - 1) / 4.7)
		if availableRows < 1 {
			l.newTablePage()
			availableRows = int((bodyBottom - d.GetY() - 1) / 4.7)
		}
		count := min(rows-start, availableRows)
		y := d.GetY()
		height := float64(count) * 4.7
		x := margin
		for i, column := range salesTableColumns {
			d.Rect(x, y, column.width, height, "D")
			end := min(start+count, len(cells[i]))
			var lines []string
			if start < end {
				lines = cells[i][start:end]
			}
			l.alignedTextAt(x+1.5, y+0.5, lines, column.width-3, 4.7, "", sizes[i], column.align)
			x += column.width
		}
		d.SetY(y + height)
		start += count
	}
}

func (l *salesLayout) adjustmentSignOrOne() int {
	if l.document.IsAdjustment() {
		return l.adjustmentSign
	}
	return 1
}

func (l *salesLayout) paymentAllocations() {
	if len(l.document.PaymentSnapshots) == 0 {
		return
	}
	l.ensureSpace(17)
	d := l.doc
	d.Ln(4)
	d.SetX(margin)
	l.cell(contentWide, 6, "ACTUAL PAYMENT ALLOCATIONS / การรับเงินจริง", "B", 9, "", 1, "L", false)
	columns := []struct {
		title string
		width float64
		align string
	}{{"Payment date", 25, "L"}, {"Method / account", 34, "L"}, {"Payment / references", 59, "L"}, {"Cash (THB)", 31, "R"}, {"Confirmed WHT", 33, "R"}}
	l.paymentHeader(columns)
	for _, payment := range l.document.PaymentSnapshots {
		reference := "Payment " + payment.PaymentID + "\nAllocation " + payment.AllocationID + "\nReference " + payment.PaymentReference
		if payment.WithholdingReference != "" {
			reference += "\nWHT " + payment.WithholdingReference
		}
		method := payment.Method
		if payment.PaymentAccountID != "" {
			method += "\n" + payment.PaymentAccountID
		}
		values := []string{formatDate(payment.PaymentDate), method, reference, formatMoney(payment.Cash), formatMoney(payment.ConfirmedWithholding)}
		l.paymentRow(columns, values)
	}
	l.paymentRow(columns, []string{"TOTAL", "", "Actual selected allocations", formatMoney(l.document.ReceivedCash()), formatMoney(l.document.ReceivedWithholding())})
}

func (l *salesLayout) paymentHeader(columns []struct {
	title string
	width float64
	align string
}) {
	d := l.doc
	l.ensureSpace(8)
	d.SetFillColor(225, 234, 240)
	d.SetX(margin)
	for _, column := range columns {
		l.cell(column.width, 7, column.title, "B", 6.8, "1", 0, column.align, true)
	}
	d.Ln(-1)
}

func (l *salesLayout) paymentRow(columns []struct {
	title string
	width float64
	align string
}, values []string) {
	d := l.doc
	cells := make([][]string, len(values))
	rows := 0
	for i, value := range values {
		cells[i] = l.wrap(value, columns[i].width-3, "", 6.8)
		rows = max(rows, len(cells[i]))
	}
	for start := 0; start < rows; {
		available := int((bodyBottom - d.GetY() - 1) / 4.5)
		if available < 1 {
			l.continuationPage()
			l.paymentHeader(columns)
			available = int((bodyBottom - d.GetY() - 1) / 4.5)
		}
		count := min(available, rows-start)
		y := d.GetY()
		x := margin
		for i, column := range columns {
			d.Rect(x, y, column.width, float64(count)*4.5, "D")
			end := min(start+count, len(cells[i]))
			var lines []string
			if start < end {
				lines = cells[i][start:end]
			}
			l.alignedTextAt(x+1.5, y+0.5, lines, column.width-3, 4.5, "", 6.8, column.align)
			x += column.width
		}
		d.SetY(y + float64(count)*4.5)
		start += count
	}
}

func (l *salesLayout) summary() {
	l.doc.Ln(4)
	if l.document.IsAdjustment() {
		l.adjustmentSummary()
	} else {
		rows := []summaryRow{{"Subtotal", l.totals.Subtotal, false}, {"Discount", l.totals.Discount, false}, {"Taxable base", l.totals.TaxableBase, false}, {"VAT", l.totals.VAT, false}, {"Gross total", l.totals.Gross, true}, {"Expected withholding (" + l.document.WithholdingRate.String() + "%)", l.totals.Withholding, false}, {"EXPECTED NET (not cash received)", l.totals.Net, true}}
		if l.document.Type == sales.TypeReceipt {
			rows = append(rows, summaryRow{"ACTUAL CASH RECEIVED", l.document.ReceivedCash(), true}, summaryRow{"CONFIRMED WITHHOLDING", l.document.ReceivedWithholding(), false})
			if l.document.ReceiptBalance != nil {
				rows = append(rows,
					summaryRow{"OUTSTANDING CASH AT ISSUE", l.document.ReceiptBalance.OutstandingCash, false},
					summaryRow{"OUTSTANDING WITHHOLDING AT ISSUE", l.document.ReceiptBalance.OutstandingWithholding, false},
					summaryRow{"OUTSTANDING TOTAL AT ISSUE", l.receiptOutstandingTotal, true},
				)
			}
		}
		l.totalRows(rows)
		if l.document.Type == sales.TypeReceipt && l.document.ReceiptBalance == nil {
			l.labeledBlock("Outstanding balance / ยอดคงเหลือ", "Snapshotted from the authoritative invoice balance when the receipt is issued")
		}
	}
	wordsValue := l.totals.Gross
	if l.document.IsAdjustment() {
		wordsValue = l.signed.Gross
	}
	l.labeledBlock("Amount in words / จำนวนเงินเป็นตัวอักษร", amountInWords(wordsValue, l.document.Issuer.Language))
}

func (l *salesLayout) totalRows(rows []summaryRow) {
	for _, row := range rows {
		style := ""
		if row.bold {
			style = "B"
		}
		labelLines := l.wrap(row.label, 61, style, 8)
		valueLines := l.wrap(formatMoney(row.value), 31, style, 8)
		height := float64(max(len(labelLines), len(valueLines))) * 5
		l.ensureSpace(height)
		y := l.doc.GetY()
		l.textAt(92, y, labelLines, 61, 5, style, 8)
		l.alignedTextAt(155, y, valueLines, 41, 5, style, 8, "R")
		l.doc.SetY(y + height)
	}
}

func (l *salesLayout) adjustmentSummary() {
	l.ensureSpace(13)
	d := l.doc
	d.SetXY(72, d.GetY())
	l.cell(41, 6, "Original", "B", 7.5, "1", 0, "R", false)
	l.cell(41, 6, "Revised", "B", 7.5, "1", 0, "R", false)
	l.cell(42, 6, "Signed impact", "B", 7.5, "1", 0, "R", false)
	d.Ln(-1)
	rows := []struct {
		label    string
		original money.Money
		revised  money.Money
		signed   money.Money
	}{
		{"Subtotal", l.original.Subtotal, l.revised.Subtotal, l.signed.Subtotal},
		{"Discount", l.original.Discount, l.revised.Discount, l.signed.Discount},
		{"Taxable base", l.original.TaxableBase, l.revised.TaxableBase, l.signed.TaxableBase},
		{"VAT", l.original.VAT, l.revised.VAT, l.signed.VAT},
		{"Gross total", l.original.Gross, l.revised.Gross, l.signed.Gross},
		{"Withholding", l.original.Withholding, l.revised.Withholding, l.signed.Withholding},
		{"Net", l.original.Net, l.revised.Net, l.signed.Net},
	}
	for _, row := range rows {
		values := []string{formatMoney(row.original), formatMoney(row.revised), formatMoney(row.signed)}
		label := l.wrap(row.label, 54, "", 7.5)
		cells := [][]string{label}
		for _, value := range values {
			cells = append(cells, l.wrap(value, 38, "", 7.5))
		}
		height := float64(max(max(len(cells[0]), len(cells[1])), max(len(cells[2]), len(cells[3])))) * 4.8
		l.ensureSpace(height)
		y := d.GetY()
		l.textAt(margin, y, cells[0], 54, 4.8, "", 7.5)
		l.alignedTextAt(72, y, cells[1], 41, 4.8, "", 7.5, "R")
		l.alignedTextAt(113, y, cells[2], 41, 4.8, "", 7.5, "R")
		l.alignedTextAt(154, y, cells[3], 42, 4.8, "", 7.5, "R")
		d.SetY(y + height)
	}
}

func (l *salesLayout) labeledBlock(label, value string) {
	d := l.doc
	lines := l.wrap(value, contentWide-4, "", 8)
	if len(lines) == 0 {
		lines = []string{""}
	}
	for start := 0; start < len(lines); {
		l.ensureSpace(9)
		d.SetX(margin)
		l.cell(contentWide, 5, label, "B", 8, "", 1, "L", false)
		available := int((bodyBottom - d.GetY()) / 4.5)
		if available < 1 {
			l.continuationPage()
			available = int((bodyBottom - d.GetY()) / 4.5)
		}
		count := min(available, len(lines)-start)
		l.textAt(margin+2, d.GetY(), lines[start:start+count], contentWide-4, 4.5, "", 8)
		d.SetY(d.GetY() + float64(count)*4.5 + 3)
		start += count
	}
}

func (l *salesLayout) signatures() {
	d := l.doc
	l.ensureSpace(28)
	y := d.GetY() + 5
	if l.document.Issuer.IncludeSignature {
		l.image(l.document.Assets.Signature, margin+17, y-4, 50, 14)
		d.Line(margin+10, y+10, margin+75, y+10)
		l.drawCell(margin+10, y+11, 65, 5, "Authorized signature / date", "", 8, "", 0, "C", false)
	}
	if l.document.Issuer.IncludeStamp {
		l.image(l.document.Assets.Stamp, 130, y-4, 50, 14)
		d.Line(122, y+10, 187, y+10)
		l.drawCell(122, y+11, 65, 5, "Company stamp / date", "", 8, "", 0, "C", false)
	}
	d.SetY(y + 18)
}

func (l *salesLayout) newTablePage() {
	l.continuationPage()
	l.tableHeader()
}

func (l *salesLayout) continuationPage() {
	l.doc.AddPage()
	l.doc.SetY(18)
	l.cell(contentWide, 6, l.title+" (continued)", "B", 10, "", 1, "L", false)
	l.doc.Ln(2)
}

func (l *salesLayout) ensureSpace(height float64) {
	if l.doc.GetY()+height > bodyBottom {
		l.continuationPage()
	}
}

func salesStatusLabel(status sales.Status) string {
	switch status {
	case sales.StatusDraft:
		return "DRAFT"
	case sales.StatusVoid:
		return "VOID"
	case sales.StatusRejected:
		return "REJECTED"
	default:
		return ""
	}
}
