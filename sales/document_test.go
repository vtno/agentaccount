package sales_test

import (
	"errors"
	"testing"
	"time"

	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/sales"
	"agentaccount/tax"
)

func TestDocumentDraftTotalsAndEdit(t *testing.T) {
	actor := party.Actor{UserID: "preparer", CompanyID: "company-1", Role: party.RolePreparer}
	quantity, err := money.ParseDecimal("2")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 22, 12, 30, 0, 0, time.FixedZone("ICT", 7*60*60))
	record, err := sales.New("sale-1", actor, sales.Draft{
		Type: sales.TypeInvoice, DocumentDate: now, DueDate: now.AddDate(0, 0, 30),
		Customer:  sales.Customer{CustomerID: " customer-1 ", LegalName: " บริษัท ตัวอย่าง จำกัด ", Email: " buyer@example.test "},
		ProjectID: " project-1 ", Reference: " ref-1 ", Remarks: "Visible remark", InternalNotes: "Private note",
		WithholdingRate: tax.Rate(300),
		Lines: []sales.Line{{
			Number: 1, Description: "Consulting", Quantity: quantity, Unit: "job",
			UnitPrice: money.THB(100000), UnitPriceSet: true, Discount: money.THB(10000),
			VATTreatment: tax.VATExcluded, VATRate: tax.Rate(700), VATRateSet: true,
		}},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if record.Version != 1 || record.Status != sales.StatusDraft || record.Customer.CustomerID != "customer-1" ||
		record.Customer.LegalName != "บริษัท ตัวอย่าง จำกัด" || record.DocumentDate.Location() != time.UTC || record.RoundingPolicy == "" {
		t.Fatalf("unexpected draft: %+v", record)
	}
	totals, err := record.Totals()
	if err != nil {
		t.Fatal(err)
	}
	if totals.Subtotal != money.THB(200000) || totals.Discount != money.THB(10000) || totals.TaxableBase != money.THB(190000) ||
		totals.VAT != money.THB(13300) || totals.Gross != money.THB(203300) || totals.Withholding != money.THB(5700) || totals.Net != money.THB(197600) {
		t.Fatalf("unexpected totals: %+v", totals)
	}
	if err := record.Edit(actor, 1, sales.Draft{Type: sales.TypeQuotation, Reference: "updated"}, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if record.Type != sales.TypeInvoice || record.Version != 2 || len(record.Lines) != 0 || !record.UpdatedAt.After(record.CreatedAt) {
		t.Fatalf("unexpected edited draft: %+v", record)
	}
	if err := record.Edit(actor, 1, sales.Draft{}, now); !errors.Is(err, sales.ErrStaleVersion) {
		t.Fatalf("stale edit = %v", err)
	}
}

func TestDocumentValidationAndAuthorization(t *testing.T) {
	actor := party.Actor{UserID: "preparer", CompanyID: "company-1", Role: party.RolePreparer}
	if _, err := sales.New("sale-1", party.Actor{}, sales.Draft{}, time.Now()); !errors.Is(err, sales.ErrPermission) {
		t.Fatalf("anonymous create = %v", err)
	}
	if _, err := sales.New("sale-1", actor, sales.Draft{Type: "receipt"}, time.Now()); !errors.Is(err, sales.ErrInvalid) {
		t.Fatalf("invalid type = %v", err)
	}
	date := time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)
	if _, err := sales.New("sale-1", actor, sales.Draft{Type: sales.TypeInvoice, DocumentDate: date, DueDate: date.AddDate(0, 0, -1)}, time.Now()); !errors.Is(err, sales.ErrInvalid) {
		t.Fatalf("invalid due date = %v", err)
	}
	record, err := sales.New("sale-1", actor, sales.Draft{Type: sales.TypeQuotation}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	other := party.Actor{UserID: "preparer", CompanyID: "company-2", Role: party.RolePreparer}
	if err := record.Edit(other, 1, sales.Draft{}, time.Now()); !errors.Is(err, sales.ErrPermission) {
		t.Fatalf("cross-company edit = %v", err)
	}
}
