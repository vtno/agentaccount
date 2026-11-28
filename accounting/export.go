package accounting

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"agentaccount/expense"
	"agentaccount/party"
)

const (
	ExportSchemaVersion = "1.0"
	ExporterVersion     = "agentaccount-xlsx/1.0"
	MaxExportRows       = 50000
)

var (
	ErrExportPermission = errors.New("export permission denied")
	ErrExportInvalid    = errors.New("invalid export request")
	ErrExportExpired    = errors.New("export has expired")
	ErrExportNotReady   = errors.New("export workbook is not ready")
	ErrExportTooLarge   = errors.New("export exceeds the row limit")
)

var ExportSheets = []string{"ExpenseReport", "Sales", "ExpenseLines", "Payments", "Tax", "Summary", "Manifest"}

type ExportFilter struct {
	PeriodStart          string   `json:"period_start"`
	PeriodEnd            string   `json:"period_end"`
	DateBasis            string   `json:"date_basis"`
	TimeZone             string   `json:"time_zone"`
	DocumentTypes        []string `json:"document_types"`
	Statuses             []string `json:"statuses"`
	SchemaVersion        string   `json:"schema_version"`
	Granularity          string   `json:"granularity"`
	IncludeInternalNotes bool     `json:"include_internal_notes"`
	ConfirmInternalNotes bool     `json:"confirm_internal_notes"`
}

type reportingWindow struct {
	PeriodStart string
	PeriodEnd   string
	DateBasis   string
	TimeZone    string
	AsOfDate    string
}

func normalizeReportingWindow(window reportingWindow, now time.Time, defaultTimeZone string, fieldErr func(string, string) error) (reportingWindow, error) {
	window.PeriodStart, window.PeriodEnd = strings.TrimSpace(window.PeriodStart), strings.TrimSpace(window.PeriodEnd)
	window.DateBasis, window.TimeZone = strings.TrimSpace(window.DateBasis), strings.TrimSpace(window.TimeZone)
	if window.TimeZone == "" {
		window.TimeZone = strings.TrimSpace(defaultTimeZone)
	}
	if window.TimeZone == "" {
		window.TimeZone = party.CompanyTimeZoneBangkok
	}
	location, err := time.LoadLocation(window.TimeZone)
	if err != nil {
		return reportingWindow{}, fieldErr("time_zone", "must be a valid IANA time zone")
	}
	window.AsOfDate = now.In(location).Format("2006-01-02")
	if window.PeriodStart == "" && window.PeriodEnd == "" {
		local := now.In(location)
		window.PeriodStart = time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
		window.PeriodEnd = window.AsOfDate
	}
	start, err := time.Parse("2006-01-02", window.PeriodStart)
	if err != nil {
		return reportingWindow{}, fieldErr("period_start", "must be YYYY-MM-DD")
	}
	end, err := time.Parse("2006-01-02", window.PeriodEnd)
	if err != nil {
		return reportingWindow{}, fieldErr("period_end", "must be YYYY-MM-DD")
	}
	if end.Before(start) {
		return reportingWindow{}, fieldErr("period_end", "must not precede period_start")
	}
	if window.DateBasis == "" {
		window.DateBasis = "document_date"
	}
	if window.DateBasis != "document_date" && window.DateBasis != "tax_date" {
		return reportingWindow{}, fieldErr("date_basis", "must be document_date or tax_date")
	}
	return window, nil
}

func (f ExportFilter) Normalized(now time.Time, defaultTimeZone string) (ExportFilter, error) {
	f.SchemaVersion, f.Granularity = strings.TrimSpace(f.SchemaVersion), strings.TrimSpace(f.Granularity)
	window, err := normalizeReportingWindow(reportingWindow{
		PeriodStart: f.PeriodStart, PeriodEnd: f.PeriodEnd, DateBasis: f.DateBasis, TimeZone: f.TimeZone,
	}, now, defaultTimeZone, exportFieldError)
	if err != nil {
		return f, err
	}
	f.PeriodStart, f.PeriodEnd, f.DateBasis, f.TimeZone = window.PeriodStart, window.PeriodEnd, window.DateBasis, window.TimeZone
	if f.SchemaVersion == "" {
		f.SchemaVersion = ExportSchemaVersion
	}
	if f.SchemaVersion != ExportSchemaVersion {
		return f, exportFieldError("schema_version", "must be 1.0")
	}
	if f.Granularity == "" {
		f.Granularity = "document_and_lines"
	}
	if f.Granularity != "document_and_lines" {
		return f, exportFieldError("granularity", "must be document_and_lines")
	}
	if len(f.DocumentTypes) == 0 {
		f.DocumentTypes = []string{"expense", "invoice", "credit_note", "debit_note"}
	}
	if len(f.Statuses) == 0 {
		f.Statuses = []string{"approved", "issued"}
	}
	var errType, errStatus error
	f.DocumentTypes, errType = normalizedExportValues(f.DocumentTypes, map[string]bool{"expense": true, "invoice": true, "credit_note": true, "debit_note": true})
	f.Statuses, errStatus = normalizedExportValues(f.Statuses, map[string]bool{"approved": true, "issued": true})
	if errType != nil {
		return f, exportFieldError("document_types", "contains an unsupported document type")
	}
	if errStatus != nil {
		return f, exportFieldError("statuses", "contains an unsupported status")
	}
	if f.IncludeInternalNotes && !f.ConfirmInternalNotes {
		return f, exportFieldError("confirm_internal_notes", "must be true when internal notes are requested")
	}
	if !f.IncludeInternalNotes {
		f.ConfirmInternalNotes = false
	}
	return f, nil
}

func normalizedExportValues(values []string, allowed map[string]bool) ([]string, error) {
	unique := map[string]bool{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if !allowed[value] {
			return nil, ErrExportInvalid
		}
		unique[value] = true
	}
	result := make([]string, 0, len(unique))
	for value := range unique {
		result = append(result, value)
	}
	sort.Strings(result)
	return result, nil
}

func exportFieldError(field, message string) error {
	return fmt.Errorf("%w: %s %s", ErrExportInvalid, field, message)
}

func (f ExportFilter) Includes(documentType, status string) bool {
	return containsExportValue(f.DocumentTypes, documentType) && containsExportValue(f.Statuses, status)
}

func containsExportValue(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func (f ExportFilter) FiltersJSON() string {
	type filtersJSON struct {
		DocumentTypes        []string `json:"document_types"`
		Statuses             []string `json:"statuses"`
		Granularity          string   `json:"granularity"`
		IncludeInternalNotes bool     `json:"include_internal_notes"`
	}
	value, _ := json.Marshal(filtersJSON{f.DocumentTypes, f.Statuses, f.Granularity, f.IncludeInternalNotes})
	return string(value)
}

type ExportExpense struct {
	DocumentID             string `json:"document_id"`
	DocumentNumber         string `json:"document_number"`
	DocumentDate           string `json:"document_date"`
	SupplierName           string `json:"supplier_name"`
	SupplierTaxID          string `json:"supplier_tax_id"`
	SupplierBranch         string `json:"supplier_branch"`
	Project                string `json:"project,omitempty"`
	TaxableBaseSatang      int64  `json:"taxable_base_satang,string"`
	VATSatang              int64  `json:"vat_satang,string"`
	GrossSatang            int64  `json:"gross_satang,string"`
	OutstandingSatang      int64  `json:"outstanding_satang,string"`
	Category               string `json:"category,omitempty"`
	SupplierDocumentNumber string `json:"supplier_document_number,omitempty"`
	InternalReference      string `json:"internal_reference,omitempty"`
	Status                 string `json:"status"`
	Remarks                string `json:"remarks,omitempty"`
	InternalNotes          string `json:"internal_notes,omitempty"`
}

type ExportSale struct {
	DocumentID           string `json:"document_id"`
	DocumentNumber       string `json:"document_number"`
	DocumentType         string `json:"document_type"`
	IssueDate            string `json:"issue_date"`
	TaxDate              string `json:"tax_date,omitempty"`
	Customer             string `json:"customer"`
	CustomerTaxID        string `json:"customer_tax_id"`
	CustomerBranch       string `json:"customer_branch"`
	Project              string `json:"project,omitempty"`
	SourceDocumentNumber string `json:"source_document_number,omitempty"`
	Status               string `json:"status"`
	SubtotalSatang       int64  `json:"subtotal_satang,string"`
	DiscountSatang       int64  `json:"discount_satang,string"`
	TaxableBaseSatang    int64  `json:"taxable_base_satang,string"`
	VATSatang            int64  `json:"vat_satang,string"`
	GrossSatang          int64  `json:"gross_satang,string"`
	WithholdingSatang    int64  `json:"withholding_satang,string"`
	NetDueSatang         int64  `json:"net_due_satang,string"`
	ReceivedSatang       int64  `json:"received_satang,string"`
	OutstandingSatang    int64  `json:"outstanding_satang,string"`
	AdjustmentSign       int    `json:"adjustment_sign"`
	AdjustmentReason     string `json:"adjustment_reason,omitempty"`
}

type ExportExpenseLine struct {
	DocumentID        string `json:"document_id"`
	DocumentNumber    string `json:"document_number"`
	LineNumber        int    `json:"line_number"`
	Description       string `json:"description"`
	LinkedPONumber    string `json:"linked_po_number,omitempty"`
	Category          string `json:"category,omitempty"`
	AccountMapping    string `json:"account_mapping,omitempty"`
	TaxableBaseSatang int64  `json:"taxable_base_satang,string"`
	VATSatang         int64  `json:"vat_satang,string"`
	GrossSatang       int64  `json:"gross_satang,string"`
}

type ExportPayment struct {
	PaymentID         string `json:"payment_id"`
	PaymentDate       string `json:"payment_date"`
	Direction         string `json:"direction"`
	Method            string `json:"method"`
	DocumentID        string `json:"document_id"`
	DocumentNumber    string `json:"document_number"`
	CashSatang        int64  `json:"cash_satang,string"`
	WithholdingSatang int64  `json:"withholding_satang,string"`
	PaymentReference  string `json:"payment_reference,omitempty"`
	ReversedPaymentID string `json:"reversed_payment_id,omitempty"`
}

type ExportTax struct {
	DocumentID                 string `json:"document_id"`
	DocumentNumber             string `json:"document_number"`
	DocumentType               string `json:"document_type"`
	ComponentNumber            int    `json:"component_number"`
	TaxInvoiceNumber           string `json:"tax_invoice_number,omitempty"`
	TaxInvoiceDate             string `json:"tax_invoice_date,omitempty"`
	CounterpartyTaxID          string `json:"counterparty_tax_id"`
	CounterpartyBranch         string `json:"counterparty_branch"`
	TaxTreatment               string `json:"tax_treatment"`
	TaxableBaseSatang          int64  `json:"taxable_base_satang,string"`
	VATRateBasisPoints         int64  `json:"vat_rate_basis_points,string"`
	VATSatang                  int64  `json:"vat_satang,string"`
	WithholdingBaseSatang      int64  `json:"withholding_base_satang,string"`
	WithholdingRateBasisPoints int64  `json:"withholding_rate_basis_points,string"`
	WithholdingSatang          int64  `json:"withholding_satang,string"`
}

type ExportSummary struct {
	Measure      string `json:"measure"`
	DateBasis    string `json:"date_basis"`
	Count        int    `json:"count"`
	AmountSatang int64  `json:"amount_satang,string"`
	Currency     string `json:"currency"`
}

type ExportMetadata struct {
	CompanyID        string    `json:"company_id"`
	CompanyLegalName string    `json:"company_legal_name"`
	CompanyTaxID     string    `json:"company_tax_id"`
	GeneratedAt      time.Time `json:"generated_at"`
	SourceTimestamp  time.Time `json:"source_timestamp"`
	SourceRevision   string    `json:"source_revision"`
}

type ExportData struct {
	Filter       ExportFilter        `json:"filter"`
	Metadata     ExportMetadata      `json:"metadata"`
	Expenses     []ExportExpense     `json:"expenses"`
	Sales        []ExportSale        `json:"sales"`
	ExpenseLines []ExportExpenseLine `json:"expense_lines"`
	Payments     []ExportPayment     `json:"payments"`
	Tax          []ExportTax         `json:"tax"`
	Summary      []ExportSummary     `json:"summary"`
}

type ExportManifestEntry struct {
	Key   string
	Value string
}

func (d ExportData) RowCounts() map[string]int {
	counts := map[string]int{
		"ExpenseReport": len(d.Expenses), "Sales": len(d.Sales), "ExpenseLines": len(d.ExpenseLines),
		"Payments": len(d.Payments), "Tax": len(d.Tax), "Summary": len(d.Summary),
	}
	counts["Manifest"] = len(d.manifestEntries(counts))
	return counts
}

func (d ExportData) ManifestEntries() []ExportManifestEntry {
	return d.manifestEntries(d.RowCounts())
}

func (d ExportData) manifestEntries(counts map[string]int) []ExportManifestEntry {
	entries := []ExportManifestEntry{
		{Key: "Schema version", Value: ExportSchemaVersion}, {Key: "Exporter version", Value: ExporterVersion},
		{Key: "Company ID", Value: d.Metadata.CompanyID}, {Key: "Company legal name", Value: d.Metadata.CompanyLegalName}, {Key: "Company tax ID", Value: d.Metadata.CompanyTaxID},
		{Key: "Period start", Value: d.Filter.PeriodStart}, {Key: "Period end", Value: d.Filter.PeriodEnd}, {Key: "Date basis", Value: d.Filter.DateBasis},
		{Key: "Time zone", Value: d.Filter.TimeZone}, {Key: "Filters", Value: d.Filter.FiltersJSON()},
		{Key: "Generated at", Value: d.Metadata.GeneratedAt.UTC().Format(time.RFC3339)}, {Key: "Source-data timestamp", Value: d.Metadata.SourceTimestamp.UTC().Format(time.RFC3339)},
		{Key: "Source revision", Value: d.Metadata.SourceRevision},
	}
	for _, sheet := range ExportSheets[:6] {
		entries = append(entries, ExportManifestEntry{Key: "Row count: " + sheet, Value: fmt.Sprintf("%d", counts[sheet])})
	}
	return append(entries, ExportManifestEntry{Key: "Row count: Manifest", Value: fmt.Sprintf("%d", len(entries)+1)})
}

func (d ExportData) Validate() error {
	if d.Filter.SchemaVersion != ExportSchemaVersion || d.Metadata.CompanyID == "" || d.Metadata.SourceRevision == "" {
		return fmt.Errorf("%w: incomplete export metadata", ErrExportInvalid)
	}
	for sheet, count := range d.RowCounts() {
		if count > MaxExportRows {
			return fmt.Errorf("%w: %s has %d rows (maximum %d)", ErrExportTooLarge, sheet, count, MaxExportRows)
		}
	}
	type totals struct{ base, vat, gross int64 }
	lines := map[string]totals{}
	for _, line := range d.ExpenseLines {
		value := lines[line.DocumentID]
		var err error
		if value.base, err = addExportAmount(value.base, line.TaxableBaseSatang); err != nil {
			return err
		}
		if value.vat, err = addExportAmount(value.vat, line.VATSatang); err != nil {
			return err
		}
		if value.gross, err = addExportAmount(value.gross, line.GrossSatang); err != nil {
			return err
		}
		lines[line.DocumentID] = value
	}
	for _, expense := range d.Expenses {
		value := lines[expense.DocumentID]
		if value.base != expense.TaxableBaseSatang || value.vat != expense.VATSatang || value.gross != expense.GrossSatang {
			return fmt.Errorf("%w: expense %s does not reconcile with its lines", ErrExportInvalid, expense.DocumentID)
		}
	}
	if len(lines) != len(d.Expenses) {
		return fmt.Errorf("%w: expense lines contain an unrecognized document", ErrExportInvalid)
	}
	expected, err := CalculateExportSummary(d)
	if err != nil {
		return err
	}
	if len(d.Summary) != len(expected) {
		return fmt.Errorf("%w: summary row count does not reconcile", ErrExportInvalid)
	}
	for index := range expected {
		if d.Summary[index] != expected[index] {
			return fmt.Errorf("%w: summary row %d does not reconcile", ErrExportInvalid, index+1)
		}
	}
	return nil
}

func CalculateExportSummary(d ExportData) ([]ExportSummary, error) {
	var salesGross, expenseGross, incoming, outgoing, withholding, receivable, payable int64
	var incomingCount, outgoingCount, withholdingCount int
	add := func(target *int64, value int64) error {
		var err error
		*target, err = addExportAmount(*target, value)
		return err
	}
	for _, row := range d.Sales {
		if err := add(&salesGross, row.GrossSatang); err != nil {
			return nil, err
		}
		if err := add(&receivable, row.OutstandingSatang); err != nil {
			return nil, err
		}
	}
	for _, row := range d.Expenses {
		if err := add(&expenseGross, row.GrossSatang); err != nil {
			return nil, err
		}
		if err := add(&payable, row.OutstandingSatang); err != nil {
			return nil, err
		}
	}
	for _, row := range d.Payments {
		if row.Direction != "incoming" && row.Direction != "outgoing" {
			return nil, fmt.Errorf("%w: payment %s has invalid direction", ErrExportInvalid, row.PaymentID)
		}
		if row.CashSatang != 0 {
			target, count := &outgoing, &outgoingCount
			if row.Direction == "incoming" {
				target, count = &incoming, &incomingCount
			}
			if err := add(target, row.CashSatang); err != nil {
				return nil, err
			}
			*count++
		}
		if row.WithholdingSatang != 0 {
			if err := add(&withholding, row.WithholdingSatang); err != nil {
				return nil, err
			}
			withholdingCount++
		}
	}
	netCash, err := addExportAmount(incoming, -outgoing)
	if err != nil {
		return nil, err
	}
	return []ExportSummary{
		{Measure: "Issued sales", DateBasis: d.Filter.DateBasis, Count: len(d.Sales), AmountSatang: salesGross, Currency: "THB"},
		{Measure: "Approved expenses", DateBasis: "document_date", Count: len(d.Expenses), AmountSatang: expenseGross, Currency: "THB"},
		{Measure: "Incoming cash", DateBasis: "payment_date", Count: incomingCount, AmountSatang: incoming, Currency: "THB"},
		{Measure: "Outgoing cash", DateBasis: "payment_date", Count: outgoingCount, AmountSatang: outgoing, Currency: "THB"},
		{Measure: "Net cash movement", DateBasis: "payment_date", Count: len(d.Payments), AmountSatang: netCash, Currency: "THB"},
		{Measure: "Confirmed withholding", DateBasis: "payment_date", Count: withholdingCount, AmountSatang: withholding, Currency: "THB"},
		{Measure: "Outstanding receivable", DateBasis: d.Filter.DateBasis, Count: len(d.Sales), AmountSatang: receivable, Currency: "THB"},
		{Measure: "Outstanding payable", DateBasis: "document_date", Count: len(d.Expenses), AmountSatang: payable, Currency: "THB"},
	}, nil
}

func addSatang(left, right int64, kind error) (int64, error) {
	result := left + right
	if (right > 0 && result < left) || (right < 0 && result > left) {
		return 0, fmt.Errorf("%w: monetary total overflows satang", kind)
	}
	return result, nil
}

func subSatang(left, right int64, kind error) (int64, error) {
	result := left - right
	if (right > 0 && result > left) || (right < 0 && result < left) {
		return 0, fmt.Errorf("%w: monetary total overflows satang", kind)
	}
	return result, nil
}

func addExportAmount(left, right int64) (int64, error) {
	return addSatang(left, right, ErrExportInvalid)
}

type ExportPreview struct {
	CompanyID    string          `json:"company_id"`
	CompanyName  string          `json:"company_legal_name"`
	CompanyTaxID string          `json:"company_tax_id"`
	Filter       ExportFilter    `json:"filter"`
	RowCounts    map[string]int  `json:"row_counts"`
	Summary      []ExportSummary `json:"summary"`
	Worksheets   []string        `json:"worksheets"`
	Reconciled   bool            `json:"reconciled"`
	Exclusions   []string        `json:"exclusions"`
}

type ExportJobStatus string

const (
	ExportQueued    ExportJobStatus = "queued"
	ExportRunning   ExportJobStatus = "running"
	ExportSucceeded ExportJobStatus = "succeeded"
	ExportFailed    ExportJobStatus = "failed"
)

type ExportJob struct {
	ID              string          `json:"id"`
	CompanyID       string          `json:"company_id"`
	RequesterID     string          `json:"requester_id"`
	Filter          ExportFilter    `json:"filter"`
	Status          ExportJobStatus `json:"status"`
	Filename        string          `json:"filename"`
	ChecksumSHA256  string          `json:"checksum_sha256,omitempty"`
	RowCounts       map[string]int  `json:"row_counts,omitempty"`
	Summary         []ExportSummary `json:"summary,omitempty"`
	SourceRevision  string          `json:"source_revision,omitempty"`
	SourceTimestamp time.Time       `json:"source_timestamp,omitempty"`
	GeneratedAt     time.Time       `json:"generated_at,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
	ExpiresAt       time.Time       `json:"expires_at"`
	DownloadedAt    time.Time       `json:"downloaded_at,omitempty"`
	Expired         bool            `json:"expired"`
	Error           string          `json:"error,omitempty"`
	WebURL          string          `json:"web_url"`
	ContentURL      string          `json:"content_url,omitempty"`
}

type ExportReader interface {
	ExportTimeZone(ctx context.Context, companyID string) (string, error)
	ReadExport(ctx context.Context, companyID string, filter ExportFilter) (ExportData, error)
}

type ExportRenderer interface {
	Render(ctx context.Context, data ExportData) ([]byte, error)
}

type ExportJobStore interface {
	FindExportJob(ctx context.Context, companyID string, key Idempotency) (ExportJob, bool, error)
	CreateExportJob(ctx context.Context, job ExportJob, event AuditEvent, key Idempotency) (ExportJob, error)
	StartExportJob(ctx context.Context, job ExportJob, event AuditEvent) error
	CompleteExportJob(ctx context.Context, job ExportJob, workbook []byte, event AuditEvent) error
	FailExportJob(ctx context.Context, job ExportJob, event AuditEvent) error
	ExportJob(ctx context.Context, companyID, id string) (ExportJob, error)
	DownloadExportJob(ctx context.Context, companyID, id string, event AuditEvent) (ExportJob, []byte, error)
	ExportAuditEvents(ctx context.Context, companyID, id string) ([]AuditEvent, error)
}

type AccountingExports struct {
	reader            ExportReader
	renderer          ExportRenderer
	jobs              ExportJobStore
	clock             Clock
	ids               IDGenerator
	generationMu      sync.Mutex
	activeGenerations map[string]struct{}
}

func NewAccountingExports(reader ExportReader, renderer ExportRenderer, jobs ExportJobStore, clock Clock, ids IDGenerator) *AccountingExports {
	return &AccountingExports{
		reader: reader, renderer: renderer, jobs: jobs, clock: clock, ids: ids,
		activeGenerations: map[string]struct{}{},
	}
}

func (s *AccountingExports) normalized(ctx context.Context, actor party.Actor, input ExportFilter, now time.Time) (ExportFilter, error) {
	defaultTimeZone := ""
	if input.TimeZone == "" || input.PeriodStart == "" && input.PeriodEnd == "" {
		var err error
		defaultTimeZone, err = s.reader.ExportTimeZone(ctx, actor.CompanyID)
		if err != nil {
			return ExportFilter{}, err
		}
	}
	return input.Normalized(now, defaultTimeZone)
}

func (s *AccountingExports) DefaultFilter(ctx context.Context, actor party.Actor) (ExportFilter, error) {
	if !actor.CanExport() {
		return ExportFilter{}, ErrExportPermission
	}
	return s.normalized(ctx, actor, ExportFilter{}, s.clock.Now())
}

func (s *AccountingExports) Preview(ctx context.Context, actor party.Actor, input ExportFilter) (ExportPreview, error) {
	if !actor.CanExport() {
		return ExportPreview{}, ErrExportPermission
	}
	filter, err := s.normalized(ctx, actor, input, s.clock.Now())
	if err != nil {
		return ExportPreview{}, err
	}
	data, err := s.reader.ReadExport(ctx, actor.CompanyID, filter)
	if err != nil {
		return ExportPreview{}, err
	}
	if err := data.Validate(); err != nil {
		return ExportPreview{}, err
	}
	return ExportPreview{
		CompanyID: data.Metadata.CompanyID, CompanyName: data.Metadata.CompanyLegalName, CompanyTaxID: data.Metadata.CompanyTaxID,
		Filter: filter, RowCounts: data.RowCounts(), Summary: data.Summary, Worksheets: append([]string(nil), ExportSheets...), Reconciled: true,
		Exclusions: []string{"Draft, submitted, rejected, void, quotation, receipt, and duplicate tax documents", "Purchase-order commitments", "Payment-account and bank details", "Internal notes unless explicitly requested and confirmed"},
	}, nil
}

func (s *AccountingExports) Create(ctx context.Context, actor party.Actor, input ExportFilter, idempotencyKey string) (ExportJob, error) {
	if !actor.CanExport() {
		return ExportJob{}, ErrExportPermission
	}
	now := s.clock.Now().UTC()
	filter, err := s.normalized(ctx, actor, input, now)
	if err != nil {
		return ExportJob{}, err
	}
	key := makeIdempotency(actor.CompanyID, idempotencyKey, "accounting.export.create", filter)
	if replay, ok, err := s.jobs.FindExportJob(ctx, actor.CompanyID, key); err != nil || ok {
		if err != nil {
			return replay, err
		}
		return s.resumeExport(ctx, actor, replay, key, now)
	}
	id, err := s.ids.NewID()
	if err != nil {
		return ExportJob{}, fmt.Errorf("generate export ID: %w", err)
	}
	job := ExportJob{
		ID: id, CompanyID: actor.CompanyID, RequesterID: actor.UserID, Filter: filter, Status: ExportQueued,
		Filename:  "accountant-export-" + filter.PeriodStart + "-to-" + filter.PeriodEnd + ".xlsx",
		CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(24 * time.Hour), WebURL: "/exports/" + id,
	}
	event, err := s.exportAudit(actor, job, "export.create", "", key.Key, now)
	if err != nil {
		return ExportJob{}, err
	}
	job, err = s.jobs.CreateExportJob(ctx, job, event, key)
	if err != nil {
		return job, err
	}
	if job.ID != id {
		return s.resumeExport(ctx, actor, job, key, now)
	}
	return s.generateExport(ctx, actor, job, key, now)
}

func (s *AccountingExports) resumeExport(ctx context.Context, actor party.Actor, job ExportJob, key Idempotency, now time.Time) (ExportJob, error) {
	job.Expired = !now.Before(job.ExpiresAt)
	if s.generationActive(job) {
		return job, nil
	}
	switch job.Status {
	case ExportQueued:
		return s.generateExport(ctx, actor, job, key, now)
	case ExportRunning:
		failed := failedExportJob(job, now)
		event, err := s.exportAudit(actor, failed, "export.failed", "generation interrupted", key.Key, failed.UpdatedAt)
		if err == nil {
			err = s.jobs.FailExportJob(ctx, failed, event)
		}
		if errors.Is(err, ErrConflict) {
			return s.currentExportJob(ctx, job.CompanyID, job.ID, now)
		}
		return failed, err
	default:
		return job, nil
	}
}

func (s *AccountingExports) generationActive(job ExportJob) bool {
	s.generationMu.Lock()
	defer s.generationMu.Unlock()
	_, active := s.activeGenerations[job.CompanyID+"/"+job.ID]
	return active
}

func (s *AccountingExports) claimGeneration(job ExportJob) (string, bool) {
	key := job.CompanyID + "/" + job.ID
	s.generationMu.Lock()
	defer s.generationMu.Unlock()
	if _, active := s.activeGenerations[key]; active {
		return key, false
	}
	s.activeGenerations[key] = struct{}{}
	return key, true
}

func (s *AccountingExports) releaseGeneration(key string) {
	s.generationMu.Lock()
	defer s.generationMu.Unlock()
	delete(s.activeGenerations, key)
}

func (s *AccountingExports) generateExport(ctx context.Context, actor party.Actor, job ExportJob, key Idempotency, generatedAt time.Time) (ExportJob, error) {
	generationKey, claimed := s.claimGeneration(job)
	if !claimed {
		return s.currentExportJob(ctx, job.CompanyID, job.ID, generatedAt)
	}
	defer s.releaseGeneration(generationKey)
	started := job
	started.Status, started.UpdatedAt = ExportRunning, s.clock.Now().UTC()
	event, err := s.exportAudit(actor, started, "export.generate_started", "", key.Key, started.UpdatedAt)
	if err == nil {
		err = s.jobs.StartExportJob(ctx, started, event)
	}
	if errors.Is(err, ErrConflict) {
		return s.currentExportJob(ctx, job.CompanyID, job.ID, generatedAt)
	}
	if err != nil {
		return job, err
	}
	job = started
	data, err := s.reader.ReadExport(ctx, actor.CompanyID, job.Filter)
	if err == nil {
		data.Metadata.GeneratedAt = generatedAt
		err = data.Validate()
	}
	var workbook []byte
	if err == nil {
		workbook, err = s.renderer.Render(ctx, data)
	}
	if err == nil {
		checksum := sha256.Sum256(workbook)
		job.Status, job.UpdatedAt = ExportSucceeded, s.clock.Now().UTC()
		job.GeneratedAt, job.SourceTimestamp, job.SourceRevision = generatedAt, data.Metadata.SourceTimestamp, data.Metadata.SourceRevision
		job.RowCounts, job.Summary = data.RowCounts(), data.Summary
		job.ChecksumSHA256, job.ContentURL = hex.EncodeToString(checksum[:]), "/api/v1/exports/"+job.ID+"/content"
		event, err = s.exportAudit(actor, job, "export.generated", "", key.Key, job.UpdatedAt)
		if err == nil {
			err = s.jobs.CompleteExportJob(ctx, job, workbook, event)
		}
	}
	if err == nil {
		return job, nil
	}
	job = failedExportJob(job, s.clock.Now().UTC())
	failureEvent, auditErr := s.exportAudit(actor, job, "export.failed", "generation failed", key.Key, job.UpdatedAt)
	persistenceCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if auditErr == nil {
		auditErr = s.jobs.FailExportJob(persistenceCtx, job, failureEvent)
	}
	if errors.Is(auditErr, ErrConflict) {
		current, loadErr := s.currentExportJob(persistenceCtx, job.CompanyID, job.ID, generatedAt)
		return current, errors.Join(err, loadErr)
	}
	if auditErr != nil {
		err = errors.Join(err, auditErr)
	}
	return job, err
}

func failedExportJob(job ExportJob, now time.Time) ExportJob {
	job.Status, job.UpdatedAt, job.Error = ExportFailed, now, "Workbook generation failed. Review the export filters and try again."
	job.ChecksumSHA256, job.RowCounts, job.Summary = "", nil, nil
	job.SourceRevision, job.SourceTimestamp, job.GeneratedAt, job.ContentURL = "", time.Time{}, time.Time{}, ""
	return job
}

func (s *AccountingExports) currentExportJob(ctx context.Context, companyID, id string, now time.Time) (ExportJob, error) {
	job, err := s.jobs.ExportJob(ctx, companyID, id)
	if err == nil {
		job.Expired = !now.Before(job.ExpiresAt)
	}
	return job, err
}

func (s *AccountingExports) Get(ctx context.Context, actor party.Actor, id string) (ExportJob, error) {
	if !actor.CanExport() {
		return ExportJob{}, ErrExportPermission
	}
	job, err := s.jobs.ExportJob(ctx, actor.CompanyID, strings.TrimSpace(id))
	if err == nil {
		job.Expired = !s.clock.Now().UTC().Before(job.ExpiresAt)
	}
	return job, err
}

func (s *AccountingExports) Download(ctx context.Context, actor party.Actor, id string) (ExportJob, []byte, error) {
	if !actor.CanExport() {
		return ExportJob{}, nil, ErrExportPermission
	}
	job, err := s.jobs.ExportJob(ctx, actor.CompanyID, strings.TrimSpace(id))
	if err != nil {
		return ExportJob{}, nil, err
	}
	now := s.clock.Now().UTC()
	if !now.Before(job.ExpiresAt) {
		return job, nil, ErrExportExpired
	}
	if job.Status != ExportSucceeded {
		return job, nil, ErrExportNotReady
	}
	event, err := s.exportAudit(actor, job, "export.downloaded", "", "", now)
	if err != nil {
		return job, nil, err
	}
	return s.jobs.DownloadExportJob(ctx, actor.CompanyID, id, event)
}

func (s *AccountingExports) Audit(ctx context.Context, actor party.Actor, id string) ([]AuditEvent, error) {
	if !actor.CanExport() {
		return nil, ErrExportPermission
	}
	if _, err := s.jobs.ExportJob(ctx, actor.CompanyID, id); err != nil {
		return nil, err
	}
	return s.jobs.ExportAuditEvents(ctx, actor.CompanyID, id)
}

func (s *AccountingExports) exportAudit(actor party.Actor, job ExportJob, action, reason, requestID string, occurredAt time.Time) (AuditEvent, error) {
	id, err := s.ids.NewID()
	if err != nil {
		return AuditEvent{}, fmt.Errorf("generate export audit ID: %w", err)
	}
	userID, agentID := ActorContext(actor)
	return AuditEvent{
		ID: id, CompanyID: actor.CompanyID, AggregateType: "export_job", AggregateID: job.ID, Action: action,
		ActorUserID: userID, AgentID: agentID, RequestID: requestID, Reason: reason,
		After: MaterialState{Status: expenseStatus(job.Status), DocumentNumber: job.Filename}, OccurredAt: occurredAt,
	}, nil
}

func expenseStatus(status ExportJobStatus) expense.Status {
	return expense.Status(status)
}
