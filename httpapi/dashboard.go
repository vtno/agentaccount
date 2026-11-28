package httpapi

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"agentaccount/accounting"
	"agentaccount/money"
	"agentaccount/party"
)

type dashboardLinksJSON struct {
	Overview                       string `json:"overview"`
	IssuedSales                    string `json:"issued_sales"`
	InvoiceReceivables             string `json:"invoice_receivables"`
	ApprovedExpenses               string `json:"approved_expenses"`
	SubmittedExpenses              string `json:"submitted_expenses"`
	CompanyWideIssuedInvoices      string `json:"company_wide_issued_invoices"`
	CompanyWideOutstandingPayables string `json:"company_wide_outstanding_payables"`
	Payables                       string `json:"payables"`
	OutstandingPayables            string `json:"outstanding_payables"`
	OpenPurchases                  string `json:"open_purchases"`
	Exports                        string `json:"exports,omitempty"`
}

type dashboardJSON struct {
	Metadata      dashboardMetadataJSON      `json:"metadata"`
	Filter        accounting.DashboardFilter `json:"filter"`
	Measures      dashboardMeasuresJSON      `json:"measures"`
	ExportSummary []dashboardSummaryRowJSON  `json:"export_summary"`
	Trend         dashboardTrendJSON         `json:"trend"`
	Queues        dashboardQueuesJSON        `json:"queues"`
	Disclaimers   []string                   `json:"disclaimers"`
}

type dashboardMetadataJSON struct {
	CompanyID        string `json:"company_id"`
	CompanyLegalName string `json:"company_legal_name"`
	CompanyTaxID     string `json:"company_tax_id"`
	Currency         string `json:"currency"`
	AsOfDate         string `json:"as_of_date"`
	SourceTimestamp  string `json:"source_timestamp"`
	SourceRevision   string `json:"source_revision"`
}

type dashboardMeasuresJSON struct {
	IssuedSales             dashboardSalesJSON      `json:"issued_sales"`
	ApprovedExpenses        dashboardExpenseJSON    `json:"approved_expenses"`
	CashMovement            dashboardCashJSON       `json:"cash_movement"`
	OutstandingReceivables  dashboardBalanceJSON    `json:"outstanding_receivables"`
	OutstandingPayables     dashboardBalanceJSON    `json:"outstanding_payables"`
	OpenPurchaseCommitments dashboardCommitmentJSON `json:"open_purchase_commitments"`
}

type dashboardSalesJSON struct {
	DateBasis           string   `json:"date_basis"`
	DocumentStates      []string `json:"document_states"`
	DocumentTypes       []string `json:"document_types"`
	Count               int      `json:"count"`
	InvoiceCount        int      `json:"invoice_count"`
	CreditNoteCount     int      `json:"credit_note_count"`
	DebitNoteCount      int      `json:"debit_note_count"`
	TaxableBase         string   `json:"taxable_base"`
	VAT                 string   `json:"vat"`
	Gross               string   `json:"gross"`
	ExpectedWithholding string   `json:"expected_withholding"`
	Currency            string   `json:"currency"`
	WebURL              string   `json:"web_url"`
}

type dashboardExpenseJSON struct {
	DateBasis           string   `json:"date_basis"`
	DocumentStates      []string `json:"document_states"`
	Count               int      `json:"count"`
	TaxableBase         string   `json:"taxable_base"`
	VAT                 string   `json:"vat"`
	Gross               string   `json:"gross"`
	ExpectedWithholding string   `json:"expected_withholding"`
	Currency            string   `json:"currency"`
	WebURL              string   `json:"web_url"`
}

type dashboardCashJSON struct {
	DateBasis                    string `json:"date_basis"`
	IsBankBalance                bool   `json:"is_bank_balance"`
	IncomingCount                int    `json:"incoming_count"`
	IncomingCash                 string `json:"incoming_cash"`
	IncomingConfirmedWithholding string `json:"incoming_confirmed_withholding"`
	OutgoingCount                int    `json:"outgoing_count"`
	OutgoingCash                 string `json:"outgoing_cash"`
	OutgoingConfirmedWithholding string `json:"outgoing_confirmed_withholding"`
	PaymentAllocationCount       int    `json:"payment_allocation_count"`
	NetCashMovement              string `json:"net_cash_movement"`
	ConfirmedWithholdingCount    int    `json:"confirmed_withholding_count"`
	ConfirmedWithholding         string `json:"confirmed_withholding"`
	Currency                     string `json:"currency"`
	WebURL                       string `json:"web_url"`
}

type dashboardBalanceJSON struct {
	DateBasis              string   `json:"date_basis"`
	DocumentStates         []string `json:"document_states"`
	DocumentCount          int      `json:"document_count"`
	OpenDocumentCount      int      `json:"open_document_count"`
	Gross                  string   `json:"gross"`
	CashSettled            string   `json:"cash_settled"`
	ExpectedWithholding    string   `json:"expected_withholding"`
	ConfirmedWithholding   string   `json:"confirmed_withholding"`
	OutstandingCash        string   `json:"outstanding_cash"`
	OutstandingWithholding string   `json:"outstanding_withholding"`
	OutstandingTotal       string   `json:"outstanding_total"`
	Currency               string   `json:"currency"`
	WebURL                 string   `json:"web_url"`
}

type dashboardCommitmentJSON struct {
	DateBasis            string   `json:"date_basis"`
	DocumentStates       []string `json:"document_states"`
	ExcludedFromExpenses bool     `json:"excluded_from_expenses"`
	Count                int      `json:"count"`
	LinkedBillCount      int      `json:"linked_bill_count"`
	TaxableBase          string   `json:"taxable_base"`
	VAT                  string   `json:"vat"`
	Gross                string   `json:"gross"`
	Net                  string   `json:"net"`
	Currency             string   `json:"currency"`
	WebURL               string   `json:"web_url"`
}

type dashboardSummaryRowJSON struct {
	Measure   string `json:"measure"`
	DateBasis string `json:"date_basis"`
	Count     int    `json:"count"`
	Amount    string `json:"amount"`
	Currency  string `json:"currency"`
}

type dashboardTrendJSON struct {
	Granularity string                     `json:"granularity"`
	Buckets     []dashboardTrendBucketJSON `json:"buckets"`
}

type dashboardTrendBucketJSON struct {
	Bucket           string `json:"bucket"`
	IssuedSales      string `json:"issued_sales"`
	ApprovedExpenses string `json:"approved_expenses"`
	IncomingCash     string `json:"incoming_cash"`
	OutgoingCash     string `json:"outgoing_cash"`
	NetCashMovement  string `json:"net_cash_movement"`
}

type dashboardQueuesJSON struct {
	AsOfDate               string                    `json:"as_of_date"`
	Drafts                 dashboardDraftQueueJSON   `json:"drafts"`
	ExpensesAwaitingReview dashboardExpenseQueueJSON `json:"expenses_awaiting_review"`
	OverdueInvoices        dashboardOverdueQueueJSON `json:"overdue_invoices"`
	RecentExports          *dashboardExportQueueJSON `json:"recent_exports,omitempty"`
}

type dashboardDraftQueueJSON struct {
	TotalCount         int                  `json:"total_count"`
	ExpenseCount       int                  `json:"expense_count"`
	PurchaseOrderCount int                  `json:"purchase_order_count"`
	SalesCount         int                  `json:"sales_count"`
	Items              []dashboardDraftJSON `json:"items"`
}

type dashboardDraftJSON struct {
	RecordType       string `json:"record_type"`
	ID               string `json:"id"`
	DocumentNumber   string `json:"document_number,omitempty"`
	CounterpartyName string `json:"counterparty_name"`
	DocumentDate     string `json:"document_date"`
	Status           string `json:"status"`
	Gross            string `json:"gross"`
	WebURL           string `json:"web_url"`
}

type dashboardExpenseQueueJSON struct {
	TotalCount int                        `json:"total_count"`
	TotalGross string                     `json:"total_gross"`
	WebURL     string                     `json:"web_url"`
	Items      []dashboardExpenseItemJSON `json:"items"`
}

type dashboardExpenseItemJSON struct {
	ID                     string `json:"id"`
	SupplierDocumentNumber string `json:"supplier_document_number"`
	SupplierName           string `json:"supplier_name"`
	DocumentDate           string `json:"document_date"`
	Gross                  string `json:"gross"`
	WebURL                 string `json:"web_url"`
}

type dashboardOverdueQueueJSON struct {
	TotalCount       int                        `json:"total_count"`
	TotalOutstanding string                     `json:"total_outstanding"`
	Note             string                     `json:"note"`
	WebURL           string                     `json:"web_url"`
	Items            []dashboardOverdueItemJSON `json:"items"`
}

type dashboardOverdueItemJSON struct {
	ID             string `json:"id"`
	DocumentNumber string `json:"document_number"`
	CustomerName   string `json:"customer_name"`
	DocumentDate   string `json:"document_date"`
	DueDate        string `json:"due_date"`
	DaysOverdue    int    `json:"days_overdue"`
	Gross          string `json:"gross"`
	Outstanding    string `json:"outstanding"`
	WebURL         string `json:"web_url"`
}

type dashboardExportQueueJSON struct {
	TotalCount int                       `json:"total_count"`
	WebURL     string                    `json:"web_url"`
	Items      []dashboardExportItemJSON `json:"items"`
}

type dashboardExportItemJSON struct {
	ID          string                     `json:"id"`
	Status      accounting.ExportJobStatus `json:"status"`
	PeriodStart string                     `json:"period_start"`
	PeriodEnd   string                     `json:"period_end"`
	DateBasis   string                     `json:"date_basis"`
	Filename    string                     `json:"filename"`
	CreatedAt   string                     `json:"created_at"`
	ExpiresAt   string                     `json:"expires_at"`
	Expired     bool                       `json:"expired"`
	WebURL      string                     `json:"web_url"`
	ContentURL  string                     `json:"content_url,omitempty"`
}

func dashboardFilterFromRequest(r *http.Request) accounting.DashboardFilter {
	query := r.URL.Query()
	return accounting.DashboardFilter{
		PeriodStart: strings.TrimSpace(query.Get("from")),
		PeriodEnd:   strings.TrimSpace(query.Get("to")),
		DateBasis:   strings.TrimSpace(query.Get("date_basis")),
		TimeZone:    strings.TrimSpace(query.Get("time_zone")),
	}
}

func buildDashboardLinks(filter accounting.DashboardFilter, canExport bool) dashboardLinksJSON {
	overviewParams := url.Values{}
	if filter.PeriodStart != "" {
		overviewParams.Set("from", filter.PeriodStart)
	}
	if filter.PeriodEnd != "" {
		overviewParams.Set("to", filter.PeriodEnd)
	}
	if filter.DateBasis != "" {
		overviewParams.Set("date_basis", filter.DateBasis)
	}
	if filter.TimeZone != "" {
		overviewParams.Set("time_zone", filter.TimeZone)
	}
	withPeriod := func(base string, extra map[string]string) string {
		params := url.Values{}
		for key, value := range extra {
			if value != "" {
				params.Set(key, value)
			}
		}
		if filter.PeriodStart != "" {
			params.Set("from", filter.PeriodStart)
		}
		if filter.PeriodEnd != "" {
			params.Set("to", filter.PeriodEnd)
		}
		if encoded := params.Encode(); encoded != "" {
			return base + "?" + encoded
		}
		return base
	}
	links := dashboardLinksJSON{
		Overview:                       "/overview?" + overviewParams.Encode(),
		IssuedSales:                    withPeriod("/sales", map[string]string{"status": "issued"}),
		InvoiceReceivables:             withPeriod("/sales", map[string]string{"type": "invoice", "status": "issued"}),
		ApprovedExpenses:               withPeriod("/expenses", map[string]string{"status": "approved"}),
		SubmittedExpenses:              "/expenses?status=submitted",
		CompanyWideIssuedInvoices:      "/sales?type=invoice&status=issued",
		CompanyWideOutstandingPayables: "/payables/outstanding",
		Payables:                       withPeriod("/payables", nil),
		OutstandingPayables:            withPeriod("/payables/outstanding", nil),
		OpenPurchases:                  withPeriod("/purchases", map[string]string{"status": "issued"}),
	}
	if canExport {
		links.Exports = "/exports"
	}
	return links
}

func formatSatang(satang int64) string {
	return money.THB(satang).String()
}

func (s *Server) apiDashboard(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
		return
	}
	report, err := s.dashboard.Get(r.Context(), actor, dashboardFilterFromRequest(r))
	if err != nil {
		s.writeServiceError(w, r, actor, "", err)
		return
	}
	links := buildDashboardLinks(report.Filter, actor.CanExport())
	payload := toDashboardJSON(report, links)
	actions := []actionJSON{
		{Action: "list_sales", Method: http.MethodGet, Href: "/api/v1/sales?status=issued&from=" + url.QueryEscape(report.Filter.PeriodStart) + "&to=" + url.QueryEscape(report.Filter.PeriodEnd)},
		{Action: "list_expenses", Method: http.MethodGet, Href: "/api/v1/expenses?status=approved&from=" + url.QueryEscape(report.Filter.PeriodStart) + "&to=" + url.QueryEscape(report.Filter.PeriodEnd)},
		{Action: "list_outstanding_payables", Method: http.MethodGet, Href: "/api/v1/payables/outstanding?from=" + url.QueryEscape(report.Filter.PeriodStart) + "&to=" + url.QueryEscape(report.Filter.PeriodEnd)},
		{Action: "list_open_purchase_orders", Method: http.MethodGet, Href: "/api/v1/purchase-orders?status=issued&from=" + url.QueryEscape(report.Filter.PeriodStart) + "&to=" + url.QueryEscape(report.Filter.PeriodEnd)},
	}
	if actor.CanExport() {
		actions = append(actions, actionJSON{Action: "preview_accountant_export", Method: http.MethodPost, Href: "/api/v1/exports/preview"})
	}
	summary := fmt.Sprintf("Overview for %s (%s to %s, basis %s): issued sales %s THB (%d), approved expenses %s THB (%d), net cash movement %s THB, open purchase commitments %s THB (%d).",
		report.Metadata.CompanyLegalName, report.Filter.PeriodStart, report.Filter.PeriodEnd, report.Filter.DateBasis,
		formatSatang(report.Measures.IssuedSales.GrossSatang), report.Measures.IssuedSales.Count,
		formatSatang(report.Measures.ApprovedExpenses.GrossSatang), report.Measures.ApprovedExpenses.Count,
		formatSatang(report.Measures.CashMovement.NetCashMovementSatang),
		formatSatang(report.Measures.OpenPurchaseCommitments.GrossSatang), report.Measures.OpenPurchaseCommitments.Count)
	writeJSON(w, http.StatusOK, map[string]any{
		"dashboard":    payload,
		"summary":      summary,
		"web_url":      links.Overview,
		"next_actions": actions,
	})
}

func toDashboardJSON(report accounting.Dashboard, links dashboardLinksJSON) dashboardJSON {
	summary := make([]dashboardSummaryRowJSON, len(report.ExportSummary))
	for i, row := range report.ExportSummary {
		summary[i] = dashboardSummaryRowJSON{
			Measure: row.Measure, DateBasis: row.DateBasis, Count: row.Count,
			Amount: formatSatang(row.AmountSatang), Currency: row.Currency,
		}
	}
	buckets := make([]dashboardTrendBucketJSON, len(report.Trend.Buckets))
	for i, b := range report.Trend.Buckets {
		buckets[i] = dashboardTrendBucketJSON{
			Bucket: b.Bucket, IssuedSales: formatSatang(b.IssuedSalesSatang),
			ApprovedExpenses: formatSatang(b.ApprovedExpensesSatang), IncomingCash: formatSatang(b.IncomingCashSatang),
			OutgoingCash: formatSatang(b.OutgoingCashSatang), NetCashMovement: formatSatang(b.NetCashMovementSatang),
		}
	}
	draftItems := make([]dashboardDraftJSON, len(report.Queues.Drafts.Items))
	for i, item := range report.Queues.Drafts.Items {
		draftItems[i] = dashboardDraftJSON{
			RecordType: item.RecordType, ID: item.ID, DocumentNumber: item.DocumentNumber,
			CounterpartyName: item.CounterpartyName, DocumentDate: item.DocumentDate,
			Status: item.Status, Gross: formatSatang(item.GrossSatang), WebURL: item.WebURL,
		}
	}
	reviewItems := make([]dashboardExpenseItemJSON, len(report.Queues.ExpensesAwaitingReview.Items))
	for i, item := range report.Queues.ExpensesAwaitingReview.Items {
		reviewItems[i] = dashboardExpenseItemJSON{
			ID: item.ID, SupplierDocumentNumber: item.SupplierDocumentNumber, SupplierName: item.SupplierName,
			DocumentDate: item.DocumentDate, Gross: formatSatang(item.GrossSatang), WebURL: item.WebURL,
		}
	}
	overdueItems := make([]dashboardOverdueItemJSON, len(report.Queues.OverdueInvoices.Items))
	for i, item := range report.Queues.OverdueInvoices.Items {
		overdueItems[i] = dashboardOverdueItemJSON{
			ID: item.ID, DocumentNumber: item.DocumentNumber, CustomerName: item.CustomerName,
			DocumentDate: item.DocumentDate, DueDate: item.DueDate, DaysOverdue: item.DaysOverdue,
			Gross: formatSatang(item.GrossSatang), Outstanding: formatSatang(item.OutstandingSatang), WebURL: item.WebURL,
		}
	}
	var exportsQueue *dashboardExportQueueJSON
	if report.Queues.RecentExports != nil {
		items := make([]dashboardExportItemJSON, len(report.Queues.RecentExports.Items))
		for i, item := range report.Queues.RecentExports.Items {
			contentURL := ""
			if item.CanDownload {
				contentURL = "/api/v1/exports/" + item.ID + "/content"
			}
			items[i] = dashboardExportItemJSON{
				ID: item.ID, Status: item.Status, PeriodStart: item.PeriodStart, PeriodEnd: item.PeriodEnd,
				DateBasis: item.DateBasis, Filename: item.Filename,
				CreatedAt: item.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
				ExpiresAt: item.ExpiresAt.UTC().Format("2006-01-02T15:04:05Z"),
				Expired:   item.Expired, WebURL: item.WebURL, ContentURL: contentURL,
			}
		}
		exportsQueue = &dashboardExportQueueJSON{
			TotalCount: report.Queues.RecentExports.TotalCount,
			WebURL:     links.Exports,
			Items:      items,
		}
	}
	m := report.Measures
	return dashboardJSON{
		Metadata: dashboardMetadataJSON{
			CompanyID: report.Metadata.CompanyID, CompanyLegalName: report.Metadata.CompanyLegalName,
			CompanyTaxID: report.Metadata.CompanyTaxID, Currency: report.Metadata.Currency,
			AsOfDate: report.Metadata.AsOfDate, SourceTimestamp: report.Metadata.SourceTimestamp.UTC().Format("2006-01-02T15:04:05Z"),
			SourceRevision: report.Metadata.SourceRevision,
		},
		Filter: report.Filter,
		Measures: dashboardMeasuresJSON{
			IssuedSales: dashboardSalesJSON{
				DateBasis: m.IssuedSales.DateBasis, DocumentStates: m.IssuedSales.DocumentStates,
				DocumentTypes: m.IssuedSales.DocumentTypes, Count: m.IssuedSales.Count,
				InvoiceCount: m.IssuedSales.InvoiceCount, CreditNoteCount: m.IssuedSales.CreditNoteCount,
				DebitNoteCount: m.IssuedSales.DebitNoteCount, TaxableBase: formatSatang(m.IssuedSales.TaxableBaseSatang),
				VAT: formatSatang(m.IssuedSales.VATSatang), Gross: formatSatang(m.IssuedSales.GrossSatang),
				ExpectedWithholding: formatSatang(m.IssuedSales.ExpectedWithholdingSatang),
				Currency:            report.Metadata.Currency, WebURL: links.IssuedSales,
			},
			ApprovedExpenses: dashboardExpenseJSON{
				DateBasis: m.ApprovedExpenses.DateBasis, DocumentStates: m.ApprovedExpenses.DocumentStates,
				Count: m.ApprovedExpenses.Count, TaxableBase: formatSatang(m.ApprovedExpenses.TaxableBaseSatang),
				VAT: formatSatang(m.ApprovedExpenses.VATSatang), Gross: formatSatang(m.ApprovedExpenses.GrossSatang),
				ExpectedWithholding: formatSatang(m.ApprovedExpenses.ExpectedWithholdingSatang),
				Currency:            report.Metadata.Currency, WebURL: links.ApprovedExpenses,
			},
			CashMovement: dashboardCashJSON{
				DateBasis: m.CashMovement.DateBasis, IsBankBalance: false,
				IncomingCount: m.CashMovement.IncomingCount, IncomingCash: formatSatang(m.CashMovement.IncomingCashSatang),
				IncomingConfirmedWithholding: formatSatang(m.CashMovement.IncomingConfirmedWithholdingSatang),
				OutgoingCount:                m.CashMovement.OutgoingCount, OutgoingCash: formatSatang(m.CashMovement.OutgoingCashSatang),
				OutgoingConfirmedWithholding: formatSatang(m.CashMovement.OutgoingConfirmedWithholdingSatang),
				PaymentAllocationCount:       m.CashMovement.PaymentAllocationCount,
				NetCashMovement:              formatSatang(m.CashMovement.NetCashMovementSatang),
				ConfirmedWithholdingCount:    m.CashMovement.ConfirmedWithholdingCount,
				ConfirmedWithholding:         formatSatang(m.CashMovement.ConfirmedWithholdingSatang),
				Currency:                     report.Metadata.Currency, WebURL: links.Payables,
			},
			OutstandingReceivables: dashboardBalanceJSON{
				DateBasis: m.OutstandingReceivables.DateBasis, DocumentStates: m.OutstandingReceivables.DocumentStates,
				DocumentCount: m.OutstandingReceivables.DocumentCount, OpenDocumentCount: m.OutstandingReceivables.OpenDocumentCount,
				Gross: formatSatang(m.OutstandingReceivables.GrossSatang), CashSettled: formatSatang(m.OutstandingReceivables.CashSettledSatang),
				ExpectedWithholding:    formatSatang(m.OutstandingReceivables.ExpectedWithholdingSatang),
				ConfirmedWithholding:   formatSatang(m.OutstandingReceivables.ConfirmedWithholdingSatang),
				OutstandingCash:        formatSatang(m.OutstandingReceivables.OutstandingCashSatang),
				OutstandingWithholding: formatSatang(m.OutstandingReceivables.OutstandingWithholdingSatang),
				OutstandingTotal:       formatSatang(m.OutstandingReceivables.OutstandingTotalSatang),
				Currency:               report.Metadata.Currency, WebURL: links.InvoiceReceivables,
			},
			OutstandingPayables: dashboardBalanceJSON{
				DateBasis: m.OutstandingPayables.DateBasis, DocumentStates: m.OutstandingPayables.DocumentStates,
				DocumentCount: m.OutstandingPayables.DocumentCount, OpenDocumentCount: m.OutstandingPayables.OpenDocumentCount,
				Gross: formatSatang(m.OutstandingPayables.GrossSatang), CashSettled: formatSatang(m.OutstandingPayables.CashSettledSatang),
				ExpectedWithholding:    formatSatang(m.OutstandingPayables.ExpectedWithholdingSatang),
				ConfirmedWithholding:   formatSatang(m.OutstandingPayables.ConfirmedWithholdingSatang),
				OutstandingCash:        formatSatang(m.OutstandingPayables.OutstandingCashSatang),
				OutstandingWithholding: formatSatang(m.OutstandingPayables.OutstandingWithholdingSatang),
				OutstandingTotal:       formatSatang(m.OutstandingPayables.OutstandingTotalSatang),
				Currency:               report.Metadata.Currency, WebURL: links.OutstandingPayables,
			},
			OpenPurchaseCommitments: dashboardCommitmentJSON{
				DateBasis: m.OpenPurchaseCommitments.DateBasis, DocumentStates: m.OpenPurchaseCommitments.DocumentStates,
				ExcludedFromExpenses: m.OpenPurchaseCommitments.ExcludedFromExpenses,
				Count:                m.OpenPurchaseCommitments.Count, LinkedBillCount: m.OpenPurchaseCommitments.LinkedBillCount,
				TaxableBase: formatSatang(m.OpenPurchaseCommitments.TaxableBaseSatang),
				VAT:         formatSatang(m.OpenPurchaseCommitments.VATSatang), Gross: formatSatang(m.OpenPurchaseCommitments.GrossSatang),
				Net: formatSatang(m.OpenPurchaseCommitments.NetSatang), Currency: report.Metadata.Currency, WebURL: links.OpenPurchases,
			},
		},
		ExportSummary: summary,
		Trend:         dashboardTrendJSON{Granularity: report.Trend.Granularity, Buckets: buckets},
		Queues: dashboardQueuesJSON{
			AsOfDate: report.Queues.AsOfDate,
			Drafts: dashboardDraftQueueJSON{
				TotalCount: report.Queues.Drafts.TotalCount, ExpenseCount: report.Queues.Drafts.ExpenseCount,
				PurchaseOrderCount: report.Queues.Drafts.PurchaseOrderCount, SalesCount: report.Queues.Drafts.SalesCount,
				Items: draftItems,
			},
			ExpensesAwaitingReview: dashboardExpenseQueueJSON{
				TotalCount: report.Queues.ExpensesAwaitingReview.TotalCount,
				TotalGross: formatSatang(report.Queues.ExpensesAwaitingReview.TotalGrossSatang),
				WebURL:     links.SubmittedExpenses,
				Items:      reviewItems,
			},
			OverdueInvoices: dashboardOverdueQueueJSON{
				TotalCount:       report.Queues.OverdueInvoices.TotalCount,
				TotalOutstanding: formatSatang(report.Queues.OverdueInvoices.TotalOutstandingSatang),
				Note:             "Supplier bills do not record due dates in the MVP; review unpaid bills on /payables/outstanding.",
				WebURL:           links.CompanyWideIssuedInvoices,
				Items:            overdueItems,
			},
			RecentExports: exportsQueue,
		},
		Disclaimers: report.Disclaimers,
	}
}
