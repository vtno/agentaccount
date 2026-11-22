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
	ErrInvalid      = errors.New("invalid sales document")
	ErrStaleVersion = errors.New("stale sales document version")
	ErrPermission   = errors.New("sales permission denied")
)

type Type string

const (
	TypeQuotation Type = "quotation"
	TypeInvoice   Type = "invoice"
)

func (t Type) Valid() bool { return t == TypeQuotation || t == TypeInvoice }

type Status string

const StatusDraft Status = "draft"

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
	ID              string
	CompanyID       string
	Type            Type
	Version         uint64
	Status          Status
	Customer        Customer
	DocumentDate    time.Time
	DueDate         time.Time
	ProjectID       string
	Reference       string
	Remarks         string
	InternalNotes   string
	WithholdingRate tax.Rate
	RoundingPolicy  string
	Lines           []Line
	CreatedBy       string
	CreatedAt       time.Time
	UpdatedAt       time.Time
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
	if d.Status != StatusDraft {
		return validationError(-1, "status", "only draft sales documents can be edited")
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

func (d Document) Totals() (Totals, error) {
	totals, err := document.CalculateTotals(d.Lines, d.WithholdingRate)
	return totals, salesValidationError(err)
}

func (d Document) LineTotals() ([]LineTotals, error) {
	totals, err := document.CalculateLineTotals(d.Lines)
	return totals, salesValidationError(err)
}

func (d Document) Clone() Document {
	d.Lines = append([]Line(nil), d.Lines...)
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
