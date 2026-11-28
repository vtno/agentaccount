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
	DraftExpenses                  string `json:"draft_expenses"`
	DraftPurchases                 string `json:"draft_purchases"`
	DraftSales                     string `json:"draft_sales"`
	IncomingPayments               string `json:"incoming_payments"`
	OutgoingPayments               string `json:"outgoing_payments"`
	NetCashPayments                string `json:"net_cash_payments"`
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
	IncomingWebURL               string `json:"incoming_web_url"`
	OutgoingCount                int    `json:"outgoing_count"`
	OutgoingCash                 string `json:"outgoing_cash"`
	OutgoingConfirmedWithholding string `json:"outgoing_confirmed_withholding"`
	OutgoingWebURL               string `json:"outgoing_web_url"`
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
	DocumentTypes          []string `json:"document_types"`
	DocumentCount          int      `json:"document_count"`
	OpenDocumentCount      int      `json:"open_document_count"`
	Gross                  string   `json:"gross"`
	CashSettled            string   `json:"cash_settled"`
	ExpectedWithholding    string   `json:"expected_withholding"`
	ConfirmedWithholding   string   `json:"confirmed_withholding"`
	OutstandingCash        string   `json:"outstanding_cash"`
	OutstandingWithholding string   `json:"outstanding_withholding"`
	OutstandingTotal       string   `json:"outstanding_total"`
	SignedAdjustments      string   `json:"signed_adjustments,omitempty"`
	NetAfterAdjustments    string   `json:"net_after_adjustments"`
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

type paymentActivityJSON struct {
	Metadata    dashboardMetadataJSON            `json:"metadata"`
	Filter      accounting.PaymentActivityFilter `json:"filter"`
	Summary     dashboardCashJSON                `json:"summary"`
	Items       []paymentActivityRowJSON         `json:"items"`
	Disclaimers []string                         `json:"disclaimers"`
}

type paymentActivityRowJSON struct {
	PaymentID         string `json:"payment_id"`
	ReversedPaymentID string `json:"reversed_payment_id,omitempty"`
	PaymentDate       string `json:"payment_date"`
	Direction         string `json:"direction"`
	Method            string `json:"method,omitempty"`
	DocumentType      string `json:"document_type"`
	DocumentID        string `json:"document_id"`
	DocumentNumber    string `json:"document_number"`
	Cash              string `json:"cash"`
	Withholding       string `json:"withholding"`
	PaymentReference  string `json:"payment_reference,omitempty"`
	WebURL            string `json:"web_url"`
	DocumentWebURL    string `json:"document_web_url"`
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

func paymentActivityFilterFromRequest(r *http.Request) accounting.PaymentActivityFilter {
	query := r.URL.Query()
	return accounting.PaymentActivityFilter{
		PeriodStart: strings.TrimSpace(query.Get("from")),
		PeriodEnd:   strings.TrimSpace(query.Get("to")),
		Direction:   strings.TrimSpace(query.Get("direction")),
		TimeZone:    strings.TrimSpace(query.Get("time_zone")),
	}
}

func queryWithParams(base string, values map[string]string) string {
	params := url.Values{}
	for key, value := range values {
		if value != "" {
			params.Set(key, value)
		}
	}
	if encoded := params.Encode(); encoded != "" {
		return base + "?" + encoded
	}
	return base
}

func recordWebURL(recordType, id string) string {
	escaped := url.PathEscape(id)
	switch recordType {
	case "expense":
		return "/expenses/" + escaped
	case "purchase_order":
		return "/purchases/" + escaped
	default:
		return "/sales/" + escaped
	}
}

func paymentActivityWebURL(row accounting.ExportPayment) (string, string, string) {
	targetID := row.PaymentID
	if row.ReversedPaymentID != "" {
		targetID = row.ReversedPaymentID
	}
	escapedPayment := url.PathEscape(targetID)
	escapedDoc := url.PathEscape(row.DocumentID)
	if row.Direction == "incoming" {
		return "/payments/incoming/" + escapedPayment, "invoice", "/sales/" + escapedDoc
	}
	return "/payments/" + escapedPayment, "expense", "/expenses/" + escapedDoc
}

func buildDashboardLinks(filter accounting.DashboardFilter, canExport bool) dashboardLinksJSON {
	paymentURL := func(direction string) string {
		return queryWithParams("/payments", map[string]string{
			"direction": direction,
			"from":      filter.PeriodStart,
			"to":        filter.PeriodEnd,
			"time_zone": filter.TimeZone,
		})
	}
	links := dashboardLinksJSON{
		Overview: queryWithParams("/overview", map[string]string{
			"from": filter.PeriodStart, "to": filter.PeriodEnd, "date_basis": filter.DateBasis, "time_zone": filter.TimeZone,
		}),
		IssuedSales: queryWithParams("/sales", map[string]string{
			"scope": "recognized", "status": "issued", "from": filter.PeriodStart, "to": filter.PeriodEnd, "date_basis": filter.DateBasis,
		}),
		InvoiceReceivables: queryWithParams("/sales", map[string]string{
			"type": "invoice", "status": "issued", "from": filter.PeriodStart, "to": filter.PeriodEnd, "date_basis": filter.DateBasis,
		}),
		ApprovedExpenses: queryWithParams("/expenses", map[string]string{
			"status": "approved", "from": filter.PeriodStart, "to": filter.PeriodEnd,
		}),
		SubmittedExpenses:              "/expenses?status=submitted",
		DraftExpenses:                  "/expenses?status=draft",
		DraftPurchases:                 "/purchases?status=draft",
		DraftSales:                     "/sales?scope=all&status=draft",
		IncomingPayments:               paymentURL("incoming"),
		OutgoingPayments:               paymentURL("outgoing"),
		NetCashPayments:                paymentURL(""),
		CompanyWideIssuedInvoices:      "/sales?type=invoice&status=issued",
		CompanyWideOutstandingPayables: "/payables/outstanding",
		Payables:                       queryWithParams("/payables", map[string]string{"from": filter.PeriodStart, "to": filter.PeriodEnd}),
		OutstandingPayables:            queryWithParams("/payables/outstanding", map[string]string{"from": filter.PeriodStart, "to": filter.PeriodEnd}),
		OpenPurchases:                  queryWithParams("/purchases", map[string]string{"status": "issued", "from": filter.PeriodStart, "to": filter.PeriodEnd}),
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
		{Action: "list_sales", Method: http.MethodGet, Href: queryWithParams("/api/v1/sales", map[string]string{
			"scope": "recognized", "status": "issued", "from": report.Filter.PeriodStart, "to": report.Filter.PeriodEnd, "date_basis": report.Filter.DateBasis,
		})},
		{Action: "list_expenses", Method: http.MethodGet, Href: queryWithParams("/api/v1/expenses", map[string]string{
			"status": "approved", "from": report.Filter.PeriodStart, "to": report.Filter.PeriodEnd,
		})},
		{Action: "list_payments", Method: http.MethodGet, Href: queryWithParams("/api/v1/payments", map[string]string{
			"from": report.Filter.PeriodStart, "to": report.Filter.PeriodEnd, "time_zone": report.Filter.TimeZone,
		})},
		{Action: "list_outstanding_payables", Method: http.MethodGet, Href: queryWithParams("/api/v1/payables/outstanding", map[string]string{
			"from": report.Filter.PeriodStart, "to": report.Filter.PeriodEnd,
		})},
		{Action: "list_open_purchase_orders", Method: http.MethodGet, Href: queryWithParams("/api/v1/purchase-orders", map[string]string{
			"status": "issued", "from": report.Filter.PeriodStart, "to": report.Filter.PeriodEnd,
		})},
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

func (s *Server) apiPaymentActivity(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	activity, err := s.dashboard.ListPaymentActivity(r.Context(), actor, paymentActivityFilterFromRequest(r))
	if err != nil {
		s.writeServiceError(w, r, actor, "", err)
		return
	}
	payload := toPaymentActivityJSON(activity)
	webURL := queryWithParams("/payments", map[string]string{
		"direction": activity.Filter.Direction, "from": activity.Filter.PeriodStart, "to": activity.Filter.PeriodEnd, "time_zone": activity.Filter.TimeZone,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"payment_activity": payload,
		"web_url":          webURL,
		"next_actions": []actionJSON{
			{Action: "get_dashboard", Method: http.MethodGet, Href: queryWithParams("/api/v1/dashboard", map[string]string{
				"from": activity.Filter.PeriodStart, "to": activity.Filter.PeriodEnd, "time_zone": activity.Filter.TimeZone,
			})},
		},
	})
}

func toDashboardMetadataJSON(m accounting.DashboardMetadata) dashboardMetadataJSON {
	return dashboardMetadataJSON{
		CompanyID:        m.CompanyID,
		CompanyLegalName: m.CompanyLegalName,
		CompanyTaxID:     m.CompanyTaxID,
		Currency:         m.Currency,
		AsOfDate:         m.AsOfDate,
		SourceTimestamp:  m.SourceTimestamp.UTC().Format("2006-01-02T15:04:05Z"),
		SourceRevision:   m.SourceRevision,
	}
}

func toDashboardCashJSON(c accounting.DashboardCashMeasure, currency, incomingURL, outgoingURL, netURL string) dashboardCashJSON {
	return dashboardCashJSON{
		DateBasis:                    c.DateBasis,
		IsBankBalance:                false,
		IncomingCount:                c.IncomingCount,
		IncomingCash:                 formatSatang(c.IncomingCashSatang),
		IncomingConfirmedWithholding: formatSatang(c.IncomingConfirmedWithholdingSatang),
		IncomingWebURL:               incomingURL,
		OutgoingCount:                c.OutgoingCount,
		OutgoingCash:                 formatSatang(c.OutgoingCashSatang),
		OutgoingConfirmedWithholding: formatSatang(c.OutgoingConfirmedWithholdingSatang),
		OutgoingWebURL:               outgoingURL,
		PaymentAllocationCount:       c.PaymentAllocationCount,
		NetCashMovement:              formatSatang(c.NetCashMovementSatang),
		ConfirmedWithholdingCount:    c.ConfirmedWithholdingCount,
		ConfirmedWithholding:         formatSatang(c.ConfirmedWithholdingSatang),
		Currency:                     currency,
		WebURL:                       netURL,
	}
}

func toDashboardBalanceJSON(b accounting.DashboardBalanceMeasure, currency, webURL string, includeAdjustments bool) dashboardBalanceJSON {
	signed := ""
	if includeAdjustments {
		signed = formatSatang(b.SignedAdjustmentsSatang)
	}
	return dashboardBalanceJSON{
		DateBasis:              b.DateBasis,
		DocumentStates:         b.DocumentStates,
		DocumentTypes:          b.DocumentTypes,
		DocumentCount:          b.DocumentCount,
		OpenDocumentCount:      b.OpenDocumentCount,
		Gross:                  formatSatang(b.GrossSatang),
		CashSettled:            formatSatang(b.CashSettledSatang),
		ExpectedWithholding:    formatSatang(b.ExpectedWithholdingSatang),
		ConfirmedWithholding:   formatSatang(b.ConfirmedWithholdingSatang),
		OutstandingCash:        formatSatang(b.OutstandingCashSatang),
		OutstandingWithholding: formatSatang(b.OutstandingWithholdingSatang),
		OutstandingTotal:       formatSatang(b.OutstandingTotalSatang),
		SignedAdjustments:      signed,
		NetAfterAdjustments:    formatSatang(b.NetAfterAdjustmentsSatang),
		Currency:               currency,
		WebURL:                 webURL,
	}
}

func toPaymentActivityJSON(activity accounting.PaymentActivity) paymentActivityJSON {
	rows := make([]paymentActivityRowJSON, len(activity.Items))
	for i, item := range activity.Items {
		webURL, docType, docURL := paymentActivityWebURL(item)
		rows[i] = paymentActivityRowJSON{
			PaymentID:         item.PaymentID,
			ReversedPaymentID: item.ReversedPaymentID,
			PaymentDate:       item.PaymentDate,
			Direction:         item.Direction,
			Method:            item.Method,
			DocumentType:      docType,
			DocumentID:        item.DocumentID,
			DocumentNumber:    item.DocumentNumber,
			Cash:              formatSatang(item.CashSatang),
			Withholding:       formatSatang(item.WithholdingSatang),
			PaymentReference:  item.PaymentReference,
			WebURL:            webURL,
			DocumentWebURL:    docURL,
		}
	}
	incomingURL := queryWithParams("/payments", map[string]string{
		"direction": "incoming", "from": activity.Filter.PeriodStart, "to": activity.Filter.PeriodEnd, "time_zone": activity.Filter.TimeZone,
	})
	outgoingURL := queryWithParams("/payments", map[string]string{
		"direction": "outgoing", "from": activity.Filter.PeriodStart, "to": activity.Filter.PeriodEnd, "time_zone": activity.Filter.TimeZone,
	})
	netURL := queryWithParams("/payments", map[string]string{
		"from": activity.Filter.PeriodStart, "to": activity.Filter.PeriodEnd, "time_zone": activity.Filter.TimeZone,
	})
	return paymentActivityJSON{
		Metadata:    toDashboardMetadataJSON(activity.Metadata),
		Filter:      activity.Filter,
		Summary:     toDashboardCashJSON(activity.Summary, activity.Metadata.Currency, incomingURL, outgoingURL, netURL),
		Items:       rows,
		Disclaimers: activity.Disclaimers,
	}
}

func toDashboardQueuesJSON(queues accounting.DashboardQueues, links dashboardLinksJSON) dashboardQueuesJSON {
	draftItems := make([]dashboardDraftJSON, len(queues.Drafts.Items))
	for i, item := range queues.Drafts.Items {
		draftItems[i] = dashboardDraftJSON{
			RecordType: item.RecordType, ID: item.ID, DocumentNumber: item.DocumentNumber,
			CounterpartyName: item.CounterpartyName, DocumentDate: item.DocumentDate,
			Status: item.Status, Gross: formatSatang(item.GrossSatang), WebURL: recordWebURL(item.RecordType, item.ID),
		}
	}
	reviewItems := make([]dashboardExpenseItemJSON, len(queues.ExpensesAwaitingReview.Items))
	for i, item := range queues.ExpensesAwaitingReview.Items {
		reviewItems[i] = dashboardExpenseItemJSON{
			ID: item.ID, SupplierDocumentNumber: item.SupplierDocumentNumber, SupplierName: item.SupplierName,
			DocumentDate: item.DocumentDate, Gross: formatSatang(item.GrossSatang), WebURL: recordWebURL("expense", item.ID),
		}
	}
	overdueItems := make([]dashboardOverdueItemJSON, len(queues.OverdueInvoices.Items))
	for i, item := range queues.OverdueInvoices.Items {
		overdueItems[i] = dashboardOverdueItemJSON{
			ID: item.ID, DocumentNumber: item.DocumentNumber, CustomerName: item.CustomerName,
			DocumentDate: item.DocumentDate, DueDate: item.DueDate, DaysOverdue: item.DaysOverdue,
			Gross: formatSatang(item.GrossSatang), Outstanding: formatSatang(item.OutstandingSatang), WebURL: recordWebURL("invoice", item.ID),
		}
	}
	var exportsQueue *dashboardExportQueueJSON
	if queues.RecentExports != nil {
		items := make([]dashboardExportItemJSON, len(queues.RecentExports.Items))
		for i, item := range queues.RecentExports.Items {
			escaped := url.PathEscape(item.ID)
			contentURL := ""
			if item.CanDownload {
				contentURL = "/api/v1/exports/" + escaped + "/content"
			}
			items[i] = dashboardExportItemJSON{
				ID: item.ID, Status: item.Status, PeriodStart: item.PeriodStart, PeriodEnd: item.PeriodEnd,
				DateBasis: item.DateBasis, Filename: item.Filename,
				CreatedAt: item.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
				ExpiresAt: item.ExpiresAt.UTC().Format("2006-01-02T15:04:05Z"),
				Expired:   item.Expired, WebURL: "/exports/" + escaped, ContentURL: contentURL,
			}
		}
		exportsQueue = &dashboardExportQueueJSON{
			TotalCount: queues.RecentExports.TotalCount,
			WebURL:     links.Exports,
			Items:      items,
		}
	}
	return dashboardQueuesJSON{
		AsOfDate: queues.AsOfDate,
		Drafts: dashboardDraftQueueJSON{
			TotalCount: queues.Drafts.TotalCount, ExpenseCount: queues.Drafts.ExpenseCount,
			PurchaseOrderCount: queues.Drafts.PurchaseOrderCount, SalesCount: queues.Drafts.SalesCount,
			Items: draftItems,
		},
		ExpensesAwaitingReview: dashboardExpenseQueueJSON{
			TotalCount: queues.ExpensesAwaitingReview.TotalCount,
			TotalGross: formatSatang(queues.ExpensesAwaitingReview.TotalGrossSatang),
			WebURL:     links.SubmittedExpenses,
			Items:      reviewItems,
		},
		OverdueInvoices: dashboardOverdueQueueJSON{
			TotalCount:       queues.OverdueInvoices.TotalCount,
			TotalOutstanding: formatSatang(queues.OverdueInvoices.TotalOutstandingSatang),
			Note:             "Supplier bills do not record due dates in the MVP; review unpaid bills on /payables/outstanding.",
			WebURL:           links.CompanyWideIssuedInvoices,
			Items:            overdueItems,
		},
		RecentExports: exportsQueue,
	}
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
	m := report.Measures
	return dashboardJSON{
		Metadata: toDashboardMetadataJSON(report.Metadata),
		Filter:   report.Filter,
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
			CashMovement:           toDashboardCashJSON(m.CashMovement, report.Metadata.Currency, links.IncomingPayments, links.OutgoingPayments, links.NetCashPayments),
			OutstandingReceivables: toDashboardBalanceJSON(m.OutstandingReceivables, report.Metadata.Currency, links.InvoiceReceivables, true),
			OutstandingPayables:    toDashboardBalanceJSON(m.OutstandingPayables, report.Metadata.Currency, links.OutstandingPayables, false),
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
		Queues:        toDashboardQueuesJSON(report.Queues, links),
		Disclaimers:   report.Disclaimers,
	}
}
