package purchase

import (
	"errors"
	"strings"
	"time"

	"agentaccount/document"
	"agentaccount/party"
	"agentaccount/tax"
)

var (
	ErrInvalid           = errors.New("invalid purchase order")
	ErrInvalidTransition = errors.New("invalid purchase order transition")
	ErrStaleVersion      = errors.New("stale purchase order version")
	ErrPermission        = errors.New("purchase permission denied")
)

type Status string

const (
	StatusDraft  Status = "draft"
	StatusIssued Status = "issued"
	StatusClosed Status = "closed"
	StatusVoid   Status = "void"
)

func (s Status) Valid() bool {
	return s == StatusDraft || s == StatusIssued || s == StatusClosed || s == StatusVoid
}

type Line = document.Line
type LineTotals = document.LineTotals
type Totals = document.Totals

type IssuerSnapshot struct {
	LegalName        string
	Address          string
	TaxID            string
	Branch           string
	Language         string
	IncludeSignature bool
	IncludeStamp     bool
	LogoAssetID      string
	SignatureAssetID string
	StampAssetID     string
}

type Draft struct {
	Supplier        party.SupplierSnapshot
	Buyer           string
	DocumentDate    time.Time
	DueDate         time.Time
	CreditDays      int
	Project         string
	Reference       string
	Remarks         string
	InternalNotes   string
	Warehouse       string
	WithholdingRate tax.Rate
	Lines           []Line
}

type Order struct {
	ID                 string
	CompanyID          string
	Number             string
	Version            uint64
	Status             Status
	Issuer             IssuerSnapshot
	Supplier           party.SupplierSnapshot
	Buyer              string
	DocumentDate       time.Time
	DueDate            time.Time
	CreditDays         int
	Project            string
	Reference          string
	Remarks            string
	InternalNotes      string
	Warehouse          string
	WithholdingRate    tax.Rate
	RoundingPolicy     string
	Lines              []Line
	TotalSnapshot      Totals
	LineTotalSnapshots []LineTotals
	Assets             document.DocumentAssets `json:"-"`
	Receipts           []GoodsReceipt
	CreatedBy          string
	CreatedAt          time.Time
	UpdatedAt          time.Time
	IssuedBy           string
	IssuedAt           time.Time
	ClosedBy           string
	ClosedAt           time.Time
	CloseReason        string
	VoidedBy           string
	VoidedAt           time.Time
	VoidReason         string
}

func New(id string, actor party.Actor, input Draft, now time.Time) (Order, error) {
	if !actor.CanPrepare() {
		return Order{}, ErrPermission
	}
	if strings.TrimSpace(id) == "" {
		return Order{}, validationError(-1, "id", "purchase order ID is required")
	}
	order := Order{
		ID: strings.TrimSpace(id), CompanyID: actor.CompanyID, Version: 1, Status: StatusDraft,
		RoundingPolicy: tax.RoundingPolicyTHBHalfUpV1,
		CreatedBy:      actor.UserID, CreatedAt: now.UTC(), UpdatedAt: now.UTC(),
	}
	if err := order.apply(input); err != nil {
		return Order{}, err
	}
	return order, nil
}

func (o *Order) Edit(actor party.Actor, expectedVersion uint64, input Draft, now time.Time) error {
	if !actor.CanPrepare() || actor.CompanyID != o.CompanyID {
		return ErrPermission
	}
	if err := o.checkVersion(expectedVersion); err != nil {
		return err
	}
	if o.Status != StatusDraft {
		return ErrInvalidTransition
	}
	if err := o.apply(input); err != nil {
		return err
	}
	o.Version++
	o.UpdatedAt = now.UTC()
	return nil
}

func (o *Order) apply(input Draft) error {
	candidate := o.Clone()
	candidate.Supplier = input.Supplier
	candidate.Buyer = strings.TrimSpace(input.Buyer)
	candidate.DocumentDate = dateOnly(input.DocumentDate)
	candidate.DueDate = dateOnly(input.DueDate)
	candidate.CreditDays = input.CreditDays
	candidate.Project = strings.TrimSpace(input.Project)
	candidate.Reference = strings.TrimSpace(input.Reference)
	candidate.Remarks = input.Remarks
	candidate.InternalNotes = input.InternalNotes
	candidate.Warehouse = strings.TrimSpace(input.Warehouse)
	candidate.WithholdingRate = input.WithholdingRate
	candidate.Lines = cloneLines(input.Lines)
	if err := validateDraftLineNumbers(candidate.Lines); err != nil {
		return err
	}
	for i, line := range candidate.Lines {
		if err := line.ValidatePartial(); err != nil {
			return purchaseLineValidationError(err, i)
		}
	}
	if err := candidate.validateTerms(); err != nil {
		return err
	}
	if candidate.WithholdingRate < 0 || candidate.WithholdingRate > 10000 {
		return validationError(-1, "withholding_rate", "withholding rate must be between 0%% and 100%%")
	}
	*o = candidate
	return nil
}

func (o Order) CanIssue() bool {
	if o.Status != StatusDraft || o.validateCommercialForIssue() != nil {
		return false
	}
	if _, err := calculateDraftTotals(o.Lines, o.WithholdingRate); err != nil {
		return false
	}
	_, err := calculateDraftLineTotals(o.Lines)
	return err == nil
}

func (o *Order) Issue(actor party.Actor, expectedVersion uint64, number string, issuer IssuerSnapshot, now time.Time) error {
	if !actor.CanPrepare() || actor.CompanyID != o.CompanyID {
		return ErrPermission
	}
	if err := o.checkVersion(expectedVersion); err != nil {
		return err
	}
	if o.Status != StatusDraft {
		return ErrInvalidTransition
	}
	number = strings.TrimSpace(number)
	if number == "" {
		return validationError(-1, "number", "document number is required")
	}
	candidate := o.Clone()
	candidate.Issuer = issuer
	candidate.Issuer.LegalName = strings.TrimSpace(candidate.Issuer.LegalName)
	candidate.Issuer.Address = strings.TrimSpace(candidate.Issuer.Address)
	candidate.Issuer.TaxID = strings.TrimSpace(candidate.Issuer.TaxID)
	candidate.Issuer.Branch = strings.TrimSpace(candidate.Issuer.Branch)
	candidate.Issuer.Language = strings.TrimSpace(candidate.Issuer.Language)
	if err := candidate.validateForIssue(); err != nil {
		return err
	}
	totals, err := calculateDraftTotals(candidate.Lines, candidate.WithholdingRate)
	if err != nil {
		return err
	}
	lineTotals, err := calculateDraftLineTotals(candidate.Lines)
	if err != nil {
		return err
	}
	candidate.Number = number
	candidate.Status = StatusIssued
	candidate.TotalSnapshot = totals
	candidate.LineTotalSnapshots = append([]LineTotals(nil), lineTotals...)
	candidate.IssuedBy = actor.UserID
	candidate.IssuedAt = now.UTC()
	candidate.Version++
	candidate.UpdatedAt = now.UTC()
	*o = candidate
	return nil
}

func (o *Order) Close(actor party.Actor, expectedVersion uint64, reason string, now time.Time) error {
	if !actor.CanApprove() || actor.CompanyID != o.CompanyID {
		return ErrPermission
	}
	if err := o.checkVersion(expectedVersion); err != nil {
		return err
	}
	if o.Status != StatusIssued {
		return ErrInvalidTransition
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return validationError(-1, "reason", "closing reason is required")
	}
	o.Status = StatusClosed
	o.ClosedBy = actor.UserID
	o.ClosedAt = now.UTC()
	o.CloseReason = reason
	o.Version++
	o.UpdatedAt = now.UTC()
	return nil
}

func (o *Order) Void(actor party.Actor, expectedVersion uint64, reason string, now time.Time) error {
	if !actor.CanApprove() || actor.CompanyID != o.CompanyID {
		return ErrPermission
	}
	if err := o.checkVersion(expectedVersion); err != nil {
		return err
	}
	if o.Status != StatusIssued {
		return ErrInvalidTransition
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return validationError(-1, "reason", "void reason is required")
	}
	o.Status = StatusVoid
	o.VoidedBy = actor.UserID
	o.VoidedAt = now.UTC()
	o.VoidReason = reason
	o.Version++
	o.UpdatedAt = now.UTC()
	return nil
}

func (o Order) Totals() (Totals, error) {
	if o.Status != StatusDraft {
		return o.TotalSnapshot, nil
	}
	return calculateDraftTotals(o.Lines, o.WithholdingRate)
}

func (o Order) LineTotals() ([]LineTotals, error) {
	if o.Status != StatusDraft {
		return append([]LineTotals(nil), o.LineTotalSnapshots...), nil
	}
	return calculateDraftLineTotals(o.Lines)
}

func validateDraftLineNumbers(lines []Line) error {
	seen := make(map[int]bool, len(lines))
	for i, line := range lines {
		switch {
		case line.Number < 1:
			return validationError(i, "number", "line number must be positive")
		case seen[line.Number]:
			return validationError(i, "number", "line numbers must be unique")
		}
		seen[line.Number] = true
	}
	return nil
}

func calculateDraftTotals(lines []Line, withholdingRate tax.Rate) (Totals, error) {
	if err := validateDraftLineNumbers(lines); err != nil {
		return Totals{}, err
	}
	lineTotals := make([]LineTotals, 0, len(lines))
	for i, line := range lines {
		if err := line.ValidatePartial(); err != nil {
			return Totals{}, purchaseLineValidationError(err, i)
		}
		if !line.Complete() {
			continue
		}
		totals, err := line.Calculate()
		if err != nil {
			return Totals{}, purchaseLineValidationError(err, i)
		}
		lineTotals = append(lineTotals, totals)
	}
	totals, err := document.SumLineTotals(lineTotals, withholdingRate)
	return totals, purchaseValidationError(err)
}

func calculateDraftLineTotals(lines []Line) ([]LineTotals, error) {
	result := make([]LineTotals, len(lines))
	for i, line := range lines {
		if !line.Complete() {
			continue
		}
		totals, err := line.Calculate()
		if err != nil {
			return nil, purchaseLineValidationError(err, i)
		}
		result[i] = totals
	}
	return result, nil
}

func (o Order) Clone() Order {
	o.Lines = cloneLines(o.Lines)
	o.LineTotalSnapshots = append([]LineTotals(nil), o.LineTotalSnapshots...)
	o.Receipts = cloneReceipts(o.Receipts)
	return o
}

func (o Order) validateForIssue() error {
	switch {
	case o.Issuer.LegalName == "":
		return validationError(-1, "issuer_legal_name", "issuer legal name is required")
	case o.Issuer.Address == "":
		return validationError(-1, "issuer_address", "issuer address is required")
	case o.Issuer.TaxID == "":
		return validationError(-1, "issuer_tax_id", "issuer tax ID is required")
	case o.Issuer.Branch == "":
		return validationError(-1, "issuer_branch", "issuer branch is required")
	case o.Issuer.Language == "":
		return validationError(-1, "issuer_language", "issuer output language is required")
	}
	return o.validateCommercialForIssue()
}

func (o Order) validateCommercialForIssue() error {
	switch {
	case strings.TrimSpace(o.Supplier.SupplierID) == "":
		return validationError(-1, "supplier_id", "supplier ID is required")
	case strings.TrimSpace(o.Supplier.LegalName) == "":
		return validationError(-1, "supplier_name", "supplier legal name is required")
	case o.Buyer == "":
		return validationError(-1, "buyer", "buyer is required")
	case o.DocumentDate.IsZero():
		return validationError(-1, "document_date", "document date is required")
	case len(o.Lines) == 0:
		return validationError(-1, "lines", "at least one line is required")
	}
	if err := o.validateTerms(); err != nil {
		return err
	}
	for i, line := range o.Lines {
		if err := line.Validate(); err != nil {
			return purchaseLineValidationError(err, i)
		}
	}
	return nil
}

func (o Order) validateTerms() error {
	if o.CreditDays < 0 {
		return validationError(-1, "credit_days", "credit days must not be negative")
	}
	if !o.DocumentDate.IsZero() && !o.DueDate.IsZero() {
		if o.DueDate.Before(o.DocumentDate) {
			return validationError(-1, "due_date", "due date must not precede document date")
		}
		if o.CreditDays > 0 && !o.DueDate.Equal(o.DocumentDate.AddDate(0, 0, o.CreditDays)) {
			return validationError(-1, "due_date", "due date must match document date plus credit days")
		}
	}
	return nil
}

func (o Order) checkVersion(expected uint64) error {
	if expected == 0 || expected != o.Version {
		return ErrStaleVersion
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
