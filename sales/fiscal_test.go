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

func issuedFiscalSource(t *testing.T, actor party.Actor) sales.Document {
	t.Helper()
	quantity, err := money.ParseDecimal("1")
	if err != nil {
		t.Fatal(err)
	}
	record, err := sales.New("invoice-1", actor, sales.Draft{
		Type: sales.TypeInvoice, DocumentDate: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC),
		Customer: sales.Customer{CustomerID: "customer-1", LegalName: "Customer"},
		Lines:    []sales.Line{{Number: 1, Description: "Service", Quantity: quantity, Unit: "job", UnitPrice: money.THB(10000), UnitPriceSet: true, VATTreatment: tax.VATExcluded, VATRate: 700, VATRateSet: true}},
	}, time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if err := record.Issue(actor, 1, "INV-1", sales.IssuerSnapshot{LegalName: "Issuer", Address: "Address", TaxID: "0105550000000", Branch: "00000", Language: "en"}, time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	return record
}

func TestReceiptCopiesInvoiceAndExactAllocationSnapshots(t *testing.T) {
	actor := party.Actor{UserID: "owner", CompanyID: "company-1", Role: party.RoleOwner}
	source := issuedFiscalSource(t, actor)
	payments := []sales.PaymentSnapshot{{AllocationID: "allocation-1", PaymentID: "payment-1", PaymentDate: time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC), Method: "bank_transfer", PaymentReference: "transfer-1", Cash: money.THB(10000), ConfirmedWithholding: money.THB(700), WithholdingReference: "withholding-1"}}
	receipt, err := sales.NewReceipt("receipt-1", actor, sales.ReceiptDraft{SourceInvoiceID: source.ID, AllocationIDs: []string{"allocation-1"}, DocumentDate: time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)}, source, payments, time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if receipt.SourceInvoiceNumber != "INV-1" || receipt.ReceivedCash() != money.THB(10000) || receipt.ReceivedWithholding() != money.THB(700) || receipt.TotalSnapshot.Gross != 0 {
		t.Fatalf("receipt = %+v", receipt)
	}
	issuer := sales.IssuerSnapshot{LegalName: "Issuer", Address: "Address", TaxID: "0105550000000", Branch: "00000", Language: "en"}
	if err := receipt.Issue(actor, 1, "REC-1", issuer, time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC)); !errors.Is(err, sales.ErrInvalid) {
		t.Fatalf("receipt issue without balance snapshot = %v", err)
	}
	balance := sales.ReceiptBalanceSnapshot{OutstandingCash: money.THB(1), OutstandingWithholding: money.THB(2)}
	if err := receipt.IssueReceipt(actor, 1, "REC-1", issuer, balance, time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	total, err := receipt.ReceiptBalance.OutstandingTotal()
	if err != nil || total != money.THB(3) || *receipt.ReceiptBalance != balance {
		t.Fatalf("receipt balance = %+v, total %v, %v", receipt.ReceiptBalance, total, err)
	}
	clone := receipt.Clone()
	clone.ReceiptBalance.OutstandingCash = money.THB(99)
	if receipt.ReceiptBalance.OutstandingCash != money.THB(1) {
		t.Fatal("receipt balance snapshot was not cloned")
	}
	approver := actor
	approver.Role = party.RoleApprover
	if _, err := sales.NewReceipt("receipt-approver", approver, sales.ReceiptDraft{SourceInvoiceID: source.ID, AllocationIDs: []string{"allocation-1"}, DocumentDate: time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)}, source, payments, time.Now()); !errors.Is(err, sales.ErrPermission) {
		t.Fatalf("approver receipt = %v", err)
	}
	if _, err := sales.NewReceipt("receipt-2", actor, sales.ReceiptDraft{SourceInvoiceID: source.ID, AllocationIDs: []string{"invented"}, DocumentDate: time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)}, source, payments, time.Now()); !errors.Is(err, sales.ErrInvalid) {
		t.Fatalf("invented allocation = %v", err)
	}
}

func TestTaxInvoiceRequiresApproverAndExplicitTaxDate(t *testing.T) {
	owner := party.Actor{UserID: "owner", CompanyID: "company-1", Role: party.RoleOwner}
	source := issuedFiscalSource(t, owner)
	input := sales.TaxInvoiceDraft{SourceInvoiceID: source.ID, DocumentDate: time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC), TaxDate: time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)}
	preparer := party.Actor{UserID: "preparer", CompanyID: owner.CompanyID, Role: party.RolePreparer}
	if _, err := sales.NewTaxInvoice("tax-1", preparer, input, source, time.Now()); !errors.Is(err, sales.ErrPermission) {
		t.Fatalf("preparer tax timing = %v", err)
	}
	accountant := party.Actor{UserID: "accountant", CompanyID: owner.CompanyID, Role: party.RoleApprover}
	record, err := sales.NewTaxInvoice("tax-1", accountant, input, source, time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC))
	if err != nil || record.TaxTimingApprovedBy != accountant.UserID || record.TaxDate != input.TaxDate || record.SourceInvoiceIssuedAt != source.IssuedAt {
		t.Fatalf("tax invoice = %+v, %v", record, err)
	}
	withoutDate := input
	withoutDate.TaxDate = time.Time{}
	if _, err := sales.NewTaxInvoice("tax-2", accountant, withoutDate, source, time.Now()); !errors.Is(err, sales.ErrInvalid) {
		t.Fatalf("missing tax date = %v", err)
	}
}

func TestFiscalDocumentsAfterSourceDueDate(t *testing.T) {
	owner := party.Actor{UserID: "owner", CompanyID: "company-1", Role: party.RoleOwner}
	source := issuedFiscalSource(t, owner)
	source.DocumentDate = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	source.DueDate = time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	afterDueDate := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	issuer := sales.IssuerSnapshot{LegalName: "Issuer", Address: "Address", TaxID: "0105550000000", Branch: "00000", Language: "en"}

	payments := []sales.PaymentSnapshot{{
		AllocationID: "allocation-overdue", PaymentID: "payment-overdue", PaymentDate: afterDueDate,
		Method: "bank_transfer", PaymentReference: "transfer-overdue", Cash: money.THB(10700),
	}}
	receipt, err := sales.NewReceipt("receipt-overdue", owner, sales.ReceiptDraft{
		SourceInvoiceID: source.ID, AllocationIDs: []string{"allocation-overdue"}, DocumentDate: afterDueDate,
	}, source, payments, now)
	if err != nil {
		t.Fatalf("NewReceipt after source due date = %v", err)
	}
	if !receipt.DocumentDate.Equal(afterDueDate) || !receipt.DueDate.IsZero() {
		t.Fatalf("receipt dates = document %s, due %s", receipt.DocumentDate, receipt.DueDate)
	}
	if err := receipt.IssueReceipt(owner, 1, "REC-OVERDUE-1", issuer, sales.ReceiptBalanceSnapshot{}, now.Add(time.Hour)); err != nil {
		t.Fatalf("IssueReceipt after source due date = %v", err)
	}
	if receipt.Status != sales.StatusIssued || !receipt.DueDate.IsZero() {
		t.Fatalf("issued receipt = status %s, due %s", receipt.Status, receipt.DueDate)
	}

	accountant := party.Actor{UserID: "accountant", CompanyID: owner.CompanyID, Role: party.RoleApprover}
	taxInvoice, err := sales.NewTaxInvoice("tax-overdue", accountant, sales.TaxInvoiceDraft{
		SourceInvoiceID: source.ID, DocumentDate: afterDueDate, TaxDate: afterDueDate,
	}, source, now)
	if err != nil {
		t.Fatalf("NewTaxInvoice after source due date = %v", err)
	}
	if !taxInvoice.DocumentDate.Equal(afterDueDate) || !taxInvoice.TaxDate.Equal(afterDueDate) || !taxInvoice.DueDate.IsZero() {
		t.Fatalf("tax invoice dates = document %s, tax %s, due %s", taxInvoice.DocumentDate, taxInvoice.TaxDate, taxInvoice.DueDate)
	}
	if err := taxInvoice.Issue(owner, 1, "TAX-OVERDUE-1", issuer, now.Add(time.Hour)); err != nil {
		t.Fatalf("Issue tax invoice after source due date = %v", err)
	}
	if taxInvoice.Status != sales.StatusIssued || !taxInvoice.DueDate.IsZero() {
		t.Fatalf("issued tax invoice = status %s, due %s", taxInvoice.Status, taxInvoice.DueDate)
	}
}
