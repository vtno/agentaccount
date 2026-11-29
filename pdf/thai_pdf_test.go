package pdf_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentaccount/money"
	"agentaccount/pdf"
	"agentaccount/sales"
	"agentaccount/tax"
)

func TestRenderSalesThaiMarkShapingPDFExtractionAndLayout(t *testing.T) {
	qty, err := money.ParseDecimal("1")
	if err != nil {
		t.Fatalf("parse quantity: %v", err)
	}
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	phrases := []string{"ใบแจ้งหนี้", "ปี่", "กิ้", "น้ำ", "ป้ำ", "ผู้หญิง", "ชื่", "ฎีกา"}

	doc := sales.Document{
		ID:        "sale_thai_marks_test",
		CompanyID: "comp_thai_test",
		Type:      sales.TypeInvoice,
		Number:    "INV-2026-0001",
		Version:   1,
		Status:    sales.StatusDraft,
		Issuer: sales.IssuerSnapshot{
			LegalName: "บริษัท ตัวอย่าง น้ำป้ำ ผู้หญิง จำกัด",
			Address:   "99 ถนนราชดำเนิน กรุงเทพมหานคร 10200",
			TaxID:     "0105559999999",
			Branch:    "สำนักงานใหญ่",
			Language:  "th",
		},
		Customer: sales.Customer{
			CustomerID: "cust_1",
			LegalName:  "ลูกค้าชื่อยาว ปี่ กิ้ น้ำ ป้ำ ผู้หญิง ชื่ ฎีกา",
			Address:    "123 อาคารตัวอย่าง กรุงเทพมหานคร 10110",
			TaxID:      "0105551234567",
			Branch:     "00000",
		},
		DocumentDate: now,
		DueDate:      now.AddDate(0, 0, 14),
		Remarks:      strings.Join(phrases, " "),
		Lines: []sales.Line{
			{
				Number:       1,
				Description:  "บริการทดสอบสระและวรรณยุกต์ " + strings.Join(phrases, " "),
				Quantity:     qty,
				Unit:         "งาน",
				UnitPrice:    money.THB(150000),
				UnitPriceSet: true,
				VATTreatment: tax.VATExcluded,
				VATRate:      tax.Rate(700),
				VATRateSet:   true,
			},
		},
		CreatedAt: now,
		UpdatedAt: now,
	}

	pdfBytes, err := pdf.NewRenderer().RenderSales(doc, false)
	if err != nil {
		t.Fatalf("RenderSales: %v", err)
	}
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) {
		t.Fatalf("expected PDF header, got %q", pdfBytes[:min(len(pdfBytes), 16)])
	}

	pdfPath := filepath.Join(t.TempDir(), "thai-marks-invoice.pdf")
	if err := os.WriteFile(pdfPath, pdfBytes, 0o600); err != nil {
		t.Fatalf("write temp PDF: %v", err)
	}

	if pdffonts, err := exec.LookPath("pdffonts"); err != nil {
		t.Skip("pdffonts binary unavailable")
	} else {
		fontsOut, err := exec.Command(pdffonts, pdfPath).CombinedOutput()
		if err != nil {
			t.Fatalf("pdffonts failed: %v\n%s", err, fontsOut)
		}
		assertEmbeddedNotoFonts(t, string(fontsOut))
	}

	pdftotext, err := exec.LookPath("pdftotext")
	if err != nil {
		t.Skip("pdftotext binary unavailable")
	}

	textOut, err := exec.Command(pdftotext, pdfPath, "-").CombinedOutput()
	if err != nil {
		t.Fatalf("pdftotext failed: %v\n%s", err, textOut)
	}
	extracted := string(textOut)
	for _, phrase := range phrases {
		if !strings.Contains(extracted, phrase) {
			t.Errorf("extracted PDF text missing exact Unicode sequence %q\ntext=%s", phrase, extracted)
		}
	}

	bboxOut, err := exec.Command(pdftotext, "-bbox", pdfPath, "-").CombinedOutput()
	if err != nil {
		t.Fatalf("pdftotext -bbox failed: %v\n%s", err, bboxOut)
	}
	assertNoWordOverlap(t, string(bboxOut))
}
