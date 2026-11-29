package pdf_test

import (
	"bytes"
	"strconv"
	"strings"
	"testing"
	"time"

	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/pdf"
	"agentaccount/sales"
	"agentaccount/tax"
)

func TestSalesRendererAllDocumentTypesAndFrozenText(t *testing.T) {
	invoice := issuedSale(t, sales.TypeInvoice)
	quotation := issuedSale(t, sales.TypeQuotation)
	receipt := issuedReceipt(t, invoice)
	taxInvoice := issuedTaxInvoice(t, invoice)
	creditNote := issuedAdjustment(t, invoice, sales.TypeCreditNote)
	debitNote := issuedAdjustment(t, invoice, sales.TypeDebitNote)

	for _, test := range []struct {
		name     string
		document sales.Document
		expected []string
	}{
		{"quotation", quotation, []string{"QUOTATION", "QT-2026-0001", "ต้นฉบับ", "ORIGINAL"}},
		{"invoice", invoice, []string{"INVOICE", "INV-2026-0001", "132.09", "one hundred thirty-two baht and nine satang"}},
		{"receipt", receipt, []string{"RECEIPT", "INV-2026-0001", "2026-11-20", "bank_transfer", "PAY-REF-1", "50.00", "3.00", "WHT-REF-1", "OUTSTANDING CASH AT ISSUE", "58.39", "OUTSTANDING WITHHOLDING AT ISSUE", "0.70", "OUTSTANDING TOTAL AT ISSUE", "59.09"}},
		{"tax invoice", taxInvoice, []string{"TAX INVOICE", "INV-2026-0001", "2026-11-21"}},
		{"credit note", creditNote, []string{"CREDIT NOTE", "INV-2026-0001", "Price correction", "Original", "Revised", "Signed impact", "-10.00", "-10.70", "121.39", "minus ten baht and seventy satang"}},
		{"debit note", debitNote, []string{"DEBIT NOTE", "INV-2026-0001", "Price correction", "10.70", "142.79", "ten baht and seventy satang"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			document := test.document
			document.InternalNotes = "secret internal sales note"
			document.Remarks = "Customer-visible remark\nหมายเหตุสำหรับลูกค้า"
			data, err := pdf.NewRenderer().RenderSales(document, false)
			if err != nil {
				t.Fatal(err)
			}
			inspection := inspectPDF(t, data)
			compact := compactPDFText(inspection.text)
			for _, expected := range test.expected {
				if !strings.Contains(compact, compactPDFText(expected)) {
					t.Errorf("missing %q:\n%s", expected, inspection.text)
				}
			}
			for _, common := range []string{"Example Synthetic Customer", "บริษัท ลูกค้าสมมุติ", "Example Synthetic Issuer", "Customer-visible remark", "หมายเหตุสำหรับลูกค้า", "Page 1 of"} {
				if !strings.Contains(compact, compactPDFText(common)) {
					t.Errorf("missing common text %q", common)
				}
			}
			if strings.Contains(inspection.text, document.InternalNotes) {
				t.Fatal("internal notes leaked into extracted PDF text")
			}
			if !strings.Contains(inspection.info, "(A4)") || !strings.Contains(strings.ToLower(inspection.fonts), "notosansthai") || !strings.Contains(inspection.fonts, "yes no  yes") {
				t.Fatalf("wrong page or font inspection:\n%s\n%s", inspection.info, inspection.fonts)
			}
			assertTextWithinPage(t, inspection.bbox)
		})
	}
}

func TestSalesRendererCopyStatusDraftAndFrozenTotals(t *testing.T) {
	renderer := pdf.NewRenderer()
	invoice := issuedSale(t, sales.TypeInvoice)
	original, err := renderer.RenderSales(invoice, false)
	if err != nil {
		t.Fatal(err)
	}
	copyPDF, err := renderer.RenderSales(invoice.Clone(), true)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(original, copyPDF) {
		t.Fatal("copy PDF did not change")
	}
	if text := inspectPDF(t, copyPDF).text; !strings.Contains(compactPDFText(text), "สำเนา/COPY") || strings.Contains(compactPDFText(text), "ต้นฉบับ/ORIGINAL") {
		t.Fatalf("wrong copy designation:\n%s", text)
	}
	again, err := renderer.RenderSales(invoice.Clone(), false)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(original, again) {
		t.Fatal("identical frozen sales document produced different bytes")
	}

	for _, status := range []sales.Status{sales.StatusDraft, sales.StatusVoid, sales.StatusRejected} {
		document := invoice.Clone()
		document.Status = status
		data, err := renderer.RenderSales(document, false)
		if err != nil {
			t.Fatal(err)
		}
		label := strings.ToUpper(string(status))
		if !strings.Contains(inspectPDF(t, data).text, label) {
			t.Errorf("%s status label missing", status)
		}
	}

	frozen := invoice.Clone()
	frozen.Lines[0].Description = "Changed after issue must not affect frozen total"
	frozen.Lines[0].UnitPrice = money.THB(99999900)
	frozen.TotalSnapshot.Gross = money.THB(13209)
	data, err := renderer.RenderSales(frozen, false)
	if err != nil {
		t.Fatal(err)
	}
	if text := inspectPDF(t, data).text; !strings.Contains(text, "132.09") || strings.Contains(text, "9,999,999.00") {
		t.Fatalf("non-draft PDF did not use frozen totals:\n%s", text)
	}

	draft, err := sales.New("draft-1", saleActor(), sales.Draft{
		Type: sales.TypeInvoice, DocumentDate: saleDate(2026, 11, 22),
		Customer: saleCustomer(),
		Lines: []sales.Line{
			{Number: 1, Description: "Incomplete synthetic line"},
			completeSaleLine(2, "Complete synthetic line", money.THB(12345)),
		},
	}, saleDate(2026, 11, 22))
	if err != nil {
		t.Fatal(err)
	}
	draft.Issuer = saleIssuer()
	data, err = renderer.RenderSales(draft, false)
	if err != nil {
		t.Fatal(err)
	}
	text := inspectPDF(t, data).text
	for _, expected := range []string{"DRAFT", "DRAFT-draft-1", "132.09", "Incomplete synthetic line", "Complete synthetic line"} {
		if !strings.Contains(text, expected) {
			t.Errorf("partial draft missing %q:\n%s", expected, text)
		}
	}
}

func TestSalesRendererMultipageWrappingAndPaymentLayout(t *testing.T) {
	issued := longMultipageSale(t)
	issued.InternalNotes = "do not print this internal note"
	data, err := pdf.NewRenderer().RenderSales(issued, false)
	if err != nil {
		t.Fatal(err)
	}
	inspection := inspectPDF(t, data)
	if inspection.pages < 2 {
		t.Fatalf("long sales document has %d page", inspection.pages)
	}
	if got := strings.Count(inspection.text, "Description"); got < 2 || got > inspection.pages {
		t.Errorf("table headers = %d, pages = %d; headers must repeat on table pages", got, inspection.pages)
	}
	if got := strings.Count(inspection.text, "Amount in words"); got != 1 {
		t.Errorf("amount-in-words count = %d", got)
	}
	for _, expected := range []string{"Authorized signature", "Company stamp", "LongUnbrokenEnglishAnd", "รายละเอียดบริการ"} {
		if !strings.Contains(inspection.text, expected) {
			t.Errorf("missing %q", expected)
		}
	}
	if strings.Contains(inspection.text, issued.InternalNotes) {
		t.Fatal("internal notes leaked")
	}
	assertTextWithinPage(t, inspection.bbox)
	assertNoWordOverlap(t, inspection.bbox)
}

func TestSalesRendererRejectsInvalidTypeAndMissingSnapshots(t *testing.T) {
	if _, err := pdf.NewRenderer().RenderSales(sales.Document{Type: sales.Type("unknown")}, false); err == nil {
		t.Fatal("unknown document type rendered")
	}
	document := issuedSale(t, sales.TypeInvoice)
	document.LineTotalSnapshots = nil
	if _, err := pdf.NewRenderer().RenderSales(document, false); err == nil {
		t.Fatal("issued document with missing line snapshots rendered")
	}
	receipt := issuedReceipt(t, issuedSale(t, sales.TypeInvoice))
	receipt.ReceiptBalance = nil
	if _, err := pdf.NewRenderer().RenderSales(receipt, false); err == nil {
		t.Fatal("issued receipt with missing balance snapshot rendered")
	}
}

func longMultipageSale(t *testing.T) sales.Document {
	t.Helper()
	draft := saleDraft(t, sales.TypeInvoice)
	draft.Lines = nil
	for i := 1; i <= 42; i++ {
		line := completeSaleLine(i, "Synthetic service "+strconv.Itoa(i)+"\nรายละเอียดบริการ "+strings.Repeat("LongUnbrokenEnglishAndไทย", 2), money.THB(int64(10000+i)))
		draft.Lines = append(draft.Lines, line)
	}
	draft.Customer.LegalName = "บริษัท " + strings.Repeat("ลูกค้าสมมุติชื่อยาว", 5) + " จำกัด / " + strings.Repeat("SyntheticLongCustomerName", 3)
	draft.Customer.Address = "99 ถนนสมมุติ\nแขวงทดสอบ เขตตัวอย่าง กรุงเทพฯ " + strings.Repeat("AddressWithoutBreaks", 4)
	draft.Issuer.LegalName = "Example Synthetic Issuer / " + strings.Repeat("ผู้ออกเอกสารสมมุติชื่อยาว", 4)
	draft.Issuer.IncludeSignature = true
	draft.Issuer.IncludeStamp = true
	if err := draft.Issue(saleActor(), 1, "INV-LONG-1", draft.Issuer, saleDate(2026, 11, 22)); err != nil {
		t.Fatal(err)
	}
	return draft
}

func saleActor() party.Actor {
	return party.Actor{UserID: "synthetic-preparer", CompanyID: "company-synthetic", Role: party.RoleOwner}
}

func saleDate(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func saleIssuer() sales.IssuerSnapshot {
	return sales.IssuerSnapshot{LegalName: "Example Synthetic Issuer Co., Ltd.", Address: "100 Synthetic Road\nSample District 10000", TaxID: "0105555000101", Branch: "00000", Language: "en", ContactEmail: "issuer@example.test", Website: "issuer.example.test"}
}

func saleCustomer() sales.Customer {
	return sales.Customer{CustomerID: "customer-synthetic", LegalName: "Example Synthetic Customer / บริษัท ลูกค้าสมมุติ จำกัด", Address: "200 Sample Avenue\nTest Town 20000", TaxID: "0105555000102", Branch: "00000", Email: "customer@example.test", Phone: "020000000"}
}

func completeSaleLine(number int, description string, unitPrice money.Money) sales.Line {
	return sales.Line{Number: number, Description: description, Quantity: mustDecimal("1"), Unit: "job", UnitPrice: unitPrice, UnitPriceSet: true, VATTreatment: tax.VATExcluded, VATRate: 700, VATRateSet: true}
}

func saleDraft(t *testing.T, documentType sales.Type) sales.Document {
	t.Helper()
	if documentType != sales.TypeInvoice && documentType != sales.TypeQuotation {
		t.Fatalf("unsupported base draft type %s", documentType)
	}
	document, err := sales.New("sale-"+string(documentType), saleActor(), sales.Draft{
		Type: documentType, Customer: saleCustomer(), DocumentDate: saleDate(2026, 11, 1), DueDate: saleDate(2026, 11, 30),
		ProjectID: "synthetic-project", Reference: "SYNTH-REF", WithholdingRate: 300,
		Lines: []sales.Line{completeSaleLine(1, "Synthetic consulting service\nรายละเอียดการให้คำปรึกษา", money.THB(12345))},
	}, saleDate(2026, 10, 30))
	if err != nil {
		t.Fatal(err)
	}
	document.Issuer = saleIssuer()
	return document
}

func issuedSale(t *testing.T, documentType sales.Type) sales.Document {
	t.Helper()
	document := saleDraft(t, documentType)
	number := "INV-2026-0001"
	if documentType == sales.TypeQuotation {
		number = "QT-2026-0001"
	}
	if err := document.Issue(saleActor(), 1, number, saleIssuer(), saleDate(2026, 11, 1)); err != nil {
		t.Fatal(err)
	}
	return document
}

func issuedReceipt(t *testing.T, invoice sales.Document) sales.Document {
	t.Helper()
	document, err := sales.NewReceipt("receipt-1", saleActor(), sales.ReceiptDraft{SourceInvoiceID: invoice.ID, AllocationIDs: []string{"allocation-1"}, DocumentDate: saleDate(2026, 11, 20), Reference: "RECEIPT-REF"}, invoice, []sales.PaymentSnapshot{{
		AllocationID: "allocation-1", PaymentID: "payment-1", PaymentDate: saleDate(2026, 11, 20), Method: "bank_transfer", PaymentAccountID: "account-synthetic",
		PaymentReference: "PAY-REF-1", Cash: money.THB(5000), ConfirmedWithholding: money.THB(300), WithholdingReference: "WHT-REF-1",
	}}, saleDate(2026, 11, 20))
	if err != nil {
		t.Fatal(err)
	}
	balance := sales.ReceiptBalanceSnapshot{OutstandingCash: money.THB(5839), OutstandingWithholding: money.THB(70)}
	if err := document.IssueReceipt(saleActor(), 1, "REC-2026-0001", saleIssuer(), balance, saleDate(2026, 11, 20)); err != nil {
		t.Fatal(err)
	}
	return document
}

func issuedTaxInvoice(t *testing.T, invoice sales.Document) sales.Document {
	t.Helper()
	document, err := sales.NewTaxInvoice("tax-invoice-1", saleActor(), sales.TaxInvoiceDraft{SourceInvoiceID: invoice.ID, DocumentDate: saleDate(2026, 11, 21), TaxDate: saleDate(2026, 11, 21), Reference: "TAX-REF"}, invoice, saleDate(2026, 11, 21))
	if err != nil {
		t.Fatal(err)
	}
	if err := document.Issue(saleActor(), 1, "TAX-2026-0001", saleIssuer(), saleDate(2026, 11, 21)); err != nil {
		t.Fatal(err)
	}
	return document
}

func issuedAdjustment(t *testing.T, invoice sales.Document, documentType sales.Type) sales.Document {
	t.Helper()
	line := completeSaleLine(1, "Synthetic adjustment difference", money.THB(1000))
	document, err := sales.NewAdjustment("adjustment-"+string(documentType), saleActor(), sales.AdjustmentDraft{
		Type: documentType, SourceDocumentID: invoice.ID, DocumentDate: saleDate(2026, 11, 22), TaxDate: saleDate(2026, 11, 22), Reason: "Price correction",
		Lines: []sales.AdjustmentLineDraft{{SourceLineNumber: 1, Line: line}},
	}, invoice, saleDate(2026, 11, 22))
	if err != nil {
		t.Fatal(err)
	}
	number := "CN-2026-0001"
	if documentType == sales.TypeDebitNote {
		number = "DN-2026-0001"
	}
	if err := document.Issue(saleActor(), 1, number, saleIssuer(), saleDate(2026, 11, 22)); err != nil {
		t.Fatal(err)
	}
	return document
}
