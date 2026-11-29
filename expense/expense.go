package expense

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

type Line document.Line

type LineTotals = document.LineTotals

type Totals = document.Totals

func (l Line) Complete() bool {
	return strings.TrimSpace(l.CategoryCode) != "" && strings.TrimSpace(l.CategoryName) != "" && document.Line(l).Complete()
}

func (l Line) Calculate() (LineTotals, error) {
	if err := l.validate(); err != nil {
		return LineTotals{}, err
	}
	totals, err := document.Line(l).Calculate()
	if err != nil {
		return LineTotals{}, expenseValidationError(err)
	}
	return totals, nil
}

func (l Line) validatePartial() error {
	return expenseValidationError(document.Line(l).ValidatePartial())
}

func (l Line) validate() error {
	index := l.Number - 1
	if l.Number > 0 && strings.TrimSpace(l.Description) != "" &&
		(strings.TrimSpace(l.CategoryCode) == "" || strings.TrimSpace(l.CategoryName) == "") {
		return lineValidationError(index, "category", "category is required")
	}
	return expenseValidationError(document.Line(l).Validate())
}

type Draft struct {
	Supplier               party.SupplierSnapshot
	PurchaseOrderID        string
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
	PurchaseOrderID        string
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
	candidate.PurchaseOrderID = strings.TrimSpace(input.PurchaseOrderID)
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
	lineTotals := make([]document.LineTotals, 0, len(e.Lines))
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
		totals, err := line.Calculate()
		if err != nil {
			return Totals{}, err
		}
		lineTotals = append(lineTotals, totals)
	}
	result, err := document.SumLineTotals(lineTotals, e.WithholdingRate)
	if err != nil {
		return Totals{}, expenseValidationError(err)
	}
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
