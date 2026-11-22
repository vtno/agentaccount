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

func TestQuotationSentDecisionAndConversionTransitions(t *testing.T) {
	actor := party.Actor{UserID: "owner", CompanyID: "company-1", Role: party.RoleOwner}
	now := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)
	quantity, err := money.ParseDecimal("1")
	if err != nil {
		t.Fatal(err)
	}
	record, err := sales.New("quote-1", actor, sales.Draft{
		Type: sales.TypeQuotation, DocumentDate: now,
		Customer: sales.Customer{CustomerID: "customer-1", LegalName: "Customer"},
		Lines:    []sales.Line{{Number: 1, Description: "Service", Quantity: quantity, Unit: "job", UnitPrice: money.THB(10000), UnitPriceSet: true, VATTreatment: tax.VATExcluded, VATRate: tax.Rate(700), VATRateSet: true}},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	issuer := sales.IssuerSnapshot{LegalName: "Issuer", Address: "Address", TaxID: "0105550000000", Branch: "00000", Language: "en"}
	if err := record.Issue(actor, 1, "QT-1", issuer, now); err != nil {
		t.Fatal(err)
	}
	if record.Status != sales.StatusSent {
		t.Fatalf("quotation issue status = %q, want sent", record.Status)
	}
	if _, err := sales.NewInvoiceFromQuotation("invoice-sent", actor, record, now); !errors.Is(err, sales.ErrInvalidTransition) {
		t.Fatalf("sent conversion = %v", err)
	}
	if err := record.Accept(actor, 2, now); err != nil {
		t.Fatal(err)
	}
	invoice, err := sales.NewInvoiceFromQuotation("invoice-1", actor, record, now)
	if err != nil || invoice.SourceQuotationID != record.ID || invoice.Status != sales.StatusDraft || invoice.TotalSnapshot.Gross != 0 {
		t.Fatalf("converted invoice = %+v, %v", invoice, err)
	}
	if err := record.Accept(actor, 3, now); !errors.Is(err, sales.ErrInvalidTransition) {
		t.Fatalf("second accept = %v", err)
	}
	if err := record.Reject(actor, 3, "Late decision", now); !errors.Is(err, sales.ErrInvalidTransition) {
		t.Fatalf("accepted quotation reject = %v", err)
	}
	if err := record.Void(actor, 3, "Cancelled", now); !errors.Is(err, sales.ErrInvalidTransition) {
		t.Fatalf("accepted quotation void = %v", err)
	}
}

func TestSentQuotationRejectAndVoid(t *testing.T) {
	actor := party.Actor{UserID: "owner", CompanyID: "company-1", Role: party.RoleOwner}
	base := sales.Document{ID: "quote-1", CompanyID: actor.CompanyID, Type: sales.TypeQuotation, Version: 2, Status: sales.StatusSent}
	rejected := base.Clone()
	if err := rejected.Reject(actor, 2, " Declined ", time.Now()); err != nil || rejected.Status != sales.StatusRejected || rejected.RejectionReason != "Declined" {
		t.Fatalf("rejected = %+v, %v", rejected, err)
	}
	voided := base.Clone()
	if err := voided.Void(actor, 2, "Cancelled", time.Now()); err != nil || voided.Status != sales.StatusVoid {
		t.Fatalf("voided = %+v, %v", voided, err)
	}
}
