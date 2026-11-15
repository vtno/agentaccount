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
	if l.Number < 1 || l.Quantity.Sign() < 0 || l.UnitPrice < 0 || l.Discount < 0 {
		return fmt.Errorf("%w: line %d has a negative number, quantity, price, or discount", ErrInvalid, l.Number)
	}
	if l.VATTreatment != "" && !l.VATTreatment.Valid() {
		return fmt.Errorf("%w: line %d VAT treatment is invalid", ErrInvalid, l.Number)
	}
	if l.VATRate < 0 || l.VATRate > 10000 {
		return fmt.Errorf("%w: line %d VAT rate is invalid", ErrInvalid, l.Number)
	}
	return nil
}

func (l Line) validate() error {
	if !l.Complete() {
		return fmt.Errorf("%w: line %d requires a number, description, category, positive quantity, unit, and VAT treatment", ErrInvalid, l.Number)
	}
	if err := l.validatePartial(); err != nil {
		return err
	}
	subtotal, err := l.UnitPrice.Mul(l.Quantity)
	if err != nil {
		return err
	}
	if l.Discount > subtotal {
		return fmt.Errorf("%w: line %d discount exceeds subtotal", ErrInvalid, l.Number)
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
			return fmt.Errorf("%w: line numbers must be consecutive from 1", ErrInvalid)
		}
		if err := line.validatePartial(); err != nil {
			return err
		}
	}
	if candidate.WithholdingRate < 0 || candidate.WithholdingRate > 10000 {
		return fmt.Errorf("%w: withholding rate is invalid", ErrInvalid)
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
	if !e.Supplier.Validate() || e.DocumentDate.IsZero() || strings.TrimSpace(e.SupplierDocumentNumber) == "" {
		return fmt.Errorf("%w: supplier, document date, and supplier document number are required", ErrInvalid)
	}
	if len(e.Lines) == 0 {
		return fmt.Errorf("%w: at least one line is required", ErrInvalid)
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
		return fmt.Errorf("%w: expense total must be positive", ErrInvalid)
	}
	return nil
}

func (e Expense) Totals() (Totals, error) {
	var result Totals
	for i, line := range e.Lines {
		if line.Number != i+1 {
			return Totals{}, fmt.Errorf("%w: line numbers must be consecutive from 1", ErrInvalid)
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
		return Totals{}, err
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
