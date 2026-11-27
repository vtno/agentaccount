package sales

import (
	"strings"
	"time"

	"agentaccount/money"
	"agentaccount/party"
)

type ReceiptBalanceSnapshot struct {
	OutstandingCash        money.Money
	OutstandingWithholding money.Money
}

func (s ReceiptBalanceSnapshot) OutstandingTotal() (money.Money, error) {
	return s.OutstandingCash.Add(s.OutstandingWithholding)
}

type PaymentSnapshot struct {
	AllocationID         string
	PaymentID            string
	PaymentDate          time.Time
	Method               string
	PaymentAccountID     string
	PaymentReference     string
	Cash                 money.Money
	ConfirmedWithholding money.Money
	WithholdingReference string
}

func (p PaymentSnapshot) HasRemainingCash() bool {
	return p.Cash > 0
}

func CanCreateFiscal(actor party.Actor, documentType Type) bool {
	switch documentType {
	case TypeReceipt:
		return actor.CanPrepare()
	case TypeTaxInvoice:
		return actor.CanApprove()
	default:
		return false
	}
}

type ReceiptDraft struct {
	SourceInvoiceID string
	AllocationIDs   []string
	DocumentDate    time.Time
	Reference       string
	Remarks         string
}

type TaxInvoiceDraft struct {
	SourceInvoiceID string
	DocumentDate    time.Time
	TaxDate         time.Time
	Reference       string
	Remarks         string
}

func NewReceipt(id string, actor party.Actor, input ReceiptDraft, source Document, payments []PaymentSnapshot, now time.Time) (Document, error) {
	if !CanCreateFiscal(actor, TypeReceipt) {
		return Document{}, ErrPermission
	}
	record, err := newFiscal(id, actor, input.SourceInvoiceID, input.DocumentDate, input.Reference, input.Remarks, source, now)
	if err != nil {
		return Document{}, err
	}
	record.Type = TypeReceipt
	if len(input.AllocationIDs) == 0 || len(input.AllocationIDs) != len(payments) {
		return Document{}, validationError(-1, "payment_allocations", "receipt must reference actual payment allocations")
	}
	selected := make(map[string]bool, len(input.AllocationIDs))
	for _, allocationID := range input.AllocationIDs {
		allocationID = strings.TrimSpace(allocationID)
		if allocationID == "" || selected[allocationID] {
			return Document{}, validationError(-1, "payment_allocations", "allocation IDs must be non-empty and unique")
		}
		selected[allocationID] = true
	}
	record.PaymentSnapshots = append([]PaymentSnapshot(nil), payments...)
	for i, payment := range record.PaymentSnapshots {
		if !selected[payment.AllocationID] || strings.TrimSpace(payment.AllocationID) == "" || strings.TrimSpace(payment.PaymentID) == "" ||
			payment.PaymentDate.IsZero() || strings.TrimSpace(payment.Method) == "" || strings.TrimSpace(payment.PaymentReference) == "" ||
			!payment.HasRemainingCash() || payment.ConfirmedWithholding < 0 || (payment.ConfirmedWithholding > 0 && strings.TrimSpace(payment.WithholdingReference) == "") {
			return Document{}, validationError(i, "payment_allocations", "payment allocation snapshot is invalid")
		}
	}
	return record, nil
}

func NewTaxInvoice(id string, actor party.Actor, input TaxInvoiceDraft, source Document, now time.Time) (Document, error) {
	if !CanCreateFiscal(actor, TypeTaxInvoice) {
		return Document{}, ErrPermission
	}
	if input.TaxDate.IsZero() {
		return Document{}, validationError(-1, "tax_date", "explicit tax date is required")
	}
	record, err := newFiscal(id, actor, input.SourceInvoiceID, input.DocumentDate, input.Reference, input.Remarks, source, now)
	if err != nil {
		return Document{}, err
	}
	record.Type = TypeTaxInvoice
	record.TaxDate = dateOnly(input.TaxDate)
	record.TaxTimingApprovedBy = actor.UserID
	return record, nil
}

func ValidateFiscalSource(actor party.Actor, sourceInvoiceID string, source Document) error {
	if actor.CompanyID != source.CompanyID || source.Type != TypeInvoice || source.Status != StatusIssued || source.ID != strings.TrimSpace(sourceInvoiceID) {
		return validationError(-1, "source_invoice_id", "source must be a same-company issued invoice")
	}
	return nil
}

func newFiscal(id string, actor party.Actor, sourceInvoiceID string, documentDate time.Time, reference, remarks string, source Document, now time.Time) (Document, error) {
	if err := ValidateFiscalSource(actor, sourceInvoiceID, source); err != nil {
		return Document{}, err
	}
	record := Document{
		ID: strings.TrimSpace(id), CompanyID: actor.CompanyID, Version: 1, Status: StatusDraft,
		RoundingPolicy: source.RoundingPolicy, CreatedBy: actor.UserID, CreatedAt: now.UTC(), UpdatedAt: now.UTC(),
	}
	if err := record.apply(Draft{
		Type: TypeInvoice, Customer: source.Customer, DocumentDate: documentDate, DueDate: source.DueDate,
		ProjectID: source.ProjectID, Reference: reference, Remarks: remarks, InternalNotes: source.InternalNotes,
		WithholdingRate: source.WithholdingRate, Lines: source.Lines,
	}); err != nil {
		return Document{}, err
	}
	record.SourceInvoiceID = source.ID
	record.SourceInvoiceNumber = source.Number
	record.SourceInvoiceIssuedAt = source.IssuedAt
	return record, nil
}

func (d Document) ReceivedCash() money.Money {
	var total money.Money
	for _, payment := range d.PaymentSnapshots {
		total += payment.Cash
	}
	return total
}

func (d Document) ReceivedWithholding() money.Money {
	var total money.Money
	for _, payment := range d.PaymentSnapshots {
		total += payment.ConfirmedWithholding
	}
	return total
}
