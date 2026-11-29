package pdf_test

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/pdf"
	"agentaccount/purchase"
	"agentaccount/tax"
)

func TestPurchaseRendererTextLayoutFontsAndDeterminism(t *testing.T) {
	order := issuedOrder()
	order.Supplier.LegalName = "บริษัท ตัวอย่างสมมุติ จำกัด " + strings.Repeat("LongUnbrokenSupplierName", 8)
	order.Supplier.Address = "123 ถนนสมมุติ\nแขวงทดสอบ เขตตัวอย่าง กรุงเทพฯ 10100"
	order.Issuer.LegalName = "Example Synthetic Issuer Company Limited " + strings.Repeat("ชื่อยาวไม่มีช่องว่าง", 6)
	order.Remarks = "Visible remarks: deliver after approval.\nหมายเหตุที่แสดงได้"
	order.InternalNotes = "secret internal purchasing note"
	order.Issuer.IncludeSignature = true
	order.Issuer.IncludeStamp = true
	for i := 2; i <= 48; i++ {
		line := order.Lines[0]
		line.Number = i
		line.Description = "Synthetic service line " + strconv.Itoa(i) + "\n" + strings.Repeat("ThaiรายละเอียดยาวและEnglishWithoutBreaks", 3)
		order.Lines = append(order.Lines, line)
		lineTotals := order.LineTotalSnapshots[0]
		order.LineTotalSnapshots = append(order.LineTotalSnapshots, lineTotals)
	}

	renderer := pdf.NewRenderer()
	first, err := renderer.Render(order)
	if err != nil {
		t.Fatal(err)
	}
	second, err := renderer.Render(order.Clone())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("same frozen order produced different PDF bytes")
	}
	if bytes.Contains(first, []byte("secret internal purchasing note")) {
		t.Fatal("internal notes leaked into PDF bytes")
	}

	inspection := inspectPDF(t, first)
	for _, expected := range []string{
		"PURCHASE ORDER", "PO-2026-0042", "2026-11-01", "2026-11-30",
		"EXPECTED NET", "1,170.56", "1,234.56", "1,234.56", "1,234.56",
		"one thousand two hundred thirty-four baht and fifty-six satang",
		"Visible remarks", "หมายเหตุ", "Authorized signature", "Company stamp",
		"Page 1 of", "LongUnbrokenSupplierName", "Thaiรายละเอียดยาว",
	} {
		if !strings.Contains(inspection.text, expected) {
			t.Errorf("extracted text does not contain %q", expected)
		}
	}
	if strings.Contains(inspection.text, order.InternalNotes) || strings.Contains(inspection.text, "PAID") {
		t.Fatalf("internal or paid text leaked:\n%s", inspection.text)
	}
	if inspection.pages < 2 {
		t.Fatalf("long order produced %d page(s), want multiple", inspection.pages)
	}
	if got := strings.Count(inspection.text, "Description"); got != inspection.pages {
		t.Errorf("table header count = %d, pages = %d", got, inspection.pages)
	}
	if got := strings.Count(inspection.text, "Amount in words"); got != 1 {
		t.Errorf("amount-in-words blocks = %d, want 1", got)
	}
	if !strings.Contains(inspection.info, "Page size:") || !strings.Contains(inspection.info, "(A4)") {
		t.Errorf("not A4:\n%s", inspection.info)
	}
	assertEmbeddedNotoFonts(t, inspection.fonts)
	assertTextWithinPage(t, inspection.bbox)
}

func TestPurchaseRendererSupportsMixedSymbolsAndNoOverlap(t *testing.T) {
	order := issuedOrder()
	order.Lines[0].Description = "บริการออกแบบ & UI/UX — ฿1,234.56 • €99.00 (Phase #1)"
	order.Remarks = "ชำระเป็น THB/฿ หรือ 1,234.56 บาท — \"Siam Demo\" 100%"
	data, err := pdf.NewRenderer().Render(order)
	if err != nil {
		t.Fatal(err)
	}
	inspection := inspectPDF(t, data)
	for _, expected := range []string{"บริการออกแบบ", "UI/UX", "฿1,234.56", "€99.00", "Phase #1", "\"Siam Demo\"", "100%"} {
		if !strings.Contains(inspection.text, expected) {
			t.Errorf("extracted text missing %q:\n%s", expected, inspection.text)
		}
	}
	assertEmbeddedNotoFonts(t, inspection.fonts)
	assertTextWithinPage(t, inspection.bbox)
	assertNoWordOverlap(t, inspection.bbox)
}

func TestPurchaseRendererStatusesThaiWordsAndDraftCalculation(t *testing.T) {
	renderer := pdf.NewRenderer()
	for _, test := range []struct {
		status      purchase.Status
		watermark   string
		notExpected string
	}{
		{purchase.StatusDraft, "DRAFT", ""},
		{purchase.StatusIssued, "", "DRAFT"},
		{purchase.StatusClosed, "", "VOID"},
		{purchase.StatusVoid, "VOID", ""},
	} {
		t.Run(string(test.status), func(t *testing.T) {
			order := issuedOrder()
			order.Status = test.status
			order.Issuer.Language = "th"
			data, err := renderer.Render(order)
			if err != nil {
				t.Fatal(err)
			}
			text := inspectPDF(t, data).text
			compactText := strings.Join(strings.Fields(text), "")
			if test.watermark != "" && !strings.Contains(compactText, test.watermark) {
				t.Errorf("missing %s label:\n%s", test.watermark, text)
			}
			if test.notExpected != "" && strings.Contains(text, test.notExpected) {
				t.Errorf("unexpected %s label", test.notExpected)
			}
			if !strings.Contains(text, "หนึ่งพันสองร้อยสามสิบสี่บาทห้าสิบหกสตางค์") {
				t.Errorf("wrong Thai amount in words:\n%s", text)
			}
		})
	}

	draft := issuedOrder()
	draft.Status = purchase.StatusDraft
	draft.Number = ""
	draft.TotalSnapshot = purchase.Totals{}
	draft.LineTotalSnapshots = nil
	data, err := renderer.Render(draft)
	if err != nil {
		t.Fatal(err)
	}
	text := inspectPDF(t, data).text
	if !strings.Contains(text, "1,234.56") || !strings.Contains(text, "one thousand two hundred thirty-four baht") {
		t.Fatalf("draft totals were not calculated from its lines:\n%s", text)
	}
}

func TestPurchaseRendererUsesFrozenNonDraftTotals(t *testing.T) {
	order := issuedOrder()
	order.Lines[0].UnitPrice = money.THB(99999900)
	order.TotalSnapshot.Gross = money.THB(123456)
	data, err := pdf.NewRenderer().Render(order)
	if err != nil {
		t.Fatal(err)
	}
	text := inspectPDF(t, data).text
	if !strings.Contains(text, "1,234.56") || !strings.Contains(text, "one thousand two hundred thirty-four baht") {
		t.Fatalf("issued PDF recomputed instead of using snapshots:\n%s", text)
	}
}

func TestPurchaseRendererZeroSatangWords(t *testing.T) {
	order := issuedOrder()
	order.TotalSnapshot.Gross = money.THB(100000)
	order.Issuer.Language = "th"
	data, err := pdf.NewRenderer().Render(order)
	if err != nil {
		t.Fatal(err)
	}
	if text := inspectPDF(t, data).text; !strings.Contains(text, "หนึ่งพันบาทถ้วน") {
		t.Fatalf("zero-satang Thai words missing:\n%s", text)
	}
}

func TestPurchaseRendererWrapsLongCommercialAndMaximumValues(t *testing.T) {
	order := issuedOrder()
	order.Number = "PO" + strings.Repeat("เลขที่ยาว", 12) + strings.Repeat("UnbrokenEnglishNumber", 8)
	order.Buyer = strings.Repeat("ผู้ซื้อสมมุติ", 10) + strings.Repeat("BuyerWithoutSpaces", 7)
	order.Issuer.TaxID = strings.Repeat("1234567890", 8)
	order.Issuer.Branch = strings.Repeat("สำนักงานใหญ่", 7)
	order.Supplier.TaxID = strings.Repeat("9876543210", 8)
	order.Supplier.Branch = strings.Repeat("BranchWithoutSpaces", 6)
	order.Project = strings.Repeat("โครงการสมมุติ", 8)
	order.Reference = strings.Repeat("ReferenceWithoutSpaces", 7)
	order.WithholdingRate = tax.Rate(9999)
	maximum := money.Money(1<<63 - 1)
	order.Lines[0].Quantity = mustDecimal("92233720368547758.07")
	order.Lines[0].Unit = strings.Repeat("หน่วย", 8) + strings.Repeat("UnitWithoutSpaces", 5)
	order.Lines[0].UnitPrice = maximum
	order.LineTotalSnapshots[0].Base = maximum
	order.TotalSnapshot = purchase.Totals{Subtotal: maximum, TaxableBase: maximum, Gross: maximum, Withholding: maximum, Net: maximum}

	data, err := pdf.NewRenderer().Render(order)
	if err != nil {
		t.Fatal(err)
	}
	inspection := inspectPDF(t, data)
	compact := strings.Join(strings.Fields(inspection.raw), "")
	for _, value := range []string{
		order.Number, order.Buyer, order.Issuer.TaxID, order.Issuer.Branch,
		order.Supplier.TaxID, order.Supplier.Branch, order.Project, order.Reference,
		order.Lines[0].Quantity.String(), order.Lines[0].Unit, "92,233,720,368,547,758.07",
		"Expected withholding (99.99%)",
	} {
		if !strings.Contains(compact, strings.Join(strings.Fields(value), "")) {
			t.Errorf("wrapped value missing or altered: %q", value)
		}
	}
	assertTextWithinPage(t, inspection.bbox)
	assertNoWordOverlap(t, inspection.bbox)
}

func TestPurchaseRendererVATAndWithholdingRates(t *testing.T) {
	t.Run("uniform", func(t *testing.T) {
		order := issuedOrder()
		order.Lines[0].VATTreatment = tax.VATExcluded
		order.Lines[0].VATRate = tax.Rate(700)
		order.LineTotalSnapshots[0].VAT = money.THB(8642)
		order.TotalSnapshot.VAT = money.THB(8642)
		order.WithholdingRate = tax.Rate(275)
		data, err := pdf.NewRenderer().Render(order)
		if err != nil {
			t.Fatal(err)
		}
		compact := compactPDFText(inspectPDF(t, data).text)
		for _, expected := range []string{"VAT(7.00%)", "86.42", "Expectedwithholding(2.75%)", "64.00"} {
			if !strings.Contains(compact, expected) {
				t.Errorf("missing %q in %s", expected, compact)
			}
		}
	})

	t.Run("mixed", func(t *testing.T) {
		order := issuedOrder()
		order.Lines = []purchase.Line{
			{Number: 1, Description: "Seven percent first", Quantity: mustDecimal("1"), Unit: "job", UnitPrice: money.THB(1000), VATTreatment: tax.VATExcluded, VATRate: tax.Rate(700)},
			{Number: 2, Description: "Zero rated", Quantity: mustDecimal("1"), Unit: "job", UnitPrice: money.THB(2000), VATTreatment: tax.VATExcluded, VATRate: tax.Rate(0)},
			{Number: 3, Description: "No VAT", Quantity: mustDecimal("1"), Unit: "job", UnitPrice: money.THB(3000), VATTreatment: tax.VATNone, VATRate: tax.Rate(0)},
			{Number: 4, Description: "Seven percent second", Quantity: mustDecimal("1"), Unit: "job", UnitPrice: money.THB(2000), VATTreatment: tax.VATExcluded, VATRate: tax.Rate(700)},
		}
		order.LineTotalSnapshots = []purchase.LineTotals{
			{Base: money.THB(1000), VAT: money.THB(70), Gross: money.THB(1070)},
			{Base: money.THB(2000), Gross: money.THB(2000)},
			{Base: money.THB(3000), Gross: money.THB(3000)},
			{Base: money.THB(2000), VAT: money.THB(140), Gross: money.THB(2140)},
		}
		order.TotalSnapshot = purchase.Totals{Subtotal: money.THB(8000), TaxableBase: money.THB(8000), VAT: money.THB(210), Gross: money.THB(8210), Net: money.THB(8210)}
		data, err := pdf.NewRenderer().Render(order)
		if err != nil {
			t.Fatal(err)
		}
		inspection := inspectPDF(t, data)
		compact := compactPDFText(inspection.text)
		for _, expected := range []string{"VAT(7.00%)2.10", "VAT(0.00%)0.00", "VAT(noVAT)0.00", "Grosstotal82.10"} {
			if !strings.Contains(compact, expected) {
				t.Errorf("missing mixed-rate result %q in %s", expected, compact)
			}
		}
		assertTextWithinPage(t, inspection.bbox)
		assertNoWordOverlap(t, inspection.bbox)
	})

	t.Run("no VAT", func(t *testing.T) {
		order := issuedOrder()
		order.Lines[0].VATTreatment = tax.VATNone
		data, err := pdf.NewRenderer().Render(order)
		if err != nil {
			t.Fatal(err)
		}
		if compact := compactPDFText(inspectPDF(t, data).text); !strings.Contains(compact, "VAT(noVAT)0.00") {
			t.Errorf("missing no-VAT label in %s", compact)
		}
	})
}

func compactPDFText(text string) string {
	return strings.Join(strings.Fields(text), "")
}

func issuedOrder() purchase.Order {
	return purchase.Order{
		ID: "purchase/synthetic/42", CompanyID: "company-synthetic", Number: "PO-2026-0042",
		Status: purchase.StatusIssued, DocumentDate: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		DueDate:   time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC),
		CreatedAt: time.Date(2026, 10, 30, 8, 9, 10, 0, time.UTC), IssuedAt: time.Date(2026, 11, 1, 2, 3, 4, 0, time.UTC),
		Buyer: "Fictional Buyer", Project: "Synthetic Project", Reference: "REF/TEST",
		Issuer:             purchase.IssuerSnapshot{LegalName: "Example Synthetic Issuer Co., Ltd.", Address: "99 Example Road\nSample District 10000", TaxID: "0105555000001", Branch: "Head office", Language: "en"},
		Supplier:           party.SupplierSnapshot{SupplierID: "supplier-synthetic", LegalName: "Example Synthetic Supplier Co., Ltd.", Address: "88 Sample Avenue\nTest Town 20000", TaxID: "0105555000002", Branch: "00000"},
		Lines:              []purchase.Line{{Number: 1, Description: "Synthetic consulting service\nรายละเอียดการให้คำปรึกษา", Quantity: mustDecimal("1"), Unit: "job", UnitPrice: money.THB(123456), UnitPriceSet: true, VATTreatment: tax.VATExcluded, VATRate: tax.Rate(0), VATRateSet: true}},
		TotalSnapshot:      purchase.Totals{Subtotal: money.THB(123456), TaxableBase: money.THB(123456), Gross: money.THB(123456), Withholding: money.THB(6400), Net: money.THB(117056)},
		LineTotalSnapshots: []purchase.LineTotals{{Subtotal: money.THB(123456), Base: money.THB(123456), Gross: money.THB(123456)}},
	}
}

func mustDecimal(value string) money.Decimal {
	result, err := money.ParseDecimal(value)
	if err != nil {
		panic(err)
	}
	return result
}

type pdfInspection struct {
	text, raw, info, fonts, bbox string
	pages                        int
}

func inspectPDF(t *testing.T, data []byte) pdfInspection {
	t.Helper()
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		t.Fatalf("invalid PDF prefix: %q", data[:min(len(data), 100)])
	}
	for _, tool := range []string{"pdftotext", "pdfinfo", "pdffonts"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is unavailable; PDF tool inspection skipped", tool)
		}
	}
	path := filepath.Join(t.TempDir(), "purchase.pdf")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	text := commandOutput(t, "pdftotext", "-layout", path, "-")
	raw := commandOutput(t, "pdftotext", "-raw", path, "-")
	info := commandOutput(t, "pdfinfo", path)
	fonts := commandOutput(t, "pdffonts", path)
	bbox := ""
	if _, err := exec.LookPath("pdftotext-bbox"); err == nil {
		bbox = commandOutput(t, "pdftotext-bbox", path, "-")
	} else if _, err := exec.LookPath("pdftotext"); err == nil {
		bbox = commandOutput(t, "pdftotext", "-bbox", path, "-")
	}
	pages := 0
	for _, line := range strings.Split(info, "\n") {
		if strings.HasPrefix(line, "Pages:") {
			pages, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "Pages:")))
		}
	}
	return pdfInspection{text: text, raw: raw, info: info, fonts: fonts, bbox: bbox, pages: pages}
}

func commandOutput(t *testing.T, name string, args ...string) string {
	t.Helper()
	command := exec.Command(name, args...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, output)
	}
	return string(output)
}

func assertEmbeddedNotoFonts(t *testing.T, fontsOutput string) {
	t.Helper()
	var hasLatin, hasThai bool
	for _, line := range strings.Split(fontsOutput, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		name := strings.ToLower(fields[0])
		switch {
		case strings.Contains(name, "notosansthai"):
			hasThai = true
		case strings.Contains(name, "notosans"):
			hasLatin = true
		default:
			continue
		}
		if !strings.Contains(line, "yes no  yes") {
			t.Errorf("embedded font %q missing emb=yes sub=no uni=yes: %s", fields[0], line)
		}
	}
	if !hasLatin || !hasThai {
		t.Errorf("expected both NotoSans and NotoSansThai embedded fonts:\n%s", fontsOutput)
	}
}

func assertTextWithinPage(t *testing.T, bbox string) {
	t.Helper()
	if bbox == "" {
		t.Skip("pdftotext bbox output unavailable")
	}
	for _, line := range strings.Split(bbox, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "<word ") {
			continue
		}
		var xMin, yMin, xMax, yMax float64
		if _, err := fmt.Sscanf(line, `<word xMin="%f" yMin="%f" xMax="%f" yMax="%f"`, &xMin, &yMin, &xMax, &yMax); err != nil {
			t.Fatalf("parse bbox %q: %v", line, err)
		}
		if xMin < 0 || yMin < 0 || xMax > 596 || yMax > 842 || xMin > xMax || yMin > yMax {
			t.Errorf("text outside A4: %s", line)
		}
	}
}

type bboxDocument struct {
	Pages []struct {
		Words []struct {
			XMin float64 `xml:"xMin,attr"`
			YMin float64 `xml:"yMin,attr"`
			XMax float64 `xml:"xMax,attr"`
			YMax float64 `xml:"yMax,attr"`
			Text string  `xml:",chardata"`
		} `xml:"word"`
	} `xml:"page"`
}

func assertNoWordOverlap(t *testing.T, input string) {
	t.Helper()
	if input == "" {
		t.Skip("pdftotext bbox output unavailable")
	}
	var document bboxDocument
	if err := xml.Unmarshal([]byte(input), &document); err != nil {
		t.Fatalf("parse bbox document: %v", err)
	}
	for pageIndex, page := range document.Pages {
		for i, left := range page.Words {
			for _, right := range page.Words[i+1:] {
				xOverlap := min(left.XMax, right.XMax) - max(left.XMin, right.XMin)
				yOverlap := min(left.YMax, right.YMax) - max(left.YMin, right.YMin)
				if xOverlap > 0.5 && yOverlap > 0.5 {
					t.Errorf("page %d words %q and %q overlap by %.2f x %.2f points", pageIndex+1, left.Text, right.Text, xOverlap, yOverlap)
				}
			}
		}
	}
}
