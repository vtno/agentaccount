package accounting

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"agentaccount/party"
)

var (
	ErrDashboardPermission = errors.New("dashboard permission denied")
	ErrDashboardInvalid    = errors.New("invalid dashboard filter")
)

var defaultDashboardDisclaimers = []string{
	"Issued sales minus approved expenses is not profit or taxable income.",
	"Incoming minus outgoing cash movement is not a bank balance.",
	"Open purchase-order commitments are tracked separately and never added to approved expenses.",
	"Supplier bills do not record due dates in the MVP; review unpaid bills under Outstanding payables.",
}

// DashboardFilter selects the reporting period, date basis, and company time zone.
type DashboardFilter struct {
	PeriodStart string `json:"period_start"`
	PeriodEnd   string `json:"period_end"`
	DateBasis   string `json:"date_basis"`
	TimeZone    string `json:"time_zone"`
}

func dashboardFieldError(field, message string) error {
	return fmt.Errorf("%w: %s %s", ErrDashboardInvalid, field, message)
}

// Normalized validates and fills default period, date basis, and time zone values.
func (f DashboardFilter) Normalized(now time.Time, defaultTimeZone string) (DashboardFilter, string, error) {
	periodStart, periodEnd, dateBasis, timeZone, asOfDate, err := normalizeReportingWindow(
		f.PeriodStart, f.PeriodEnd, f.DateBasis, f.TimeZone, now, defaultTimeZone, dashboardFieldError,
	)
	if err != nil {
		return f, "", err
	}
	return DashboardFilter{
		PeriodStart: periodStart,
		PeriodEnd:   periodEnd,
		DateBasis:   dateBasis,
		TimeZone:    timeZone,
	}, asOfDate, nil
}

// ExportFilter returns the matching default accountant XLSX export filter for this dashboard window.
func (f DashboardFilter) ExportFilter() ExportFilter {
	return ExportFilter{
		PeriodStart:   f.PeriodStart,
		PeriodEnd:     f.PeriodEnd,
		DateBasis:     f.DateBasis,
		TimeZone:      f.TimeZone,
		DocumentTypes: []string{"credit_note", "debit_note", "expense", "invoice"},
		Statuses:      []string{"approved", "issued"},
		SchemaVersion: ExportSchemaVersion,
		Granularity:   "document_and_lines",
	}
}

// DashboardMetadata identifies the company snapshot and reporting timestamp.
type DashboardMetadata struct {
	CompanyID        string    `json:"company_id"`
	CompanyLegalName string    `json:"company_legal_name"`
	CompanyTaxID     string    `json:"company_tax_id"`
	Currency         string    `json:"currency"`
	AsOfDate         string    `json:"as_of_date"`
	SourceTimestamp  time.Time `json:"source_timestamp"`
	SourceRevision   string    `json:"source_revision"`
}

// DashboardSalesMeasure summarizes issued invoices and signed sales adjustments.
type DashboardSalesMeasure struct {
	DateBasis                 string   `json:"date_basis"`
	DocumentStates            []string `json:"document_states"`
	DocumentTypes             []string `json:"document_types"`
	Count                     int      `json:"count"`
	InvoiceCount              int      `json:"invoice_count"`
	CreditNoteCount           int      `json:"credit_note_count"`
	DebitNoteCount            int      `json:"debit_note_count"`
	TaxableBaseSatang         int64    `json:"taxable_base_satang,string"`
	VATSatang                 int64    `json:"vat_satang,string"`
	GrossSatang               int64    `json:"gross_satang,string"`
	ExpectedWithholdingSatang int64    `json:"expected_withholding_satang,string"`
}

// DashboardExpenseMeasure summarizes approved supplier expenses.
type DashboardExpenseMeasure struct {
	DateBasis                 string   `json:"date_basis"`
	DocumentStates            []string `json:"document_states"`
	Count                     int      `json:"count"`
	TaxableBaseSatang         int64    `json:"taxable_base_satang,string"`
	VATSatang                 int64    `json:"vat_satang,string"`
	GrossSatang               int64    `json:"gross_satang,string"`
	ExpectedWithholdingSatang int64    `json:"expected_withholding_satang,string"`
}

// DashboardCashMeasure summarizes actual payment and reversal allocations in the period.
type DashboardCashMeasure struct {
	DateBasis                          string `json:"date_basis"`
	IncomingCount                      int    `json:"incoming_count"`
	IncomingCashSatang                 int64  `json:"incoming_cash_satang,string"`
	IncomingConfirmedWithholdingSatang int64  `json:"incoming_confirmed_withholding_satang,string"`
	OutgoingCount                      int    `json:"outgoing_count"`
	OutgoingCashSatang                 int64  `json:"outgoing_cash_satang,string"`
	OutgoingConfirmedWithholdingSatang int64  `json:"outgoing_confirmed_withholding_satang,string"`
	PaymentAllocationCount             int    `json:"payment_allocation_count"`
	NetCashMovementSatang              int64  `json:"net_cash_movement_satang,string"`
	ConfirmedWithholdingCount          int    `json:"confirmed_withholding_count"`
	ConfirmedWithholdingSatang         int64  `json:"confirmed_withholding_satang,string"`
}

// DashboardBalanceMeasure separates gross, cash settled, withholding, and remaining balances.
type DashboardBalanceMeasure struct {
	DateBasis                    string   `json:"date_basis"`
	DocumentStates               []string `json:"document_states"`
	DocumentCount                int      `json:"document_count"`
	OpenDocumentCount            int      `json:"open_document_count"`
	GrossSatang                  int64    `json:"gross_satang,string"`
	CashSettledSatang            int64    `json:"cash_settled_satang,string"`
	ExpectedWithholdingSatang    int64    `json:"expected_withholding_satang,string"`
	ConfirmedWithholdingSatang   int64    `json:"confirmed_withholding_satang,string"`
	OutstandingCashSatang        int64    `json:"outstanding_cash_satang,string"`
	OutstandingWithholdingSatang int64    `json:"outstanding_withholding_satang,string"`
	OutstandingTotalSatang       int64    `json:"outstanding_total_satang,string"`
}

// DashboardCommitmentMeasure tracks issued purchase orders separately from approved expenses.
type DashboardCommitmentMeasure struct {
	DateBasis            string   `json:"date_basis"`
	DocumentStates       []string `json:"document_states"`
	ExcludedFromExpenses bool     `json:"excluded_from_expenses"`
	Count                int      `json:"count"`
	LinkedBillCount      int      `json:"linked_bill_count"`
	TaxableBaseSatang    int64    `json:"taxable_base_satang,string"`
	VATSatang            int64    `json:"vat_satang,string"`
	GrossSatang          int64    `json:"gross_satang,string"`
	NetSatang            int64    `json:"net_satang,string"`
}

// DashboardMeasures holds all period reporting figures with explicit date bases.
type DashboardMeasures struct {
	IssuedSales             DashboardSalesMeasure      `json:"issued_sales"`
	ApprovedExpenses        DashboardExpenseMeasure    `json:"approved_expenses"`
	CashMovement            DashboardCashMeasure       `json:"cash_movement"`
	OutstandingReceivables  DashboardBalanceMeasure    `json:"outstanding_receivables"`
	OutstandingPayables     DashboardBalanceMeasure    `json:"outstanding_payables"`
	OpenPurchaseCommitments DashboardCommitmentMeasure `json:"open_purchase_commitments"`
}

// DashboardTrendBucket aggregates sales, approved expenses, and cash movement for one bucket.
type DashboardTrendBucket struct {
	Bucket                 string `json:"bucket"`
	IssuedSalesSatang      int64  `json:"issued_sales_satang,string"`
	ApprovedExpensesSatang int64  `json:"approved_expenses_satang,string"`
	IncomingCashSatang     int64  `json:"incoming_cash_satang,string"`
	OutgoingCashSatang     int64  `json:"outgoing_cash_satang,string"`
	NetCashMovementSatang  int64  `json:"net_cash_movement_satang,string"`
}

// DashboardTrend contains chronologically ordered activity buckets within the selected period.
type DashboardTrend struct {
	Granularity string                 `json:"granularity"`
	Buckets     []DashboardTrendBucket `json:"buckets"`
}

// DashboardQueueItem describes a draft document needing completion or review.
type DashboardQueueItem struct {
	RecordType       string `json:"record_type"`
	ID               string `json:"id"`
	DocumentNumber   string `json:"document_number,omitempty"`
	CounterpartyName string `json:"counterparty_name"`
	DocumentDate     string `json:"document_date"`
	Status           string `json:"status"`
	GrossSatang      int64  `json:"gross_satang,string"`
	WebURL           string `json:"web_url"`
}

// DashboardDraftQueue lists company-wide drafts across expenses, purchase orders, and sales.
type DashboardDraftQueue struct {
	TotalCount         int                  `json:"total_count"`
	ExpenseCount       int                  `json:"expense_count"`
	PurchaseOrderCount int                  `json:"purchase_order_count"`
	SalesCount         int                  `json:"sales_count"`
	Items              []DashboardQueueItem `json:"items"`
}

// DashboardExpenseQueueItem describes a submitted supplier expense waiting for approval.
type DashboardExpenseQueueItem struct {
	ID                     string `json:"id"`
	SupplierDocumentNumber string `json:"supplier_document_number"`
	SupplierName           string `json:"supplier_name"`
	DocumentDate           string `json:"document_date"`
	GrossSatang            int64  `json:"gross_satang,string"`
	WebURL                 string `json:"web_url"`
}

// DashboardExpenseQueue summarizes submitted expenses awaiting approver review.
type DashboardExpenseQueue struct {
	TotalCount       int                         `json:"total_count"`
	TotalGrossSatang int64                       `json:"total_gross_satang,string"`
	Items            []DashboardExpenseQueueItem `json:"items"`
}

// DashboardOverdueItem describes an issued customer invoice past its due date with a remaining balance.
type DashboardOverdueItem struct {
	ID                string `json:"id"`
	DocumentNumber    string `json:"document_number"`
	CustomerName      string `json:"customer_name"`
	DocumentDate      string `json:"document_date"`
	DueDate           string `json:"due_date"`
	DaysOverdue       int    `json:"days_overdue"`
	GrossSatang       int64  `json:"gross_satang,string"`
	OutstandingSatang int64  `json:"outstanding_satang,string"`
	WebURL            string `json:"web_url"`
}

// DashboardOverdueQueue summarizes overdue issued customer invoices as of AsOfDate.
type DashboardOverdueQueue struct {
	TotalCount             int                    `json:"total_count"`
	TotalOutstandingSatang int64                  `json:"total_outstanding_satang,string"`
	Items                  []DashboardOverdueItem `json:"items"`
}

// DashboardExportItem summarizes one recent accountant XLSX export job.
type DashboardExportItem struct {
	ID          string          `json:"id"`
	Status      ExportJobStatus `json:"status"`
	PeriodStart string          `json:"period_start"`
	PeriodEnd   string          `json:"period_end"`
	DateBasis   string          `json:"date_basis"`
	Filename    string          `json:"filename"`
	CreatedAt   time.Time       `json:"created_at"`
	ExpiresAt   time.Time       `json:"expires_at"`
	Expired     bool            `json:"expired"`
	WebURL      string          `json:"web_url"`
	CanDownload bool            `json:"can_download"`
}

// DashboardExportQueue lists recent export jobs for export-authorized roles.
type DashboardExportQueue struct {
	TotalCount int                   `json:"total_count"`
	Items      []DashboardExportItem `json:"items"`
}

// DashboardQueues groups company-wide operational queues as of AsOfDate.
type DashboardQueues struct {
	AsOfDate               string                `json:"as_of_date"`
	Drafts                 DashboardDraftQueue   `json:"drafts"`
	ExpensesAwaitingReview DashboardExpenseQueue `json:"expenses_awaiting_review"`
	OverdueInvoices        DashboardOverdueQueue `json:"overdue_invoices"`
	RecentExports          *DashboardExportQueue `json:"recent_exports,omitempty"`
}

// Dashboard is the reconciled overview report returned to API, CLI, and web interfaces.
type Dashboard struct {
	Metadata      DashboardMetadata `json:"metadata"`
	Filter        DashboardFilter   `json:"filter"`
	Measures      DashboardMeasures `json:"measures"`
	ExportSummary []ExportSummary   `json:"export_summary"`
	Trend         DashboardTrend    `json:"trend"`
	Queues        DashboardQueues   `json:"queues"`
	Disclaimers   []string          `json:"disclaimers"`
}

// DashboardTrendGranularity selects day, month, or year bucketing from the inclusive range span.
func DashboardTrendGranularity(periodStart, periodEnd string) (string, error) {
	start, err := time.Parse("2006-01-02", periodStart)
	if err != nil {
		return "", dashboardFieldError("period_start", "must be YYYY-MM-DD")
	}
	end, err := time.Parse("2006-01-02", periodEnd)
	if err != nil {
		return "", dashboardFieldError("period_end", "must be YYYY-MM-DD")
	}
	if end.Before(start) {
		return "", dashboardFieldError("period_end", "must not precede period_start")
	}
	days := int(end.Sub(start)/(24*time.Hour)) + 1
	switch {
	case days <= 62:
		return "day", nil
	case days <= 1095:
		return "month", nil
	default:
		return "year", nil
	}
}

// DashboardTrendBucketKey maps a YYYY-MM-DD date string onto its trend bucket key.
func DashboardTrendBucketKey(date, granularity string) string {
	switch granularity {
	case "day":
		if len(date) >= 10 {
			return date[:10]
		}
	case "month":
		if len(date) >= 7 {
			return date[:7]
		}
	case "year":
		if len(date) >= 4 {
			return date[:4]
		}
	}
	return date
}

// Validate checks internal arithmetic and export-summary reconciliation invariants.
func (d Dashboard) Validate() error {
	if strings.TrimSpace(d.Metadata.CompanyID) == "" {
		return fmt.Errorf("%w: missing company_id", ErrDashboardInvalid)
	}
	if d.Metadata.Currency != "THB" {
		return fmt.Errorf("%w: currency must be THB", ErrDashboardInvalid)
	}
	if strings.TrimSpace(d.Metadata.SourceRevision) == "" {
		return fmt.Errorf("%w: missing source_revision", ErrDashboardInvalid)
	}
	if !d.Measures.OpenPurchaseCommitments.ExcludedFromExpenses {
		return fmt.Errorf("%w: open purchase commitments must remain excluded from expenses", ErrDashboardInvalid)
	}
	cash := d.Measures.CashMovement
	netCash, err := addExportAmount(cash.IncomingCashSatang, -cash.OutgoingCashSatang)
	if err != nil || netCash != cash.NetCashMovementSatang {
		return fmt.Errorf("%w: cash movement net total does not reconcile", ErrDashboardInvalid)
	}
	withholding, err := addExportAmount(cash.IncomingConfirmedWithholdingSatang, cash.OutgoingConfirmedWithholdingSatang)
	if err != nil || withholding != cash.ConfirmedWithholdingSatang {
		return fmt.Errorf("%w: confirmed withholding does not reconcile", ErrDashboardInvalid)
	}
	if err := validateBalanceMeasure("receivables", d.Measures.OutstandingReceivables); err != nil {
		return err
	}
	if err := validateBalanceMeasure("payables", d.Measures.OutstandingPayables); err != nil {
		return err
	}
	if err := validateExportSummaryMatch(d); err != nil {
		return err
	}
	return validateTrendMatch(d)
}

func validateBalanceMeasure(name string, measure DashboardBalanceMeasure) error {
	total, err := addExportAmount(measure.OutstandingCashSatang, measure.OutstandingWithholdingSatang)
	if err != nil || total != measure.OutstandingTotalSatang {
		return fmt.Errorf("%w: outstanding %s do not reconcile", ErrDashboardInvalid, name)
	}
	return nil
}

func validateExportSummaryMatch(d Dashboard) error {
	expected := []ExportSummary{
		{Measure: "Issued sales", DateBasis: d.Filter.DateBasis, Count: d.Measures.IssuedSales.Count, AmountSatang: d.Measures.IssuedSales.GrossSatang, Currency: "THB"},
		{Measure: "Approved expenses", DateBasis: d.Filter.DateBasis, Count: d.Measures.ApprovedExpenses.Count, AmountSatang: d.Measures.ApprovedExpenses.GrossSatang, Currency: "THB"},
		{Measure: "Incoming cash", DateBasis: "payment_date", Count: d.Measures.CashMovement.IncomingCount, AmountSatang: d.Measures.CashMovement.IncomingCashSatang, Currency: "THB"},
		{Measure: "Outgoing cash", DateBasis: "payment_date", Count: d.Measures.CashMovement.OutgoingCount, AmountSatang: d.Measures.CashMovement.OutgoingCashSatang, Currency: "THB"},
		{Measure: "Net cash movement", DateBasis: "payment_date", Count: d.Measures.CashMovement.PaymentAllocationCount, AmountSatang: d.Measures.CashMovement.NetCashMovementSatang, Currency: "THB"},
		{Measure: "Confirmed withholding", DateBasis: "payment_date", Count: d.Measures.CashMovement.ConfirmedWithholdingCount, AmountSatang: d.Measures.CashMovement.ConfirmedWithholdingSatang, Currency: "THB"},
		{Measure: "Outstanding receivable", DateBasis: d.Filter.DateBasis, Count: d.Measures.OutstandingReceivables.DocumentCount, AmountSatang: d.Measures.OutstandingReceivables.OutstandingTotalSatang, Currency: "THB"},
		{Measure: "Outstanding payable", DateBasis: d.Filter.DateBasis, Count: d.Measures.OutstandingPayables.DocumentCount, AmountSatang: d.Measures.OutstandingPayables.OutstandingTotalSatang, Currency: "THB"},
	}
	if len(d.ExportSummary) != len(expected) {
		return fmt.Errorf("%w: export summary row count does not reconcile", ErrDashboardInvalid)
	}
	for i := range expected {
		if d.ExportSummary[i] != expected[i] {
			return fmt.Errorf("%w: export summary row %q does not reconcile", ErrDashboardInvalid, expected[i].Measure)
		}
	}
	return nil
}

func validateTrendMatch(d Dashboard) error {
	var sales, expenses, incoming, outgoing int64
	previous := ""
	for _, bucket := range d.Trend.Buckets {
		if bucket.Bucket <= previous {
			return fmt.Errorf("%w: trend buckets are out of order", ErrDashboardInvalid)
		}
		previous = bucket.Bucket
		bucketNet, err := addExportAmount(bucket.IncomingCashSatang, -bucket.OutgoingCashSatang)
		if err != nil || bucketNet != bucket.NetCashMovementSatang {
			return fmt.Errorf("%w: trend bucket %s net cash does not reconcile", ErrDashboardInvalid, bucket.Bucket)
		}
		if sales, err = addExportAmount(sales, bucket.IssuedSalesSatang); err != nil {
			return err
		}
		if expenses, err = addExportAmount(expenses, bucket.ApprovedExpensesSatang); err != nil {
			return err
		}
		if incoming, err = addExportAmount(incoming, bucket.IncomingCashSatang); err != nil {
			return err
		}
		if outgoing, err = addExportAmount(outgoing, bucket.OutgoingCashSatang); err != nil {
			return err
		}
	}
	if sales != d.Measures.IssuedSales.GrossSatang ||
		expenses != d.Measures.ApprovedExpenses.GrossSatang ||
		incoming != d.Measures.CashMovement.IncomingCashSatang ||
		outgoing != d.Measures.CashMovement.OutgoingCashSatang {
		return fmt.Errorf("%w: trend totals do not reconcile with period measures", ErrDashboardInvalid)
	}
	return nil
}

// DashboardReader reads company-scoped reconciled dashboard snapshots.
type DashboardReader interface {
	ExportTimeZone(ctx context.Context, companyID string) (string, error)
	ReadDashboard(ctx context.Context, companyID string, filter DashboardFilter, asOfDate string, now time.Time, includeExports bool) (Dashboard, error)
}

// DashboardService serves reconciled overview reports with role-based filtering.
type DashboardService struct {
	reader DashboardReader
	clock  Clock
}

// NewDashboard constructs a DashboardService backed by reader and clock.
func NewDashboard(reader DashboardReader, clock Clock) *DashboardService {
	return &DashboardService{reader: reader, clock: clock}
}

// Get returns the normalized, reconciled dashboard snapshot for actor and filter.
func (s *DashboardService) Get(ctx context.Context, actor party.Actor, input DashboardFilter) (Dashboard, error) {
	if !actor.Authenticated() {
		return Dashboard{}, ErrDashboardPermission
	}
	now := s.clock.Now().UTC()
	defaultTimeZone := ""
	if strings.TrimSpace(input.TimeZone) == "" || (strings.TrimSpace(input.PeriodStart) == "" && strings.TrimSpace(input.PeriodEnd) == "") {
		var err error
		defaultTimeZone, err = s.reader.ExportTimeZone(ctx, actor.CompanyID)
		if err != nil {
			return Dashboard{}, err
		}
	}
	filter, asOfDate, err := input.Normalized(now, defaultTimeZone)
	if err != nil {
		return Dashboard{}, err
	}
	report, err := s.reader.ReadDashboard(ctx, actor.CompanyID, filter, asOfDate, now, actor.CanExport())
	if err != nil {
		return Dashboard{}, err
	}
	if !actor.CanExport() {
		// Defense in depth even if a custom reader ignored includeExports.
		report.Queues.RecentExports = nil
	}
	report.Disclaimers = append([]string(nil), defaultDashboardDisclaimers...)
	if err := report.Validate(); err != nil {
		return Dashboard{}, err
	}
	return report, nil
}
