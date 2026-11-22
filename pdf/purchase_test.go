package pdf_test

import (
	"bytes"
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
	if !strings.Contains(strings.ToLower(inspection.fonts), "notosansthai") || !strings.Contains(inspection.fonts, "yes no  yes") {
		t.Errorf("Thai font not embedded with Unicode mapping:\n%s", inspection.fonts)
	}
	assertTextWithinPage(t, inspection.bbox)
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
	text, info, fonts, bbox string
	pages                   int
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
	return pdfInspection{text: text, info: info, fonts: fonts, bbox: bbox, pages: pages}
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
