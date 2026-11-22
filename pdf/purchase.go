package pdf

import (
	"bytes"
	_ "embed"
	"fmt"
	"strconv"
	"strings"
	"time"

	"agentaccount/accounting"
	"agentaccount/money"
	"agentaccount/purchase"
	"agentaccount/tax"
	"github.com/go-pdf/fpdf"
)

//go:embed assets/NotoSansThai-Regular.ttf
var regularFont []byte

//go:embed assets/NotoSansThai-Bold.ttf
var boldFont []byte

const (
	pageWidth   = 210.0
	pageHeight  = 297.0
	margin      = 14.0
	contentWide = pageWidth - 2*margin
	bodyBottom  = pageHeight - 18
)

type Renderer struct{}

var _ accounting.PurchasePDFRenderer = (*Renderer)(nil)

func NewRenderer() *Renderer { return &Renderer{} }

func (r *Renderer) Render(order purchase.Order) ([]byte, error) {
	totals, err := order.Totals()
	if err != nil {
		return nil, fmt.Errorf("calculate purchase PDF totals: %w", err)
	}
	lineTotals, err := order.LineTotals()
	if err != nil {
		return nil, fmt.Errorf("calculate purchase PDF line totals: %w", err)
	}
	if len(lineTotals) != len(order.Lines) {
		return nil, fmt.Errorf("purchase PDF has %d lines but %d line totals", len(order.Lines), len(lineTotals))
	}

	doc := fpdf.NewCustom(&fpdf.InitType{OrientationStr: "P", UnitStr: "mm", SizeStr: "A4", FontDirStr: ""})
	doc.SetMargins(margin, margin, margin)
	doc.SetAutoPageBreak(false, 0)
	doc.SetCompression(true)
	doc.SetCatalogSort(true)
	doc.SetTitle("Purchase Order "+documentNumber(order), true)
	doc.SetAuthor(order.Issuer.LegalName, true)
	created := order.CreatedAt
	if !order.IssuedAt.IsZero() {
		created = order.IssuedAt
	}
	if created.IsZero() {
		created = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	doc.SetCreationDate(created.UTC())
	doc.SetModificationDate(created.UTC())
	doc.AddUTF8FontFromBytes("NotoSansThai", "", bytes.Clone(regularFont))
	doc.AddUTF8FontFromBytes("NotoSansThai", "B", bytes.Clone(boldFont))
	doc.AliasNbPages("{nb}")

	layout := purchaseLayout{doc: doc, order: order, totals: totals, lineTotals: lineTotals}
	doc.SetHeaderFunc(layout.header)
	doc.SetFooterFunc(layout.footer)
	layout.render()
	if err := doc.Error(); err != nil {
		return nil, fmt.Errorf("render purchase PDF: %w", err)
	}

	var output bytes.Buffer
	if err := doc.Output(&output); err != nil {
		return nil, fmt.Errorf("render purchase PDF: %w", err)
	}
	if err := doc.Error(); err != nil {
		return nil, fmt.Errorf("render purchase PDF: %w", err)
	}
	return output.Bytes(), nil
}

type purchaseLayout struct {
	doc        *fpdf.Fpdf
	order      purchase.Order
	totals     purchase.Totals
	lineTotals []purchase.LineTotals
}

func (l *purchaseLayout) header() {
	d := l.doc
	if label := statusLabel(l.order.Status); label != "" {
		d.SetFont("NotoSansThai", "B", 52)
		d.SetTextColor(215, 70, 70)
		d.TransformBegin()
		d.TransformRotate(35, pageWidth/2, pageHeight/2)
		d.SetXY(35, 140)
		d.CellFormat(140, 20, label, "", 0, "C", false, 0, "")
		d.TransformEnd()
		d.SetTextColor(35, 42, 52)
	}
}

func (l *purchaseLayout) footer() {
	d := l.doc
	d.SetY(-15)
	d.SetDrawColor(100, 110, 120)
	d.Line(margin, d.GetY(), pageWidth-margin, d.GetY())
	d.SetFont("NotoSansThai", "", 7.5)
	d.SetTextColor(75, 82, 90)
	left := "Purchase order summary • THB • Expected net is not a payment record"
	d.SetXY(margin, -13)
	d.CellFormat(145, 5, tr(left), "", 0, "L", false, 0, "")
	d.CellFormat(37, 5, tr(fmt.Sprintf("Page %d of {nb}", d.PageNo())), "", 0, "R", false, 0, "")
	d.SetTextColor(35, 42, 52)
}

func (l *purchaseLayout) render() {
	l.doc.AddPage()
	l.firstPageHeading()
	l.tableHeader()
	for i, line := range l.order.Lines {
		l.tableLine(line, l.lineTotals[i])
	}
	l.summary()
}

func (l *purchaseLayout) firstPageHeading() {
	d := l.doc
	d.SetXY(margin, 12)
	d.SetFont("NotoSansThai", "B", 18)
	d.CellFormat(130, 10, tr("PURCHASE ORDER"), "", 0, "L", false, 0, "")
	l.logo(pageWidth-margin-18, 12)
	if label := statusLabel(l.order.Status); label != "" {
		d.SetFont("NotoSansThai", "B", 11)
		d.SetTextColor(190, 35, 35)
		d.SetXY(margin, 22)
		d.CellFormat(80, 6, label, "", 0, "L", false, 0, "")
		d.SetTextColor(35, 42, 52)
	}

	d.SetXY(margin, 29)
	d.SetFont("NotoSansThai", "B", 8.5)
	d.CellFormat(46, 5, tr("EXPECTED NET (THB)"), "", 0, "L", false, 0, "")
	netLines := l.wrap(formatMoney(l.totals.Net), 70, "B", 16)
	noteLines := l.wrap("Expected amount, never a record of payment", 66, "", 8)
	l.textAt(margin+46, 34, netLines, 70, 9)
	l.textAt(margin+116, 34, noteLines, 66, 4.5)
	y := 34 + float64(max(len(netLines)*2, len(noteLines)))*4.5 + 3
	l.metadata(y)
	l.parties(d.GetY() + 5)
}

func (l *purchaseLayout) logo(x, y float64) {
	d := l.doc
	d.SetDrawColor(35, 85, 120)
	d.SetLineWidth(0.7)
	d.Rect(x, y, 15, 15, "D")
	d.Line(x, y+11, x+5, y+5)
	d.Line(x+5, y+5, x+9, y+9)
	d.Line(x+9, y+9, x+15, y+2)
	d.SetLineWidth(0.2)
}

func (l *purchaseLayout) metadata(y float64) {
	d := l.doc
	d.SetY(y)
	values := [][2]string{
		{"PO number", documentNumber(l.order)},
		{"Issue date", formatDate(l.order.DocumentDate)},
		{"Due date", formatDate(l.order.DueDate)},
		{"Buyer", l.order.Buyer},
		{"Issuer tax ID / branch", joinNonEmpty(" / ", l.order.Issuer.TaxID, l.order.Issuer.Branch)},
		{"Supplier tax ID / branch", joinNonEmpty(" / ", l.order.Supplier.TaxID, l.order.Supplier.Branch)},
		{"Project / reference", joinNonEmpty(" / ", l.order.Project, l.order.Reference)},
	}
	for _, value := range values {
		lines := l.wrap(value[1], 139, "", 8)
		height := float64(len(lines)) * 5
		l.ensureSpace(height)
		y := d.GetY()
		d.SetXY(margin, y)
		d.SetFont("NotoSansThai", "B", 8)
		d.CellFormat(43, 5, tr(value[0]), "", 0, "L", false, 0, "")
		d.SetFont("NotoSansThai", "", 8)
		l.textAt(margin+43, y, lines, 139, 5)
		d.SetY(y + height)
	}
}

func (l *purchaseLayout) parties(y float64) {
	d := l.doc
	left := l.wrap(l.order.Issuer.LegalName+"\n"+l.order.Issuer.Address, 84, "", 8.5)
	right := l.wrap(l.order.Supplier.LegalName+"\n"+l.order.Supplier.Address, 84, "", 8.5)
	height := float64(max(len(left), len(right)))*4.5 + 8
	l.ensureSpace(height)
	y = d.GetY()
	d.SetFillColor(241, 245, 248)
	d.Rect(margin, y, 89, height, "F")
	d.Rect(margin+93, y, 89, height, "F")
	d.SetXY(margin+2, y+1.5)
	d.SetFont("NotoSansThai", "B", 8.5)
	d.CellFormat(84, 4.5, "ISSUER", "", 0, "L", false, 0, "")
	d.SetXY(margin+95, y+1.5)
	d.CellFormat(84, 4.5, "SUPPLIER", "", 0, "L", false, 0, "")
	d.SetFont("NotoSansThai", "", 8.5)
	l.textAt(margin+2, y+7, left, 84, 4.5)
	l.textAt(margin+95, y+7, right, 84, 4.5)
	d.SetY(y + height + 4)
}

var tableColumns = []struct {
	title string
	width float64
	align string
}{
	{"#", 8, "C"},
	{"Description", 84, "L"},
	{"Quantity / unit", 25, "R"},
	{"Unit price", 31, "R"},
	{"Amount (THB)", 34, "R"},
}

func (l *purchaseLayout) tableHeader() {
	d := l.doc
	l.ensureSpace(8)
	d.SetFont("NotoSansThai", "B", 7.5)
	d.SetFillColor(225, 234, 240)
	d.SetX(margin)
	for _, column := range tableColumns {
		d.CellFormat(column.width, 7, tr(column.title), "1", 0, column.align, true, 0, "")
	}
	d.Ln(-1)
}

func (l *purchaseLayout) tableLine(line purchase.Line, totals purchase.LineTotals) {
	d := l.doc
	quantity := line.Quantity.String()
	if line.Unit != "" {
		quantity += " " + line.Unit
	}
	values := []string{strconv.Itoa(line.Number), line.Description, quantity, formatMoney(line.UnitPrice), formatMoney(totals.Base)}
	cells := make([][]string, len(values))
	rows := 0
	for i, value := range values {
		size := 7.5
		if i == 1 {
			size = 8
		}
		cells[i] = l.wrap(value, tableColumns[i].width-3, "", size)
		rows = max(rows, len(cells[i]))
	}
	for start := 0; start < rows; {
		availableRows := int((bodyBottom - d.GetY() - 1) / 5)
		if availableRows < 1 {
			l.newTablePage()
			availableRows = int((bodyBottom - d.GetY() - 1) / 5)
		}
		count := min(rows-start, availableRows)
		y := d.GetY()
		height := float64(count) * 5
		x := margin
		for i, column := range tableColumns {
			d.Rect(x, y, column.width, height, "D")
			end := min(start+count, len(cells[i]))
			var lines []string
			if start < end {
				lines = cells[i][start:end]
			}
			l.alignedTextAt(x+1.5, y+0.7, lines, column.width-3, 5, column.align)
			x += column.width
		}
		d.SetY(y + height)
		start += count
	}
}

func (l *purchaseLayout) summary() {
	d := l.doc
	l.ensureSpace(30)
	d.Ln(3)
	rows := []summaryRow{
		{"Subtotal", l.totals.Subtotal, false},
		{"Discount", l.totals.Discount, false},
		{"Taxable base", l.totals.TaxableBase, false},
	}
	rows = append(rows, l.vatRows()...)
	rows = append(rows,
		summaryRow{"Gross total", l.totals.Gross, true},
		summaryRow{"Expected withholding (" + l.order.WithholdingRate.String() + "%)", l.totals.Withholding, false},
		summaryRow{"EXPECTED NET", l.totals.Net, true},
	)
	for _, row := range rows {
		style := ""
		if row.bold {
			style = "B"
		}
		labelLines := l.wrap(row.label, 54, style, 8.5)
		valueLines := l.wrap(formatMoney(row.value), 28, style, 8.5)
		height := float64(max(len(labelLines), len(valueLines))) * 5.5
		l.ensureSpace(height)
		y := d.GetY()
		l.textAt(98, y, labelLines, 54, 5.5)
		l.alignedTextAt(154, y, valueLines, 42, 5.5, "R")
		d.SetY(y + height)
	}
	d.Ln(3)
	words := amountInWords(l.totals.Gross, l.order.Issuer.Language)
	l.labeledBlock("Amount in words (gross)", words)
	if l.order.Remarks != "" {
		l.labeledBlock("Remarks", l.order.Remarks)
	}
	if l.order.Issuer.IncludeSignature || l.order.Issuer.IncludeStamp {
		l.signatures()
	}
}

type summaryRow struct {
	label string
	value money.Money
	bold  bool
}

func (l *purchaseLayout) vatRows() []summaryRow {
	type vatGroup struct {
		rate   tax.Rate
		noVAT  bool
		amount money.Money
	}
	groups := make([]vatGroup, 0, len(l.order.Lines))
	indices := make(map[string]int)
	for i, line := range l.order.Lines {
		noVAT := line.VATTreatment == tax.VATNone
		key := line.VATRate.String()
		if noVAT {
			key = "none"
		}
		index, ok := indices[key]
		if !ok {
			index = len(groups)
			indices[key] = index
			groups = append(groups, vatGroup{rate: line.VATRate, noVAT: noVAT})
		}
		groups[index].amount, _ = groups[index].amount.Add(l.lineTotals[i].VAT)
	}
	if len(groups) == 1 {
		group := groups[0]
		label := "VAT (" + group.rate.String() + "%)"
		if group.noVAT {
			label = "VAT (no VAT)"
		}
		return []summaryRow{{label: label, value: l.totals.VAT}}
	}
	rows := make([]summaryRow, 0, len(groups))
	for _, group := range groups {
		label := "VAT (" + group.rate.String() + "%)"
		if group.noVAT {
			label = "VAT (no VAT)"
		}
		rows = append(rows, summaryRow{label: label, value: group.amount})
	}
	return rows
}

func (l *purchaseLayout) labeledBlock(label, value string) {
	d := l.doc
	lines := l.wrap(value, contentWide-4, "", 8)
	for len(lines) == 0 {
		lines = []string{""}
	}
	for start := 0; start < len(lines); {
		l.ensureSpace(9)
		d.SetFont("NotoSansThai", "B", 8)
		d.SetX(margin)
		d.CellFormat(contentWide, 5, tr(label), "", 1, "L", false, 0, "")
		available := int((bodyBottom - d.GetY()) / 4.5)
		if available < 1 {
			l.continuationPage()
			available = int((bodyBottom - d.GetY()) / 4.5)
		}
		count := min(available, len(lines)-start)
		d.SetFont("NotoSansThai", "", 8)
		l.textAt(margin+2, d.GetY(), lines[start:start+count], contentWide-4, 4.5)
		d.SetY(d.GetY() + float64(count)*4.5 + 3)
		start += count
	}
}

func (l *purchaseLayout) signatures() {
	d := l.doc
	l.ensureSpace(28)
	y := d.GetY() + 5
	if l.order.Issuer.IncludeSignature {
		d.Line(margin+10, y+10, margin+75, y+10)
		d.SetXY(margin+10, y+11)
		d.SetFont("NotoSansThai", "", 8)
		d.CellFormat(65, 5, "Authorized signature / date", "", 0, "C", false, 0, "")
	}
	if l.order.Issuer.IncludeStamp {
		d.Line(122, y+10, 187, y+10)
		d.SetXY(122, y+11)
		d.SetFont("NotoSansThai", "", 8)
		d.CellFormat(65, 5, "Company stamp / date", "", 0, "C", false, 0, "")
	}
	d.SetY(y + 18)
}

func (l *purchaseLayout) newTablePage() {
	l.continuationPage()
	l.tableHeader()
}

func (l *purchaseLayout) continuationPage() {
	l.doc.AddPage()
	l.doc.SetY(18)
	l.doc.SetFont("NotoSansThai", "B", 10)
	l.doc.CellFormat(contentWide, 6, "Purchase order (continued)", "", 1, "L", false, 0, "")
	l.doc.Ln(2)
}

func (l *purchaseLayout) ensureSpace(height float64) {
	if l.doc.GetY()+height > bodyBottom {
		l.continuationPage()
	}
}

func (l *purchaseLayout) wrap(value string, width float64, style string, size float64) []string {
	l.doc.SetFont("NotoSansThai", style, size)
	paragraphs := strings.Split(strings.ReplaceAll(value, "\r\n", "\n"), "\n")
	var result []string
	for _, paragraph := range paragraphs {
		if paragraph == "" {
			result = append(result, "")
			continue
		}
		line := ""
		for _, r := range paragraph {
			candidate := line + string(r)
			if line != "" && l.doc.GetStringWidth(candidate) > width {
				result = append(result, strings.TrimRight(line, " "))
				line = string(r)
				if r == ' ' {
					line = ""
				}
			} else {
				line = candidate
			}
		}
		result = append(result, line)
	}
	return result
}

func (l *purchaseLayout) textAt(x, y float64, lines []string, width, height float64) {
	l.alignedTextAt(x, y, lines, width, height, "L")
}

func (l *purchaseLayout) alignedTextAt(x, y float64, lines []string, width, height float64, align string) {
	d := l.doc
	for _, line := range lines {
		d.SetXY(x, y)
		d.CellFormat(width, height, tr(line), "", 0, align, false, 0, "")
		y += height
	}
}

func statusLabel(status purchase.Status) string {
	switch status {
	case purchase.StatusDraft:
		return "DRAFT"
	case purchase.StatusVoid:
		return "VOID"
	default:
		return ""
	}
}

func documentNumber(order purchase.Order) string {
	if strings.TrimSpace(order.Number) != "" {
		return strings.TrimSpace(order.Number)
	}
	return "DRAFT-" + order.ID
}

func formatDate(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Format("2006-01-02")
}

func formatMoney(value money.Money) string {
	text := value.String()
	sign := ""
	if strings.HasPrefix(text, "-") {
		sign, text = "-", text[1:]
	}
	parts := strings.SplitN(text, ".", 2)
	for i := len(parts[0]) - 3; i > 0; i -= 3 {
		parts[0] = parts[0][:i] + "," + parts[0][i:]
	}
	return sign + parts[0] + "." + parts[1]
}

func joinNonEmpty(separator string, values ...string) string {
	var present []string
	for _, value := range values {
		if value != "" {
			present = append(present, value)
		}
	}
	return strings.Join(present, separator)
}

func tr(value string) string {
	return value
}

func amountInWords(value money.Money, language string) string {
	if strings.HasPrefix(strings.ToLower(language), "th") {
		return thaiAmount(value.Satang())
	}
	return englishAmount(value.Satang())
}

func englishAmount(satang int64) string {
	negative := satang < 0
	baht, fraction := splitSatang(satang)
	words := "zero"
	if baht != 0 {
		words = englishInteger(baht)
	}
	result := words + " baht"
	if fraction == 0 {
		result += " only"
	} else {
		result += " and " + englishInteger(fraction) + " satang"
	}
	if negative {
		result = "minus " + result
	}
	return result
}

func englishInteger(value int64) string {
	if value < 1000 {
		return englishBelowThousand(value)
	}
	groups := []struct {
		value int64
		name  string
	}{{1_000_000_000_000, "trillion"}, {1_000_000_000, "billion"}, {1_000_000, "million"}, {1_000, "thousand"}}
	var parts []string
	remaining := value
	for _, group := range groups {
		if remaining >= group.value {
			parts = append(parts, englishInteger(remaining/group.value)+" "+group.name)
			remaining %= group.value
		}
	}
	if remaining != 0 {
		parts = append(parts, englishBelowThousand(remaining))
	}
	return strings.Join(parts, " ")
}

func englishBelowThousand(value int64) string {
	ones := []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen"}
	tens := []string{"", "", "twenty", "thirty", "forty", "fifty", "sixty", "seventy", "eighty", "ninety"}
	if value < 20 {
		return ones[value]
	}
	if value < 100 {
		result := tens[value/10]
		if value%10 != 0 {
			result += "-" + ones[value%10]
		}
		return result
	}
	result := ones[value/100] + " hundred"
	if value%100 != 0 {
		result += " " + englishBelowThousand(value%100)
	}
	return result
}

func thaiAmount(satang int64) string {
	negative := satang < 0
	baht, fraction := splitSatang(satang)
	result := thaiInteger(baht) + "บาท"
	if fraction == 0 {
		result += "ถ้วน"
	} else {
		result += thaiInteger(fraction) + "สตางค์"
	}
	if negative {
		result = "ลบ" + result
	}
	return result
}

func splitSatang(satang int64) (int64, int64) {
	magnitude := uint64(satang)
	if satang < 0 {
		magnitude = uint64(-(satang + 1)) + 1
	}
	return int64(magnitude / 100), int64(magnitude % 100)
}

func thaiInteger(value int64) string {
	if value < 0 {
		return thaiInteger(-value)
	}
	if value == 0 {
		return "ศูนย์"
	}
	if value >= 1_000_000 {
		result := thaiInteger(value/1_000_000) + "ล้าน"
		if value%1_000_000 != 0 {
			result += thaiInteger(value % 1_000_000)
		}
		return result
	}
	digits := []string{"", "หนึ่ง", "สอง", "สาม", "สี่", "ห้า", "หก", "เจ็ด", "แปด", "เก้า"}
	units := []string{"", "สิบ", "ร้อย", "พัน", "หมื่น", "แสน"}
	text := strconv.FormatInt(value, 10)
	var result strings.Builder
	for i, r := range text {
		digit := int(r - '0')
		position := len(text) - i - 1
		if digit == 0 {
			continue
		}
		switch {
		case position == 0 && digit == 1 && len(text) > 1:
			result.WriteString("เอ็ด")
		case position == 1 && digit == 1:
			result.WriteString("สิบ")
		case position == 1 && digit == 2:
			result.WriteString("ยี่สิบ")
		default:
			result.WriteString(digits[digit] + units[position])
		}
	}
	return result.String()
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
