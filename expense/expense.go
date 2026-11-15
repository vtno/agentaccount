package expense

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/tax"
)

var (
	ErrInvalid           = errors.New("invalid expense")
	ErrInvalidTransition = errors.New("invalid expense transition")
	ErrStaleVersion      = errors.New("stale expense version")
	ErrSelfApproval      = errors.New("self-approval is disabled")
	ErrPermission        = errors.New("expense permission denied")
)

type Status string

const (
	StatusDraft     Status = "draft"
	StatusSubmitted Status = "submitted"
	StatusApproved  Status = "approved"
	StatusRejected  Status = "rejected"
)

func (s Status) Valid() bool {
	return s == StatusDraft || s == StatusSubmitted || s == StatusApproved || s == StatusRejected
}

type Line struct {
	Number       int
	Description  string
	CategoryCode string
	CategoryName string
	Quantity     money.Decimal
	Unit         string
	UnitPrice    money.Money
	UnitPriceSet bool
	Discount     money.Money
	VATTreatment tax.VATTreatment
	VATRate      tax.Rate
	VATRateSet   bool
}

type LineTotals struct {
	Subtotal money.Money
	Discount money.Money
	Base     money.Money
	VAT      money.Money
	Gross    money.Money
}

func (l Line) Complete() bool {
	return l.Number > 0 && strings.TrimSpace(l.Description) != "" && strings.TrimSpace(l.CategoryCode) != "" &&
		strings.TrimSpace(l.CategoryName) != "" && l.Quantity.Sign() > 0 && strings.TrimSpace(l.Unit) != "" && l.VATTreatment.Valid() &&
		(l.UnitPriceSet || l.UnitPrice != 0) && (l.VATRateSet || l.VATRate != 0)
}

func (l Line) Calculate() (LineTotals, error) {
	if err := l.validate(); err != nil {
		return LineTotals{}, err
	}
	subtotal, err := l.UnitPrice.Mul(l.Quantity)
	if err != nil {
		return LineTotals{}, err
	}
	amount, err := subtotal.Sub(l.Discount)
	if err != nil {
		return LineTotals{}, err
	}
	vat, err := tax.CalculateVAT(amount, l.VATTreatment, l.VATRate)
	if err != nil {
		return LineTotals{}, fmt.Errorf("%w: line %d: %v", ErrInvalid, l.Number, err)
	}
	return LineTotals{Subtotal: subtotal, Discount: l.Discount, Base: vat.Base, VAT: vat.Tax, Gross: vat.Gross}, nil
}

func (l Line) validatePartial() error {
	index := l.Number - 1
	switch {
	case l.Number < 1:
		return lineValidationError(index, "number", "line number must be positive")
	case l.Quantity.Sign() < 0:
		return lineValidationError(index, "quantity", "quantity must not be negative")
	case l.UnitPrice < 0:
		return lineValidationError(index, "unit_price", "unit price must not be negative")
	case l.Discount < 0:
		return lineValidationError(index, "discount", "discount must not be negative")
	case l.VATTreatment != "" && !l.VATTreatment.Valid():
		return lineValidationError(index, "vat_treatment", "VAT treatment is invalid")
	case l.VATRate < 0 || l.VATRate > 10000:
		return lineValidationError(index, "vat_rate", "VAT rate must be between 0%% and 100%%")
	default:
		return nil
	}
}

func (l Line) validate() error {
	index := l.Number - 1
	switch {
	case l.Number < 1:
		return lineValidationError(index, "number", "line number is required")
	case strings.TrimSpace(l.Description) == "":
		return lineValidationError(index, "description", "description is required")
	case strings.TrimSpace(l.CategoryCode) == "" || strings.TrimSpace(l.CategoryName) == "":
		return lineValidationError(index, "category", "category is required")
	case l.Quantity.Sign() <= 0:
		return lineValidationError(index, "quantity", "quantity must be greater than zero")
	case strings.TrimSpace(l.Unit) == "":
		return lineValidationError(index, "unit", "unit is required")
	case !l.VATTreatment.Valid():
		return lineValidationError(index, "vat_treatment", "VAT treatment is required")
	case !l.UnitPriceSet && l.UnitPrice == 0:
		return lineValidationError(index, "unit_price", "unit price must be explicitly provided, including when zero")
	case !l.VATRateSet && l.VATRate == 0:
		return lineValidationError(index, "vat_rate", "VAT rate must be explicitly provided, including when zero")
	}
	if err := l.validatePartial(); err != nil {
		return err
	}
	subtotal, err := l.UnitPrice.Mul(l.Quantity)
	if err != nil {
		return NewValidationError(index, "unit_price", err)
	}
	if l.Discount > subtotal {
		return lineValidationError(index, "discount", "discount exceeds subtotal")
	}
	return nil
}

type Totals struct {
	Subtotal    money.Money
	Discount    money.Money
	TaxableBase money.Money
	VAT         money.Money
	Gross       money.Money
	Withholding money.Money
	Net         money.Money
}

type Draft struct {
	Supplier               party.SupplierSnapshot
	DocumentDate           time.Time
	SupplierDocumentNumber string
	Project                string
	Reference              string
	Remarks                string
	InternalNotes          string
	WithholdingRate        tax.Rate
	Lines                  []Line
}

type Expense struct {
	ID                     string
	CompanyID              string
	Version                uint64
	Status                 Status
	Supplier               party.SupplierSnapshot
	DocumentDate           time.Time
	SupplierDocumentNumber string
	Project                string
	Reference              string
	Remarks                string
	InternalNotes          string
	WithholdingRate        tax.Rate
	RoundingPolicy         string
	Lines                  []Line
	CreatedBy              string
	CreatedAt              time.Time
	UpdatedAt              time.Time
	SubmittedBy            string
	SubmittedAt            time.Time
	ApprovedBy             string
	ApprovedAt             time.Time
	RejectedBy             string
	RejectedAt             time.Time
	RejectionReason        string
}

func New(id string, actor party.Actor, input Draft, now time.Time) (Expense, error) {
	if !actor.CanPrepare() {
		return Expense{}, ErrPermission
	}
	if strings.TrimSpace(id) == "" {
		return Expense{}, fmt.Errorf("%w: ID is required", ErrInvalid)
	}
	e := Expense{
		ID: id, CompanyID: actor.CompanyID, Version: 1, Status: StatusDraft,
		RoundingPolicy: tax.RoundingPolicyTHBHalfUpV1,
		CreatedBy:      actor.UserID, CreatedAt: now.UTC(), UpdatedAt: now.UTC(),
	}
	if err := e.apply(input); err != nil {
		return Expense{}, err
	}
	return e, nil
}

func (e *Expense) Edit(actor party.Actor, expectedVersion uint64, input Draft, now time.Time) error {
	if !actor.CanPrepare() || actor.CompanyID != e.CompanyID {
		return ErrPermission
	}
	if err := e.checkVersion(expectedVersion); err != nil {
		return err
	}
	if e.Status != StatusDraft && e.Status != StatusRejected {
		return fmt.Errorf("%w: only draft or rejected expenses can be edited", ErrInvalidTransition)
	}
	previousStatus := e.Status
	if err := e.apply(input); err != nil {
		return err
	}
	if previousStatus == StatusRejected {
		e.Status = StatusDraft
	}
	e.Version++
	e.UpdatedAt = now.UTC()
	return nil
}

func (e *Expense) apply(input Draft) error {
	input.DocumentDate = dateOnly(input.DocumentDate)
	candidate := *e
	candidate.Supplier = input.Supplier
	candidate.DocumentDate = input.DocumentDate
	candidate.SupplierDocumentNumber = strings.TrimSpace(input.SupplierDocumentNumber)
	candidate.Project = strings.TrimSpace(input.Project)
	candidate.Reference = strings.TrimSpace(input.Reference)
	candidate.Remarks = input.Remarks
	candidate.InternalNotes = input.InternalNotes
	candidate.WithholdingRate = input.WithholdingRate
	candidate.Lines = cloneLines(input.Lines)
	for i, line := range candidate.Lines {
		if line.Number != i+1 {
			return lineValidationError(i, "number", "line numbers must be consecutive from 1")
		}
		if err := line.validatePartial(); err != nil {
			return err
		}
	}
	if candidate.WithholdingRate < 0 || candidate.WithholdingRate > 10000 {
		return lineValidationError(-1, "withholding_rate", "withholding rate must be between 0%% and 100%%")
	}
	*e = candidate
	return nil
}

func (e *Expense) Submit(actor party.Actor, expectedVersion uint64, now time.Time) error {
	if !actor.CanPrepare() || actor.CompanyID != e.CompanyID {
		return ErrPermission
	}
	if err := e.checkVersion(expectedVersion); err != nil {
		return err
	}
	if e.Status != StatusDraft {
		return fmt.Errorf("%w: only a draft can be submitted", ErrInvalidTransition)
	}
	if err := e.ValidateForSubmission(); err != nil {
		return err
	}
	e.Status = StatusSubmitted
	e.SubmittedBy = actor.UserID
	e.SubmittedAt = now.UTC()
	e.Version++
	e.UpdatedAt = now.UTC()
	return nil
}

func (e *Expense) Approve(actor party.Actor, expectedVersion uint64, now time.Time) error {
	if !actor.CanApprove() || actor.CompanyID != e.CompanyID {
		return ErrPermission
	}
	if err := e.checkVersion(expectedVersion); err != nil {
		return err
	}
	if e.Status != StatusSubmitted {
		return fmt.Errorf("%w: only a submitted expense can be approved", ErrInvalidTransition)
	}
	if actor.UserID == e.SubmittedBy || actor.UserID == e.CreatedBy {
		return ErrSelfApproval
	}
	e.Status = StatusApproved
	e.ApprovedBy = actor.UserID
	e.ApprovedAt = now.UTC()
	e.Version++
	e.UpdatedAt = now.UTC()
	return nil
}

func (e *Expense) Reject(actor party.Actor, expectedVersion uint64, reason string, now time.Time) error {
	if !actor.CanApprove() || actor.CompanyID != e.CompanyID {
		return ErrPermission
	}
	if err := e.checkVersion(expectedVersion); err != nil {
		return err
	}
	if e.Status != StatusSubmitted {
		return fmt.Errorf("%w: only a submitted expense can be rejected", ErrInvalidTransition)
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return fmt.Errorf("%w: rejection reason is required", ErrInvalid)
	}
	e.Status = StatusRejected
	e.RejectedBy = actor.UserID
	e.RejectedAt = now.UTC()
	e.RejectionReason = reason
	e.Version++
	e.UpdatedAt = now.UTC()
	return nil
}

func (e *Expense) ValidateForSubmission() error {
	if strings.TrimSpace(e.Supplier.SupplierID) == "" {
		return lineValidationError(-1, "supplier_id", "supplier ID is required")
	}
	if strings.TrimSpace(e.Supplier.LegalName) == "" {
		return lineValidationError(-1, "supplier_name", "supplier legal name is required")
	}
	if e.DocumentDate.IsZero() {
		return lineValidationError(-1, "document_date", "supplier document date is required")
	}
	if strings.TrimSpace(e.SupplierDocumentNumber) == "" {
		return lineValidationError(-1, "supplier_document_number", "supplier document number is required")
	}
	if len(e.Lines) == 0 {
		return lineValidationError(-1, "lines", "at least one line is required")
	}
	for _, line := range e.Lines {
		if err := line.validate(); err != nil {
			return err
		}
	}
	totals, err := e.Totals()
	if err != nil {
		return err
	}
	if totals.Gross <= 0 {
		return lineValidationError(-1, "lines", "expense total must be positive")
	}
	return nil
}

func (e Expense) Totals() (Totals, error) {
	var result Totals
	for i, line := range e.Lines {
		if line.Number != i+1 {
			return Totals{}, lineValidationError(i, "number", "line numbers must be consecutive from 1")
		}
		if err := line.validatePartial(); err != nil {
			return Totals{}, err
		}
		if !line.Complete() {
			continue
		}
		lineTotals, err := line.Calculate()
		if err != nil {
			return Totals{}, err
		}
		values := []struct {
			destination *money.Money
			value       money.Money
		}{
			{&result.Subtotal, lineTotals.Subtotal}, {&result.Discount, lineTotals.Discount},
			{&result.TaxableBase, lineTotals.Base}, {&result.VAT, lineTotals.VAT}, {&result.Gross, lineTotals.Gross},
		}
		for _, value := range values {
			sum, err := value.destination.Add(value.value)
			if err != nil {
				return Totals{}, err
			}
			*value.destination = sum
		}
	}
	withholding, err := tax.Withholding(result.TaxableBase, e.WithholdingRate)
	if err != nil {
		return Totals{}, NewValidationError(-1, "withholding_rate", err)
	}
	net, err := result.Gross.Sub(withholding)
	if err != nil {
		return Totals{}, err
	}
	result.Withholding = withholding
	result.Net = net
	return result, nil
}

func (e Expense) LineTotals() ([]LineTotals, error) {
	result := make([]LineTotals, len(e.Lines))
	for i, line := range e.Lines {
		if !line.Complete() {
			continue
		}
		totals, err := line.Calculate()
		if err != nil {
			return nil, err
		}
		result[i] = totals
	}
	return result, nil
}

func (e Expense) Clone() Expense {
	e.Lines = cloneLines(e.Lines)
	return e
}

func (e Expense) checkVersion(expected uint64) error {
	if expected == 0 || expected != e.Version {
		return fmt.Errorf("%w: expected %d, current %d", ErrStaleVersion, expected, e.Version)
	}
	return nil
}

func cloneLines(lines []Line) []Line {
	return append([]Line(nil), lines...)
}

func dateOnly(value time.Time) time.Time {
	if value.IsZero() {
		return time.Time{}
	}
	year, month, day := value.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}
