package accounting

import (
	"context"
	"errors"
	"fmt"
	"sort"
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

func addDashboardAmount(left, right int64) (int64, error) {
	return addSatang(left, right, ErrDashboardInvalid)
}

func subDashboardAmount(left, right int64) (int64, error) {
	return subSatang(left, right, ErrDashboardInvalid)
}

func addToDashboardAmount(target *int64, delta int64) error {
	next, err := addDashboardAmount(*target, delta)
	if err != nil {
		return err
	}
	*target = next
	return nil
}

// Normalized validates and fills default period, date basis, and time zone values.
func (f DashboardFilter) Normalized(now time.Time, defaultTimeZone string) (DashboardFilter, string, error) {
	window, err := normalizeReportingWindow(reportingWindow{
		PeriodStart: f.PeriodStart, PeriodEnd: f.PeriodEnd, DateBasis: f.DateBasis, TimeZone: f.TimeZone,
	}, now, defaultTimeZone, dashboardFieldError)
	if err != nil {
		return f, "", err
	}
	return DashboardFilter{
		PeriodStart: window.PeriodStart,
		PeriodEnd:   window.PeriodEnd,
		DateBasis:   window.DateBasis,
		TimeZone:    window.TimeZone,
	}, window.AsOfDate, nil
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

// PaymentActivityFilter filters payment and reversal allocations by payment date and direction.
type PaymentActivityFilter struct {
	PeriodStart string `json:"period_start"`
	PeriodEnd   string `json:"period_end"`
	Direction   string `json:"direction,omitempty"`
	TimeZone    string `json:"time_zone"`
}

// Normalized validates period bounds, time zone, and optional payment direction.
func (f PaymentActivityFilter) Normalized(now time.Time, defaultTimeZone string) (PaymentActivityFilter, string, error) {
	direction := strings.TrimSpace(f.Direction)
	if direction != "" && direction != "incoming" && direction != "outgoing" {
		return f, "", dashboardFieldError("direction", "must be incoming or outgoing")
	}
	window, err := normalizeReportingWindow(reportingWindow{
		PeriodStart: f.PeriodStart, PeriodEnd: f.PeriodEnd, TimeZone: f.TimeZone,
	}, now, defaultTimeZone, dashboardFieldError)
	if err != nil {
		return f, "", err
	}
	return PaymentActivityFilter{
		PeriodStart: window.PeriodStart,
		PeriodEnd:   window.PeriodEnd,
		Direction:   direction,
		TimeZone:    window.TimeZone,
	}, window.AsOfDate, nil
}

// ExportFilter converts PaymentActivityFilter into an export payment filter over eligible sales and expenses.
func (f PaymentActivityFilter) ExportFilter() ExportFilter {
	return ExportFilter{
		PeriodStart:   f.PeriodStart,
		PeriodEnd:     f.PeriodEnd,
		DateBasis:     "document_date",
		TimeZone:      f.TimeZone,
		DocumentTypes: []string{"credit_note", "debit_note", "expense", "invoice"},
		Statuses:      []string{"approved", "issued"},
		SchemaVersion: ExportSchemaVersion,
		Granularity:   "document_and_lines",
	}
}

// PaymentActivity represents filtered payment and reversal allocations with reconciled totals.
type PaymentActivity struct {
	Metadata    DashboardMetadata     `json:"metadata"`
	Filter      PaymentActivityFilter `json:"filter"`
	Summary     DashboardCashMeasure  `json:"summary"`
	Items       []ExportPayment       `json:"items"`
	Disclaimers []string              `json:"disclaimers"`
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

// DashboardExpenseRow carries raw period expense header totals and settlement sums for calculation.
type DashboardExpenseRow struct {
	Expense                    ExportExpense
	ExpectedWithholdingSatang  int64
	CashSettledSatang          int64
	ConfirmedWithholdingSatang int64
}

// DashboardSaleRow carries raw period sales header totals and invoice settlement sums for calculation.
type DashboardSaleRow struct {
	Sale                       ExportSale
	CashSettledSatang          int64
	ConfirmedWithholdingSatang int64
}

// DashboardOpenPurchaseRow carries raw issued purchase order totals for open commitment calculation.
type DashboardOpenPurchaseRow struct {
	TaxableBaseSatang int64
	VATSatang         int64
	GrossSatang       int64
	NetSatang         int64
	HasApprovedBill   bool
}

// DashboardOverdueCandidate carries raw overdue invoice figures and settlement sums for calculation.
type DashboardOverdueCandidate struct {
	ID                         string
	DocumentNumber             string
	CustomerName               string
	DocumentDate               string
	DueDate                    string
	GrossSatang                int64
	CashSettledSatang          int64
	ConfirmedWithholdingSatang int64
}

// DashboardExportSnapshot carries raw recent export jobs and total job count before presentation flags.
type DashboardExportSnapshot struct {
	TotalCount int
	Jobs       []ExportJob
}

// DashboardSnapshot holds raw persisted rows and operational queue inputs returned by DashboardReader.
type DashboardSnapshot struct {
	Metadata          DashboardMetadata
	Expenses          []DashboardExpenseRow
	Sales             []DashboardSaleRow
	Payments          []ExportPayment
	OpenPurchases     []DashboardOpenPurchaseRow
	Drafts            DashboardDraftQueue
	SubmittedExpenses []DashboardExpenseQueueItem
	OverdueCandidates []DashboardOverdueCandidate
	RecentExports     *DashboardExportSnapshot
	Now               time.Time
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

// DashboardBalanceMeasure separates stored document settlement balances from unallocated signed adjustments.
type DashboardBalanceMeasure struct {
	DateBasis                    string   `json:"date_basis"`
	DocumentStates               []string `json:"document_states"`
	DocumentTypes                []string `json:"document_types"`
	DocumentCount                int      `json:"document_count"`
	OpenDocumentCount            int      `json:"open_document_count"`
	GrossSatang                  int64    `json:"gross_satang,string"`
	CashSettledSatang            int64    `json:"cash_settled_satang,string"`
	ExpectedWithholdingSatang    int64    `json:"expected_withholding_satang,string"`
	ConfirmedWithholdingSatang   int64    `json:"confirmed_withholding_satang,string"`
	OutstandingCashSatang        int64    `json:"outstanding_cash_satang,string"`
	OutstandingWithholdingSatang int64    `json:"outstanding_withholding_satang,string"`
	OutstandingTotalSatang       int64    `json:"outstanding_total_satang,string"`
	SignedAdjustmentsSatang      int64    `json:"signed_adjustments_satang,string"`
	NetAfterAdjustmentsSatang    int64    `json:"net_after_adjustments_satang,string"`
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

// BuildDashboard computes all dashboard measures, reconciled summaries, and trend buckets from raw rows.
func BuildDashboard(filter DashboardFilter, snapshot DashboardSnapshot) (Dashboard, error) {
	exportExpenses := make([]ExportExpense, len(snapshot.Expenses))
	for i, row := range snapshot.Expenses {
		exportExpenses[i] = row.Expense
	}
	exportSales := make([]ExportSale, len(snapshot.Sales))
	for i, row := range snapshot.Sales {
		exportSales[i] = row.Sale
	}
	exportSummary, err := CalculateExportSummary(ExportData{
		Filter: filter.ExportFilter(), Expenses: exportExpenses, Sales: exportSales, Payments: snapshot.Payments,
	})
	if err != nil {
		return Dashboard{}, fmt.Errorf("%w: %v", ErrDashboardInvalid, err)
	}
	issuedSales, receivables, err := aggregateSalesAndReceivables(snapshot.Sales, filter.DateBasis)
	if err != nil {
		return Dashboard{}, err
	}
	approvedExpenses, payables, err := aggregateExpensesAndPayables(snapshot.Expenses)
	if err != nil {
		return Dashboard{}, err
	}
	cashMovement, err := aggregateCashMovement(snapshot.Payments)
	if err != nil {
		return Dashboard{}, err
	}
	commitments, err := aggregateOpenCommitments(snapshot.OpenPurchases)
	if err != nil {
		return Dashboard{}, err
	}
	trend, err := buildDashboardTrend(filter, exportSales, exportExpenses, snapshot.Payments)
	if err != nil {
		return Dashboard{}, err
	}
	reviewQueue, err := buildSubmittedExpenseQueue(snapshot.SubmittedExpenses)
	if err != nil {
		return Dashboard{}, err
	}
	overdueQueue, err := buildOverdueInvoiceQueue(snapshot.Metadata.AsOfDate, snapshot.OverdueCandidates)
	if err != nil {
		return Dashboard{}, err
	}
	queues := DashboardQueues{
		AsOfDate:               snapshot.Metadata.AsOfDate,
		Drafts:                 buildDraftQueue(snapshot.Drafts),
		ExpensesAwaitingReview: reviewQueue,
		OverdueInvoices:        overdueQueue,
		RecentExports:          buildRecentExportsQueue(snapshot.RecentExports, snapshot.Now),
	}
	snapshot.Metadata.Currency = "THB"
	report := Dashboard{
		Metadata: snapshot.Metadata,
		Filter:   filter,
		Measures: DashboardMeasures{
			IssuedSales:             issuedSales,
			ApprovedExpenses:        approvedExpenses,
			CashMovement:            cashMovement,
			OutstandingReceivables:  receivables,
			OutstandingPayables:     payables,
			OpenPurchaseCommitments: commitments,
		},
		ExportSummary: exportSummary,
		Trend:         trend,
		Queues:        queues,
		Disclaimers:   append([]string(nil), defaultDashboardDisclaimers...),
	}
	if err := report.Validate(); err != nil {
		return Dashboard{}, err
	}
	return report, nil
}

func buildDraftQueue(raw DashboardDraftQueue) DashboardDraftQueue {
	items := make([]DashboardQueueItem, len(raw.Items))
	for i, item := range raw.Items {
		if item.RecordType == "credit_note" && item.GrossSatang > 0 {
			item.GrossSatang = -item.GrossSatang
		}
		items[i] = item
	}
	return DashboardDraftQueue{
		TotalCount:         raw.ExpenseCount + raw.PurchaseOrderCount + raw.SalesCount,
		ExpenseCount:       raw.ExpenseCount,
		PurchaseOrderCount: raw.PurchaseOrderCount,
		SalesCount:         raw.SalesCount,
		Items:              items,
	}
}

func buildSubmittedExpenseQueue(rows []DashboardExpenseQueueItem) (DashboardExpenseQueue, error) {
	queue := DashboardExpenseQueue{Items: []DashboardExpenseQueueItem{}}
	for _, row := range rows {
		queue.TotalCount++
		if err := addToDashboardAmount(&queue.TotalGrossSatang, row.GrossSatang); err != nil {
			return queue, err
		}
		if len(queue.Items) < 10 {
			queue.Items = append(queue.Items, row)
		}
	}
	return queue, nil
}

func buildOverdueInvoiceQueue(asOfDate string, candidates []DashboardOverdueCandidate) (DashboardOverdueQueue, error) {
	queue := DashboardOverdueQueue{Items: []DashboardOverdueItem{}}
	if len(candidates) == 0 {
		return queue, nil
	}
	asOfParsed, err := time.Parse("2006-01-02", asOfDate)
	if err != nil {
		return queue, fmt.Errorf("%w: parse overdue as_of_date: %v", ErrDashboardInvalid, err)
	}
	for _, candidate := range candidates {
		settled, err := addDashboardAmount(candidate.CashSettledSatang, candidate.ConfirmedWithholdingSatang)
		if err != nil {
			return queue, err
		}
		outstanding, err := subDashboardAmount(candidate.GrossSatang, settled)
		if err != nil {
			return queue, err
		}
		if outstanding <= 0 {
			continue
		}
		dueParsed, err := time.Parse("2006-01-02", candidate.DueDate)
		if err != nil {
			return queue, fmt.Errorf("%w: parse overdue invoice %s due date: %v", ErrDashboardInvalid, candidate.ID, err)
		}
		queue.TotalCount++
		if err := addToDashboardAmount(&queue.TotalOutstandingSatang, outstanding); err != nil {
			return queue, err
		}
		if len(queue.Items) < 10 {
			queue.Items = append(queue.Items, DashboardOverdueItem{
				ID:                candidate.ID,
				DocumentNumber:    candidate.DocumentNumber,
				CustomerName:      candidate.CustomerName,
				DocumentDate:      candidate.DocumentDate,
				DueDate:           candidate.DueDate,
				DaysOverdue:       int(asOfParsed.Sub(dueParsed) / (24 * time.Hour)),
				GrossSatang:       candidate.GrossSatang,
				OutstandingSatang: outstanding,
			})
		}
	}
	return queue, nil
}

func buildRecentExportsQueue(raw *DashboardExportSnapshot, now time.Time) *DashboardExportQueue {
	if raw == nil {
		return nil
	}
	nowUTC := now.UTC()
	items := make([]DashboardExportItem, len(raw.Jobs))
	for i, job := range raw.Jobs {
		expired := !nowUTC.Before(job.ExpiresAt)
		items[i] = DashboardExportItem{
			ID:          job.ID,
			Status:      job.Status,
			PeriodStart: job.Filter.PeriodStart,
			PeriodEnd:   job.Filter.PeriodEnd,
			DateBasis:   job.Filter.DateBasis,
			Filename:    job.Filename,
			CreatedAt:   job.CreatedAt,
			ExpiresAt:   job.ExpiresAt,
			Expired:     expired,
			CanDownload: job.Status == ExportSucceeded && !expired,
		}
	}
	return &DashboardExportQueue{
		TotalCount: raw.TotalCount,
		Items:      items,
	}
}

type settlementComponent struct {
	includeBalance     bool
	isOpen             bool
	grossSatang        int64
	cashSettledSatang  int64
	expectedWHTSatang  int64
	confirmedWHTSatang int64
	outstandingSatang  int64
	signedAdjustSatang int64
}

func accumulateBalance(measure *DashboardBalanceMeasure, item settlementComponent) error {
	if !item.includeBalance {
		return addToDashboardAmount(&measure.SignedAdjustmentsSatang, item.signedAdjustSatang)
	}
	measure.DocumentCount++
	if item.isOpen {
		measure.OpenDocumentCount++
	}
	cashDue, err := subDashboardAmount(item.grossSatang, item.expectedWHTSatang)
	if err != nil {
		return err
	}
	outstandingCash, err := subDashboardAmount(cashDue, item.cashSettledSatang)
	if err != nil {
		return err
	}
	outstandingWHT, err := subDashboardAmount(item.expectedWHTSatang, item.confirmedWHTSatang)
	if err != nil {
		return err
	}
	for _, pair := range []struct {
		dest *int64
		val  int64
	}{
		{&measure.GrossSatang, item.grossSatang},
		{&measure.CashSettledSatang, item.cashSettledSatang},
		{&measure.ExpectedWithholdingSatang, item.expectedWHTSatang},
		{&measure.ConfirmedWithholdingSatang, item.confirmedWHTSatang},
		{&measure.OutstandingCashSatang, outstandingCash},
		{&measure.OutstandingWithholdingSatang, outstandingWHT},
		{&measure.OutstandingTotalSatang, item.outstandingSatang},
	} {
		if err := addToDashboardAmount(pair.dest, pair.val); err != nil {
			return err
		}
	}
	return nil
}

func aggregateSalesAndReceivables(rows []DashboardSaleRow, dateBasis string) (DashboardSalesMeasure, DashboardBalanceMeasure, error) {
	salesMeasure := DashboardSalesMeasure{
		DateBasis:      dateBasis,
		DocumentStates: []string{"issued"},
		DocumentTypes:  []string{"invoice", "credit_note", "debit_note"},
		Count:          len(rows),
	}
	receivables := DashboardBalanceMeasure{
		DateBasis:      dateBasis,
		DocumentStates: []string{"issued"},
		DocumentTypes:  []string{"invoice"},
	}
	for _, item := range rows {
		row := item.Sale
		switch row.DocumentType {
		case "invoice":
			salesMeasure.InvoiceCount++
		case "credit_note":
			salesMeasure.CreditNoteCount++
		case "debit_note":
			salesMeasure.DebitNoteCount++
		}
		for _, pair := range []struct {
			dest *int64
			val  int64
		}{
			{&salesMeasure.TaxableBaseSatang, row.TaxableBaseSatang},
			{&salesMeasure.VATSatang, row.VATSatang},
			{&salesMeasure.GrossSatang, row.GrossSatang},
			{&salesMeasure.ExpectedWithholdingSatang, row.WithholdingSatang},
		} {
			if err := addToDashboardAmount(pair.dest, pair.val); err != nil {
				return salesMeasure, receivables, err
			}
		}
		component := settlementComponent{
			includeBalance:     row.DocumentType == "invoice",
			isOpen:             row.OutstandingSatang > 0,
			grossSatang:        row.GrossSatang,
			cashSettledSatang:  item.CashSettledSatang,
			expectedWHTSatang:  row.WithholdingSatang,
			confirmedWHTSatang: item.ConfirmedWithholdingSatang,
			outstandingSatang:  row.OutstandingSatang,
			signedAdjustSatang: row.OutstandingSatang,
		}
		if err := accumulateBalance(&receivables, component); err != nil {
			return salesMeasure, receivables, err
		}
	}
	var err error
	receivables.NetAfterAdjustmentsSatang, err = addDashboardAmount(receivables.OutstandingTotalSatang, receivables.SignedAdjustmentsSatang)
	if err != nil {
		return salesMeasure, receivables, err
	}
	return salesMeasure, receivables, nil
}

func aggregateExpensesAndPayables(rows []DashboardExpenseRow) (DashboardExpenseMeasure, DashboardBalanceMeasure, error) {
	expenseMeasure := DashboardExpenseMeasure{
		DateBasis:      "document_date",
		DocumentStates: []string{"approved"},
		Count:          len(rows),
	}
	payables := DashboardBalanceMeasure{
		DateBasis:      "document_date",
		DocumentStates: []string{"approved"},
		DocumentTypes:  []string{"expense"},
	}
	for _, item := range rows {
		row := item.Expense
		for _, pair := range []struct {
			dest *int64
			val  int64
		}{
			{&expenseMeasure.TaxableBaseSatang, row.TaxableBaseSatang},
			{&expenseMeasure.VATSatang, row.VATSatang},
			{&expenseMeasure.GrossSatang, row.GrossSatang},
			{&expenseMeasure.ExpectedWithholdingSatang, item.ExpectedWithholdingSatang},
		} {
			if err := addToDashboardAmount(pair.dest, pair.val); err != nil {
				return expenseMeasure, payables, err
			}
		}
		component := settlementComponent{
			includeBalance:     true,
			isOpen:             row.OutstandingSatang > 0,
			grossSatang:        row.GrossSatang,
			cashSettledSatang:  item.CashSettledSatang,
			expectedWHTSatang:  item.ExpectedWithholdingSatang,
			confirmedWHTSatang: item.ConfirmedWithholdingSatang,
			outstandingSatang:  row.OutstandingSatang,
		}
		if err := accumulateBalance(&payables, component); err != nil {
			return expenseMeasure, payables, err
		}
	}
	payables.NetAfterAdjustmentsSatang = payables.OutstandingTotalSatang
	return expenseMeasure, payables, nil
}

func aggregateCashMovement(payments []ExportPayment) (DashboardCashMeasure, error) {
	cash := DashboardCashMeasure{
		DateBasis:              "payment_date",
		PaymentAllocationCount: len(payments),
	}
	for _, row := range payments {
		switch row.Direction {
		case "incoming":
			if row.CashSatang != 0 {
				cash.IncomingCount++
				if err := addToDashboardAmount(&cash.IncomingCashSatang, row.CashSatang); err != nil {
					return cash, err
				}
			}
			if row.WithholdingSatang != 0 {
				cash.ConfirmedWithholdingCount++
				if err := addToDashboardAmount(&cash.IncomingConfirmedWithholdingSatang, row.WithholdingSatang); err != nil {
					return cash, err
				}
			}
		case "outgoing":
			if row.CashSatang != 0 {
				cash.OutgoingCount++
				if err := addToDashboardAmount(&cash.OutgoingCashSatang, row.CashSatang); err != nil {
					return cash, err
				}
			}
			if row.WithholdingSatang != 0 {
				cash.ConfirmedWithholdingCount++
				if err := addToDashboardAmount(&cash.OutgoingConfirmedWithholdingSatang, row.WithholdingSatang); err != nil {
					return cash, err
				}
			}
		default:
			return cash, fmt.Errorf("%w: payment %s has invalid direction", ErrDashboardInvalid, row.PaymentID)
		}
	}
	var err error
	cash.NetCashMovementSatang, err = subDashboardAmount(cash.IncomingCashSatang, cash.OutgoingCashSatang)
	if err != nil {
		return cash, err
	}
	cash.ConfirmedWithholdingSatang, err = addDashboardAmount(cash.IncomingConfirmedWithholdingSatang, cash.OutgoingConfirmedWithholdingSatang)
	if err != nil {
		return cash, err
	}
	return cash, nil
}

func aggregateOpenCommitments(rows []DashboardOpenPurchaseRow) (DashboardCommitmentMeasure, error) {
	commitments := DashboardCommitmentMeasure{
		DateBasis:            "document_date",
		DocumentStates:       []string{"issued"},
		ExcludedFromExpenses: true,
		Count:                len(rows),
	}
	for _, row := range rows {
		if row.HasApprovedBill {
			commitments.LinkedBillCount++
		}
		for _, pair := range []struct {
			dest *int64
			val  int64
		}{
			{&commitments.TaxableBaseSatang, row.TaxableBaseSatang},
			{&commitments.VATSatang, row.VATSatang},
			{&commitments.GrossSatang, row.GrossSatang},
			{&commitments.NetSatang, row.NetSatang},
		} {
			if err := addToDashboardAmount(pair.dest, pair.val); err != nil {
				return commitments, err
			}
		}
	}
	return commitments, nil
}

func buildDashboardTrend(filter DashboardFilter, salesRows []ExportSale, expenses []ExportExpense, payments []ExportPayment) (DashboardTrend, error) {
	granularity, err := DashboardTrendGranularity(filter.PeriodStart, filter.PeriodEnd)
	if err != nil {
		return DashboardTrend{}, err
	}
	byKey := map[string]*DashboardTrendBucket{}
	bucket := func(date string) *DashboardTrendBucket {
		key := DashboardTrendBucketKey(date, granularity)
		entry, ok := byKey[key]
		if !ok {
			entry = &DashboardTrendBucket{Bucket: key}
			byKey[key] = entry
		}
		return entry
	}
	for _, row := range salesRows {
		effectiveDate := row.IssueDate
		if filter.DateBasis == "tax_date" && row.TaxDate != "" {
			effectiveDate = row.TaxDate
		}
		if err := addToDashboardAmount(&bucket(effectiveDate).IssuedSalesSatang, row.GrossSatang); err != nil {
			return DashboardTrend{}, err
		}
	}
	for _, row := range expenses {
		if err := addToDashboardAmount(&bucket(row.DocumentDate).ApprovedExpensesSatang, row.GrossSatang); err != nil {
			return DashboardTrend{}, err
		}
	}
	for _, row := range payments {
		target := &bucket(row.PaymentDate).OutgoingCashSatang
		if row.Direction == "incoming" {
			target = &bucket(row.PaymentDate).IncomingCashSatang
		}
		if err := addToDashboardAmount(target, row.CashSatang); err != nil {
			return DashboardTrend{}, err
		}
	}
	keys := make([]string, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	buckets := make([]DashboardTrendBucket, 0, len(keys))
	for _, key := range keys {
		entry := *byKey[key]
		entry.NetCashMovementSatang, err = subDashboardAmount(entry.IncomingCashSatang, entry.OutgoingCashSatang)
		if err != nil {
			return DashboardTrend{}, err
		}
		buckets = append(buckets, entry)
	}
	return DashboardTrend{Granularity: granularity, Buckets: buckets}, nil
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
	netCash, err := subDashboardAmount(cash.IncomingCashSatang, cash.OutgoingCashSatang)
	if err != nil || netCash != cash.NetCashMovementSatang {
		return fmt.Errorf("%w: cash movement net total does not reconcile", ErrDashboardInvalid)
	}
	withholding, err := addDashboardAmount(cash.IncomingConfirmedWithholdingSatang, cash.OutgoingConfirmedWithholdingSatang)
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
	total, err := addDashboardAmount(measure.OutstandingCashSatang, measure.OutstandingWithholdingSatang)
	if err != nil || total != measure.OutstandingTotalSatang {
		return fmt.Errorf("%w: outstanding %s do not reconcile", ErrDashboardInvalid, name)
	}
	net, err := addDashboardAmount(measure.OutstandingTotalSatang, measure.SignedAdjustmentsSatang)
	if err != nil || net != measure.NetAfterAdjustmentsSatang {
		return fmt.Errorf("%w: %s adjustment net total does not reconcile", ErrDashboardInvalid, name)
	}
	return nil
}

func validateExportSummaryMatch(d Dashboard) error {
	expected := []ExportSummary{
		{Measure: "Issued sales", DateBasis: d.Filter.DateBasis, Count: d.Measures.IssuedSales.Count, AmountSatang: d.Measures.IssuedSales.GrossSatang, Currency: "THB"},
		{Measure: "Approved expenses", DateBasis: "document_date", Count: d.Measures.ApprovedExpenses.Count, AmountSatang: d.Measures.ApprovedExpenses.GrossSatang, Currency: "THB"},
		{Measure: "Incoming cash", DateBasis: "payment_date", Count: d.Measures.CashMovement.IncomingCount, AmountSatang: d.Measures.CashMovement.IncomingCashSatang, Currency: "THB"},
		{Measure: "Outgoing cash", DateBasis: "payment_date", Count: d.Measures.CashMovement.OutgoingCount, AmountSatang: d.Measures.CashMovement.OutgoingCashSatang, Currency: "THB"},
		{Measure: "Net cash movement", DateBasis: "payment_date", Count: d.Measures.CashMovement.PaymentAllocationCount, AmountSatang: d.Measures.CashMovement.NetCashMovementSatang, Currency: "THB"},
		{Measure: "Confirmed withholding", DateBasis: "payment_date", Count: d.Measures.CashMovement.ConfirmedWithholdingCount, AmountSatang: d.Measures.CashMovement.ConfirmedWithholdingSatang, Currency: "THB"},
		{Measure: "Outstanding receivable", DateBasis: d.Filter.DateBasis, Count: d.Measures.IssuedSales.Count, AmountSatang: d.Measures.OutstandingReceivables.NetAfterAdjustmentsSatang, Currency: "THB"},
		{Measure: "Outstanding payable", DateBasis: "document_date", Count: d.Measures.OutstandingPayables.DocumentCount, AmountSatang: d.Measures.OutstandingPayables.OutstandingTotalSatang, Currency: "THB"},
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
		bucketNet, err := subDashboardAmount(bucket.IncomingCashSatang, bucket.OutgoingCashSatang)
		if err != nil || bucketNet != bucket.NetCashMovementSatang {
			return fmt.Errorf("%w: trend bucket %s net cash does not reconcile", ErrDashboardInvalid, bucket.Bucket)
		}
		if err := addToDashboardAmount(&sales, bucket.IssuedSalesSatang); err != nil {
			return err
		}
		if err := addToDashboardAmount(&expenses, bucket.ApprovedExpensesSatang); err != nil {
			return err
		}
		if err := addToDashboardAmount(&incoming, bucket.IncomingCashSatang); err != nil {
			return err
		}
		if err := addToDashboardAmount(&outgoing, bucket.OutgoingCashSatang); err != nil {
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

// DashboardReader reads company-scoped raw reporting snapshots and payment activity from persistence.
type DashboardReader interface {
	ExportTimeZone(ctx context.Context, companyID string) (string, error)
	ReadDashboardSnapshot(ctx context.Context, companyID string, filter DashboardFilter, asOfDate string, includeExports bool) (DashboardSnapshot, error)
	ReadPaymentActivity(ctx context.Context, companyID string, filter PaymentActivityFilter) (DashboardMetadata, []ExportPayment, error)
}

// DashboardService serves reconciled overview and payment-activity reports with role-based filtering.
type DashboardService struct {
	reader DashboardReader
	clock  Clock
}

// NewDashboard constructs a DashboardService backed by reader and clock.
func NewDashboard(reader DashboardReader, clock Clock) *DashboardService {
	return &DashboardService{reader: reader, clock: clock}
}

func (s *DashboardService) resolveTimeZone(ctx context.Context, companyID, requestedStart, requestedEnd, requestedZone string) (string, error) {
	if strings.TrimSpace(requestedZone) != "" && (strings.TrimSpace(requestedStart) != "" || strings.TrimSpace(requestedEnd) != "") {
		return "", nil
	}
	return s.reader.ExportTimeZone(ctx, companyID)
}

// Get returns the normalized, reconciled dashboard snapshot for actor and filter.
func (s *DashboardService) Get(ctx context.Context, actor party.Actor, input DashboardFilter) (Dashboard, error) {
	if !actor.Authenticated() {
		return Dashboard{}, ErrDashboardPermission
	}
	now := s.clock.Now().UTC()
	defaultTimeZone, err := s.resolveTimeZone(ctx, actor.CompanyID, input.PeriodStart, input.PeriodEnd, input.TimeZone)
	if err != nil {
		return Dashboard{}, err
	}
	filter, asOfDate, err := input.Normalized(now, defaultTimeZone)
	if err != nil {
		return Dashboard{}, err
	}
	snapshot, err := s.reader.ReadDashboardSnapshot(ctx, actor.CompanyID, filter, asOfDate, actor.CanExport())
	if err != nil {
		return Dashboard{}, err
	}
	snapshot.Now = now
	if !actor.CanExport() {
		// Defense in depth even if a custom reader ignored includeExports.
		snapshot.RecentExports = nil
	}
	return BuildDashboard(filter, snapshot)
}

// ListPaymentActivity returns period payment and reversal allocations reconciled with dashboard cash movement.
func (s *DashboardService) ListPaymentActivity(ctx context.Context, actor party.Actor, input PaymentActivityFilter) (PaymentActivity, error) {
	if !actor.Authenticated() {
		return PaymentActivity{}, ErrDashboardPermission
	}
	now := s.clock.Now().UTC()
	defaultTimeZone, err := s.resolveTimeZone(ctx, actor.CompanyID, input.PeriodStart, input.PeriodEnd, input.TimeZone)
	if err != nil {
		return PaymentActivity{}, err
	}
	filter, asOfDate, err := input.Normalized(now, defaultTimeZone)
	if err != nil {
		return PaymentActivity{}, err
	}
	metadata, items, err := s.reader.ReadPaymentActivity(ctx, actor.CompanyID, filter)
	if err != nil {
		return PaymentActivity{}, err
	}
	metadata.Currency = "THB"
	metadata.AsOfDate = asOfDate
	summary, err := aggregateCashMovement(items)
	if err != nil {
		return PaymentActivity{}, err
	}
	if items == nil {
		items = []ExportPayment{}
	}
	return PaymentActivity{
		Metadata: metadata,
		Filter:   filter,
		Summary:  summary,
		Items:    items,
		Disclaimers: []string{
			"Incoming minus outgoing cash movement is not a bank balance.",
			"Reversals appear as negative entries on their local company-time-zone reversal date.",
		},
	}, nil
}
