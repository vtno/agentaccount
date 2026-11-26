package sales_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/sales"
	"agentaccount/tax"
)

func adjustmentLine(t *testing.T, amount money.Money) sales.Line {
	t.Helper()
	quantity, err := money.ParseDecimal("1")
	if err != nil {
		t.Fatal(err)
	}
	return sales.Line{Number: 1, Description: "Adjustment service", Quantity: quantity, Unit: "job", UnitPrice: amount, UnitPriceSet: true, VATTreatment: tax.VATExcluded, VATRate: 700, VATRateSet: true}
}

func validAdjustmentDraft(t *testing.T, documentType sales.Type, source sales.Document) sales.AdjustmentDraft {
	t.Helper()
	return sales.AdjustmentDraft{
		Type: documentType, SourceDocumentID: source.ID, DocumentDate: time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC),
		TaxDate: time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC), Reference: "ADJ-REF", Reason: "Returned service",
		Lines: []sales.AdjustmentLineDraft{{SourceLineNumber: 1, Line: adjustmentLine(t, money.THB(2000))}},
	}
}

func TestCreditNoteCalculatesPositiveDifferenceAndSignedImpact(t *testing.T) {
	actor := party.Actor{UserID: "owner", CompanyID: "company-1", Role: party.RoleOwner}
	source := issuedFiscalSource(t, actor)
	before := source.Clone()
	credit, err := sales.NewAdjustment("credit-1", actor, validAdjustmentDraft(t, sales.TypeCreditNote, source), source, time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	original, revised, difference, err := credit.AdjustmentTotals()
	if err != nil {
		t.Fatal(err)
	}
	wantDifference := sales.Totals{Subtotal: money.THB(2000), TaxableBase: money.THB(2000), VAT: money.THB(140), Gross: money.THB(2140), Net: money.THB(2140)}
	wantRevised := sales.Totals{Subtotal: money.THB(8000), TaxableBase: money.THB(8000), VAT: money.THB(560), Gross: money.THB(8560), Net: money.THB(8560)}
	if original != source.TotalSnapshot || revised != wantRevised || difference != wantDifference {
		t.Fatalf("adjustment totals original=%+v revised=%+v difference=%+v", original, revised, difference)
	}
	if credit.SourceDocumentID != source.ID || credit.SourceDocumentType != sales.TypeInvoice || credit.SourceDocumentNumber != source.Number ||
		credit.AdjustmentReason != "Returned service" || len(credit.AdjustmentLines) != 1 ||
		credit.AdjustmentLines[0].OriginalTotals != source.LineTotalSnapshots[0] || credit.AdjustmentLines[0].RevisedTotals.Gross != money.THB(8560) {
		t.Fatalf("credit source snapshots = %+v", credit)
	}
	signed, err := credit.SignedAdjustmentTotals()
	if err != nil || signed.Gross != money.THB(-2140) || signed.VAT != money.THB(-140) {
		t.Fatalf("signed credit = %+v, %v", signed, err)
	}
	if credit.Lines[0].UnitPrice < 0 || credit.Lines[0].Discount < 0 {
		t.Fatalf("credit uses negative entry lines: %+v", credit.Lines)
	}
	if err := credit.Issue(actor, 1, "CN-202611-0001", sales.IssuerSnapshot{LegalName: "Issuer", Address: "Address", TaxID: "0105550000000", Branch: "00000", Language: "th"}, time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if credit.TotalSnapshot != wantDifference || credit.AdjustmentRevisedTotals != wantRevised || credit.LineTotalSnapshots[0].Gross != money.THB(2140) {
		t.Fatalf("issued credit snapshots = %+v", credit)
	}
	if !reflect.DeepEqual(source, before) {
		t.Fatalf("credit mutated source: before=%+v after=%+v", before, source)
	}
	if err := credit.Void(actor, 2, "Incorrect adjustment", time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if credit.TotalSnapshot != wantDifference || credit.AdjustmentRevisedTotals != wantRevised || credit.Status != sales.StatusVoid {
		t.Fatalf("void changed adjustment snapshots = %+v", credit)
	}
}

func TestDebitNoteAddsExistingAndNewLines(t *testing.T) {
	actor := party.Actor{UserID: "owner", CompanyID: "company-1", Role: party.RoleOwner}
	source := issuedFiscalSource(t, actor)
	input := validAdjustmentDraft(t, sales.TypeDebitNote, source)
	input.Lines = append(input.Lines, sales.AdjustmentLineDraft{Line: func() sales.Line {
		line := adjustmentLine(t, money.THB(5000))
		line.Number = 2
		line.Description = "Additional consulting"
		return line
	}()})
	debit, err := sales.NewAdjustment("debit-1", actor, input, source, time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	_, revised, difference, err := debit.AdjustmentTotals()
	if err != nil {
		t.Fatal(err)
	}
	if difference.Subtotal != money.THB(7000) || difference.VAT != money.THB(490) || difference.Gross != money.THB(7490) ||
		revised.Subtotal != money.THB(17000) || revised.Gross != money.THB(18190) || debit.AdjustmentLines[1].OriginalTotals.Gross != 0 {
		t.Fatalf("debit totals revised=%+v difference=%+v lines=%+v", revised, difference, debit.AdjustmentLines)
	}
	signed, err := debit.SignedAdjustmentTotals()
	if err != nil || signed.Gross != money.THB(7490) {
		t.Fatalf("signed debit = %+v, %v", signed, err)
	}
}

func TestAdjustmentRejectsInvalidSourcesAndLines(t *testing.T) {
	actor := party.Actor{UserID: "owner", CompanyID: "company-1", Role: party.RoleOwner}
	source := issuedFiscalSource(t, actor)
	tests := map[string]func() (sales.Document, sales.Document){
		"foreign company": func() (sales.Document, sales.Document) {
			candidate := source.Clone()
			candidate.CompanyID = "company-2"
			return candidate, source
		},
		"draft": func() (sales.Document, sales.Document) {
			candidate := source.Clone()
			candidate.Status = sales.StatusDraft
			return candidate, source
		},
		"receipt": func() (sales.Document, sales.Document) {
			candidate := source.Clone()
			candidate.Type = sales.TypeReceipt
			return candidate, source
		},
		"adjustment": func() (sales.Document, sales.Document) {
			candidate := source.Clone()
			candidate.Type = sales.TypeCreditNote
			return candidate, source
		},
		"mismatched link": func() (sales.Document, sales.Document) {
			return source, source
		},
	}
	for name, arrange := range tests {
		t.Run(name, func(t *testing.T) {
			candidate, linked := arrange()
			input := validAdjustmentDraft(t, sales.TypeCreditNote, linked)
			if name == "mismatched link" {
				input.SourceDocumentID = "other-invoice"
			}
			if _, err := sales.NewAdjustment("invalid-"+name, actor, input, candidate, time.Now()); !errors.Is(err, sales.ErrInvalid) {
				t.Fatalf("invalid source = %v", err)
			}
		})
	}
	approver := actor
	approver.Role = party.RoleApprover
	if _, err := sales.NewAdjustment("credit-denied", approver, validAdjustmentDraft(t, sales.TypeCreditNote, source), source, time.Now()); !errors.Is(err, sales.ErrPermission) {
		t.Fatalf("approver create = %v", err)
	}
	unmapped := validAdjustmentDraft(t, sales.TypeCreditNote, source)
	unmapped.Lines[0].SourceLineNumber = 0
	if _, err := sales.NewAdjustment("credit-unmapped", actor, unmapped, source, time.Now()); !errors.Is(err, sales.ErrInvalid) {
		t.Fatalf("unmapped credit = %v", err)
	}
	excess := validAdjustmentDraft(t, sales.TypeCreditNote, source)
	excess.Lines[0].Line = adjustmentLine(t, money.THB(10001))
	if _, err := sales.NewAdjustment("credit-excess", actor, excess, source, time.Now()); !errors.Is(err, sales.ErrInvalid) {
		t.Fatalf("excess credit = %v", err)
	}
	negative := validAdjustmentDraft(t, sales.TypeCreditNote, source)
	negative.Lines[0].Line.UnitPrice = money.THB(-1)
	if _, err := sales.NewAdjustment("credit-negative", actor, negative, source, time.Now()); !errors.Is(err, sales.ErrInvalid) {
		t.Fatalf("negative credit line = %v", err)
	}
	duplicate := validAdjustmentDraft(t, sales.TypeDebitNote, source)
	second := adjustmentLine(t, money.THB(1000))
	second.Number = 2
	duplicate.Lines = append(duplicate.Lines, sales.AdjustmentLineDraft{SourceLineNumber: 1, Line: second})
	if _, err := sales.NewAdjustment("debit-duplicate", actor, duplicate, source, time.Now()); !errors.Is(err, sales.ErrInvalid) {
		t.Fatalf("duplicate source line = %v", err)
	}
}

func TestAdjustmentAcceptsIssuedTaxInvoiceAndValidatesFrozenSource(t *testing.T) {
	actor := party.Actor{UserID: "owner", CompanyID: "company-1", Role: party.RoleOwner}
	source := issuedFiscalSource(t, actor)
	source.Type = sales.TypeTaxInvoice
	source.SourceInvoiceID = "invoice-1"
	input := validAdjustmentDraft(t, sales.TypeDebitNote, source)
	debit, err := sales.NewAdjustment("debit-tax-source", actor, input, source, time.Now())
	if err != nil || debit.SourceDocumentType != sales.TypeTaxInvoice {
		t.Fatalf("tax invoice adjustment = %+v, %v", debit, err)
	}
	changed := source.Clone()
	changed.Customer.LegalName = "Changed Customer"
	if err := debit.ValidateAdjustmentSource(changed); !errors.Is(err, sales.ErrInvalid) {
		t.Fatalf("changed source snapshot = %v", err)
	}
	changed = source.Clone()
	changed.Status = sales.StatusVoid
	if err := debit.ValidateAdjustmentSource(changed); !errors.Is(err, sales.ErrInvalid) {
		t.Fatalf("void source = %v", err)
	}
}

func TestAdjustmentDateIsIndependentOfSourceDueDate(t *testing.T) {
	actor := party.Actor{UserID: "owner", CompanyID: "company-1", Role: party.RoleOwner}
	source := issuedFiscalSource(t, actor)
	source.DueDate = time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	input := validAdjustmentDraft(t, sales.TypeCreditNote, source)
	input.DocumentDate = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	input.TaxDate = input.DocumentDate
	credit, err := sales.NewAdjustment("credit-after-due-date", actor, input, source, time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if !credit.DocumentDate.Equal(input.DocumentDate) || !credit.DueDate.IsZero() {
		t.Fatalf("adjustment dates = document %s, due %s", credit.DocumentDate, credit.DueDate)
	}
	if err := credit.Issue(actor, 1, "CN-202612-0001", sales.IssuerSnapshot{LegalName: "Issuer", Address: "Address", TaxID: "0105550000000", Branch: "00000", Language: "en"}, time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
}
