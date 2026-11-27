package sales

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"agentaccount/document"
	"agentaccount/party"
	"agentaccount/tax"
)

var (
	ErrInvalid           = errors.New("invalid sales document")
	ErrInvalidTransition = errors.New("invalid sales document transition")
	ErrStaleVersion      = errors.New("stale sales document version")
	ErrPermission        = errors.New("sales permission denied")
)

type Type string

const (
	TypeQuotation  Type = "quotation"
	TypeInvoice    Type = "invoice"
	TypeTaxInvoice Type = "tax_invoice"
	TypeReceipt    Type = "receipt"
	TypeCreditNote Type = "credit_note"
	TypeDebitNote  Type = "debit_note"
)

func (t Type) Valid() bool {
	return t == TypeQuotation || t == TypeInvoice || t == TypeTaxInvoice || t == TypeReceipt || t == TypeCreditNote || t == TypeDebitNote
}

type Status string

const (
	StatusDraft    Status = "draft"
	StatusSent     Status = "sent"
	StatusIssued   Status = "issued"
	StatusAccepted Status = "accepted"
	StatusRejected Status = "rejected"
	StatusVoid     Status = "void"
)

func (s Status) Valid() bool {
	switch s {
	case StatusDraft, StatusSent, StatusIssued, StatusAccepted, StatusRejected, StatusVoid:
		return true
	default:
		return false
	}
}

type Action string

const (
	ActionUpdate  Action = "update"
	ActionIssue   Action = "issue"
	ActionAccept  Action = "accept"
	ActionReject  Action = "reject"
	ActionConvert Action = "convert"
	ActionVoid    Action = "void"
)

type IssuerSnapshot struct {
	LegalName        string
	Address          string
	TaxID            string
	Branch           string
	Language         string
	ContactEmail     string
	Website          string
	IncludeSignature bool
	IncludeStamp     bool
	LogoAssetID      string
	SignatureAssetID string
	StampAssetID     string
}

type RelationType string

const (
	RelationConvertedFrom RelationType = "converted_from"
	RelationReferences    RelationType = "references"
	RelationAdjusts       RelationType = "adjusts"
)

type Line = document.Line
type LineTotals = document.LineTotals
type Totals = document.Totals

type Customer struct {
	CustomerID string
	LegalName  string
	TaxID      string
	Branch     string
	Address    string
	Email      string
	Phone      string
}

type Draft struct {
	Type            Type
	Customer        Customer
	DocumentDate    time.Time
	DueDate         time.Time
	ProjectID       string
	Reference       string
	Remarks         string
	InternalNotes   string
	WithholdingRate tax.Rate
	Lines           []Line
}

type Document struct {
	ID                       string
	CompanyID                string
	Type                     Type
	Number                   string
	Version                  uint64
	Status                   Status
	Issuer                   IssuerSnapshot
	Customer                 Customer
	DocumentDate             time.Time
	DueDate                  time.Time
	ProjectID                string
	Reference                string
	Remarks                  string
	InternalNotes            string
	WithholdingRate          tax.Rate
	RoundingPolicy           string
	Lines                    []Line
	TotalSnapshot            Totals
	LineTotalSnapshots       []LineTotals
	Assets                   document.DocumentAssets `json:"-"`
	SourceQuotationID        string
	SourceInvoiceID          string
	SourceInvoiceNumber      string
	SourceInvoiceIssuedAt    time.Time
	SourceDocumentID         string
	SourceDocumentType       Type
	SourceDocumentNumber     string
	SourceDocumentIssuedAt   time.Time
	AdjustmentReason         string
	AdjustmentLines          []AdjustmentLine
	AdjustmentOriginalTotals Totals
	AdjustmentRevisedTotals  Totals
	TaxDate                  time.Time
	TaxTimingApprovedBy      string
	PaymentSnapshots         []PaymentSnapshot
	ReceiptBalance           *ReceiptBalanceSnapshot
	CreatedBy                string
	CreatedAt                time.Time
	UpdatedAt                time.Time
	IssuedBy                 string
	IssuedAt                 time.Time
	AcceptedBy               string
	AcceptedAt               time.Time
	RejectedBy               string
	RejectedAt               time.Time
	RejectionReason          string
	VoidedBy                 string
	VoidedAt                 time.Time
	VoidReason               string
}

func (d Document) Allows(action Action) bool {
	switch action {
	case ActionUpdate:
		return d.Status == StatusDraft && (d.Type == TypeQuotation || d.Type == TypeInvoice)
	case ActionIssue:
		return d.Status == StatusDraft
	case ActionAccept, ActionReject:
		return d.Type == TypeQuotation && d.Status == StatusSent
	case ActionConvert:
		return d.Type == TypeQuotation && d.Status == StatusAccepted
	case ActionVoid:
		return d.Type == TypeQuotation && d.Status == StatusSent || d.Type.Valid() && d.Type != TypeQuotation && d.Status == StatusIssued
	default:
		return false
	}
}

func New(id string, actor party.Actor, input Draft, now time.Time) (Document, error) {
	if !actor.CanPrepare() {
		return Document{}, ErrPermission
	}
	if strings.TrimSpace(id) == "" {
		return Document{}, validationError(-1, "id", "sales document ID is required")
	}
	record := Document{
		ID: strings.TrimSpace(id), CompanyID: actor.CompanyID, Version: 1, Status: StatusDraft,
		RoundingPolicy: tax.RoundingPolicyTHBHalfUpV1,
		CreatedBy:      actor.UserID, CreatedAt: now.UTC(), UpdatedAt: now.UTC(),
	}
	if input.Type != TypeQuotation && input.Type != TypeInvoice {
		return Document{}, validationError(-1, "type", "type must be quotation or invoice")
	}
	if err := record.apply(input); err != nil {
		return Document{}, err
	}
	return record, nil
}

func (d *Document) Edit(actor party.Actor, expectedVersion uint64, input Draft, now time.Time) error {
	if !actor.CanPrepare() || actor.CompanyID != d.CompanyID {
		return ErrPermission
	}
	if expectedVersion == 0 || expectedVersion != d.Version {
		return ErrStaleVersion
	}
	if !d.Allows(ActionUpdate) {
		return ErrInvalidTransition
	}
	candidate := d.Clone()
	input.Type = d.Type
	if err := candidate.apply(input); err != nil {
		return err
	}
	candidate.Version++
	candidate.UpdatedAt = now.UTC()
	*d = candidate
	return nil
}

func (d *Document) apply(input Draft) error {
	candidate := d.Clone()
	candidate.Type = input.Type
	candidate.Customer = Customer{
		CustomerID: strings.TrimSpace(input.Customer.CustomerID), LegalName: strings.TrimSpace(input.Customer.LegalName),
		TaxID: strings.TrimSpace(input.Customer.TaxID), Branch: strings.TrimSpace(input.Customer.Branch),
		Address: strings.TrimSpace(input.Customer.Address), Email: strings.TrimSpace(input.Customer.Email), Phone: strings.TrimSpace(input.Customer.Phone),
	}
	candidate.DocumentDate = dateOnly(input.DocumentDate)
	candidate.DueDate = dateOnly(input.DueDate)
	candidate.ProjectID = strings.TrimSpace(input.ProjectID)
	candidate.Reference = strings.TrimSpace(input.Reference)
	candidate.Remarks = input.Remarks
	candidate.InternalNotes = input.InternalNotes
	candidate.WithholdingRate = input.WithholdingRate
	candidate.Lines = append([]Line(nil), input.Lines...)
	if !candidate.Type.Valid() {
		return validationError(-1, "type", "type must be quotation or invoice")
	}
	if !candidate.DocumentDate.IsZero() && !candidate.DueDate.IsZero() && candidate.DueDate.Before(candidate.DocumentDate) {
		return validationError(-1, "due_date", "due date must not precede document date")
	}
	if candidate.WithholdingRate < 0 || candidate.WithholdingRate > 10000 {
		return validationError(-1, "withholding_rate", "withholding rate must be between 0%% and 100%%")
	}
	for i, line := range candidate.Lines {
		if line.Number != i+1 {
			return validationError(i, "number", "line numbers must be consecutive from 1")
		}
		if err := line.ValidatePartial(); err != nil {
			return salesValidationError(err)
		}
	}
	*d = candidate
	return nil
}

func (d *Document) Issue(actor party.Actor, expectedVersion uint64, number string, issuer IssuerSnapshot, now time.Time) error {
	return d.issue(actor, expectedVersion, number, issuer, nil, now)
}

func (d *Document) IssueReceipt(actor party.Actor, expectedVersion uint64, number string, issuer IssuerSnapshot, balance ReceiptBalanceSnapshot, now time.Time) error {
	return d.issue(actor, expectedVersion, number, issuer, &balance, now)
}

func (d *Document) issue(actor party.Actor, expectedVersion uint64, number string, issuer IssuerSnapshot, receiptBalance *ReceiptBalanceSnapshot, now time.Time) error {
	if !actor.CanPrepare() || actor.CompanyID != d.CompanyID {
		return ErrPermission
	}
	if err := d.checkVersion(expectedVersion); err != nil {
		return err
	}
	if !d.Allows(ActionIssue) {
		return ErrInvalidTransition
	}
	number = strings.TrimSpace(number)
	if number == "" {
		return validationError(-1, "number", "document number is required")
	}
	candidate := d.Clone()
	candidate.Issuer = IssuerSnapshot{
		LegalName: strings.TrimSpace(issuer.LegalName), Address: strings.TrimSpace(issuer.Address),
		TaxID: strings.TrimSpace(issuer.TaxID), Branch: strings.TrimSpace(issuer.Branch), Language: strings.TrimSpace(issuer.Language),
		ContactEmail: strings.TrimSpace(issuer.ContactEmail), Website: strings.TrimSpace(issuer.Website),
		IncludeSignature: issuer.IncludeSignature, IncludeStamp: issuer.IncludeStamp,
		LogoAssetID: issuer.LogoAssetID, SignatureAssetID: issuer.SignatureAssetID, StampAssetID: issuer.StampAssetID,
	}
	if err := candidate.validateForIssue(); err != nil {
		return err
	}
	if candidate.Type == TypeReceipt && receiptBalance == nil {
		return validationError(-1, "outstanding_balance", "receipt issuance requires an authoritative invoice balance snapshot")
	}
	if candidate.Type != TypeReceipt && receiptBalance != nil {
		return validationError(-1, "type", "outstanding balance snapshots are only valid for receipts")
	}
	if receiptBalance != nil {
		if receiptBalance.OutstandingCash < 0 || receiptBalance.OutstandingWithholding < 0 {
			return validationError(-1, "outstanding_balance", "outstanding amounts cannot be negative")
		}
		if _, err := receiptBalance.OutstandingTotal(); err != nil {
			return NewValidationError(-1, "outstanding_balance", err)
		}
		snapshot := *receiptBalance
		candidate.ReceiptBalance = &snapshot
	}
	var totals Totals
	var lineTotals []LineTotals
	var err error
	if candidate.IsAdjustment() {
		totals, lineTotals, err = candidate.refreshAdjustment()
	} else {
		totals, err = document.CalculateTotals(candidate.Lines, candidate.WithholdingRate)
		if err == nil {
			lineTotals, err = document.CalculateLineTotals(candidate.Lines)
		}
	}
	if err != nil {
		return salesValidationError(err)
	}
	candidate.Number = number
	candidate.Status = StatusIssued
	if candidate.Type == TypeQuotation {
		candidate.Status = StatusSent
	}
	candidate.TotalSnapshot = totals
	candidate.LineTotalSnapshots = append([]LineTotals(nil), lineTotals...)
	candidate.IssuedBy = actor.UserID
	candidate.IssuedAt = now.UTC()
	candidate.Version++
	candidate.UpdatedAt = now.UTC()
	*d = candidate
	return nil
}

func (d *Document) Accept(actor party.Actor, expectedVersion uint64, now time.Time) error {
	if !actor.CanApprove() || actor.CompanyID != d.CompanyID {
		return ErrPermission
	}
	if err := d.checkVersion(expectedVersion); err != nil {
		return err
	}
	if !d.Allows(ActionAccept) {
		return ErrInvalidTransition
	}
	d.Status = StatusAccepted
	d.AcceptedBy = actor.UserID
	d.AcceptedAt = now.UTC()
	d.Version++
	d.UpdatedAt = now.UTC()
	return nil
}

func (d *Document) Reject(actor party.Actor, expectedVersion uint64, reason string, now time.Time) error {
	if !actor.CanApprove() || actor.CompanyID != d.CompanyID {
		return ErrPermission
	}
	if err := d.checkVersion(expectedVersion); err != nil {
		return err
	}
	if !d.Allows(ActionReject) {
		return ErrInvalidTransition
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return validationError(-1, "reason", "rejection reason is required")
	}
	d.Status = StatusRejected
	d.RejectedBy = actor.UserID
	d.RejectedAt = now.UTC()
	d.RejectionReason = reason
	d.Version++
	d.UpdatedAt = now.UTC()
	return nil
}

func (d *Document) Void(actor party.Actor, expectedVersion uint64, reason string, now time.Time) error {
	if !actor.CanApprove() || actor.CompanyID != d.CompanyID {
		return ErrPermission
	}
	if err := d.checkVersion(expectedVersion); err != nil {
		return err
	}
	if !d.Allows(ActionVoid) {
		return ErrInvalidTransition
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return validationError(-1, "reason", "void reason is required")
	}
	d.Status = StatusVoid
	d.VoidedBy = actor.UserID
	d.VoidedAt = now.UTC()
	d.VoidReason = reason
	d.Version++
	d.UpdatedAt = now.UTC()
	return nil
}

func NewInvoiceFromQuotation(id string, actor party.Actor, quotation Document, now time.Time) (Document, error) {
	if !actor.CanPrepare() || actor.CompanyID != quotation.CompanyID {
		return Document{}, ErrPermission
	}
	if !quotation.Allows(ActionConvert) {
		return Document{}, ErrInvalidTransition
	}
	invoice, err := New(id, actor, Draft{
		Type: TypeInvoice, Customer: quotation.Customer, DocumentDate: quotation.DocumentDate,
		DueDate: quotation.DueDate, ProjectID: quotation.ProjectID, Reference: quotation.Reference,
		Remarks: quotation.Remarks, InternalNotes: quotation.InternalNotes,
		WithholdingRate: quotation.WithholdingRate, Lines: quotation.Lines,
	}, now)
	if err != nil {
		return Document{}, err
	}
	invoice.SourceQuotationID = quotation.ID
	return invoice, nil
}

func (d Document) CanIssue(issuer IssuerSnapshot) bool {
	candidate := d.Clone()
	candidate.Issuer = issuer
	return candidate.validateForIssue() == nil
}

func (d Document) validateForIssue() error {
	switch {
	case d.Issuer.LegalName == "":
		return validationError(-1, "issuer_legal_name", "issuer legal name is required")
	case d.Issuer.Address == "":
		return validationError(-1, "issuer_address", "issuer address is required")
	case d.Issuer.TaxID == "":
		return validationError(-1, "issuer_tax_id", "issuer tax ID is required")
	case d.Issuer.Branch == "":
		return validationError(-1, "issuer_branch", "issuer branch is required")
	case d.Issuer.Language == "":
		return validationError(-1, "issuer_language", "issuer output language is required")
	case d.Customer.CustomerID == "":
		return validationError(-1, "customer_id", "customer ID is required")
	case d.Customer.LegalName == "":
		return validationError(-1, "customer_name", "customer legal name is required")
	case d.DocumentDate.IsZero():
		return validationError(-1, "document_date", "document date is required")
	case len(d.Lines) == 0:
		return validationError(-1, "lines", "at least one line is required")
	case d.IsAdjustment() && d.SourceDocumentID == "":
		return validationError(-1, "source_document_id", "source document is required")
	case d.IsAdjustment() && d.SourceDocumentType != TypeInvoice && d.SourceDocumentType != TypeTaxInvoice:
		return validationError(-1, "source_document_id", "source must be an invoice or tax invoice")
	case d.IsAdjustment() && d.AdjustmentReason == "":
		return validationError(-1, "reason", "adjustment reason is required")
	case (d.Type == TypeReceipt || d.Type == TypeTaxInvoice) && d.SourceInvoiceID == "":
		return validationError(-1, "source_invoice_id", "source invoice is required")
	case d.Type == TypeReceipt && len(d.PaymentSnapshots) == 0:
		return validationError(-1, "payment_allocations", "at least one payment allocation is required")
	case d.Type == TypeTaxInvoice && d.TaxDate.IsZero():
		return validationError(-1, "tax_date", "tax date is required")
	case d.Type == TypeTaxInvoice && d.TaxTimingApprovedBy == "":
		return validationError(-1, "tax_timing_approved_by", "tax timing approval is required")
	}
	for _, line := range d.Lines {
		if err := line.Validate(); err != nil {
			return salesValidationError(err)
		}
	}
	return nil
}

func (d Document) checkVersion(expected uint64) error {
	if expected == 0 || expected != d.Version {
		return ErrStaleVersion
	}
	return nil
}

func (d Document) Totals() (Totals, error) {
	if d.Status != StatusDraft {
		return d.TotalSnapshot, nil
	}
	if d.IsAdjustment() {
		_, _, totals, err := d.AdjustmentTotals()
		return totals, err
	}
	totals, err := document.CalculateTotals(d.Lines, d.WithholdingRate)
	return totals, salesValidationError(err)
}

func (d Document) LineTotals() ([]LineTotals, error) {
	if d.Status != StatusDraft {
		return append([]LineTotals(nil), d.LineTotalSnapshots...), nil
	}
	if d.IsAdjustment() {
		candidate := d.Clone()
		_, totals, _, err := candidate.calculateAdjustment()
		return totals, err
	}
	totals, err := document.CalculateLineTotals(d.Lines)
	return totals, salesValidationError(err)
}

func (d Document) Clone() Document {
	d.Lines = append([]Line(nil), d.Lines...)
	d.LineTotalSnapshots = append([]LineTotals(nil), d.LineTotalSnapshots...)
	d.PaymentSnapshots = append([]PaymentSnapshot(nil), d.PaymentSnapshots...)
	if d.ReceiptBalance != nil {
		balance := *d.ReceiptBalance
		d.ReceiptBalance = &balance
	}
	d.AdjustmentLines = append([]AdjustmentLine(nil), d.AdjustmentLines...)
	return d
}

func NewValidationError(line int, field string, cause error) *document.ValidationError {
	return document.NewValidationError(line, field, cause)
}

func validationError(line int, field, format string, args ...any) error {
	return NewValidationError(line, field, fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...)))
}

func salesValidationError(err error) error {
	if err == nil {
		return nil
	}
	var validation *document.ValidationError
	if !errors.As(err, &validation) {
		return err
	}
	cause := validation.Cause
	if errors.Is(cause, document.ErrInvalid) {
		message := strings.TrimPrefix(cause.Error(), document.ErrInvalid.Error()+": ")
		cause = fmt.Errorf("%w: %s", ErrInvalid, message)
	}
	return NewValidationError(validation.Line, validation.Field, cause)
}

func dateOnly(value time.Time) time.Time {
	if value.IsZero() {
		return time.Time{}
	}
	year, month, day := value.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}
