package httpapi

import (
	"errors"
	"net/http"

	"agentaccount/accounting"
)

type dashboardTrendRowView struct {
	Bucket           string
	IssuedSales      string
	ApprovedExpenses string
	IncomingCash     string
	OutgoingCash     string
	NetCashMovement  string
	SalesBarWidth    int
	ExpensesBarWidth int
	SalesNegative    bool
}

type dashboardPageView struct {
	CompanyLegalName string
	CompanyTaxID     string
	Currency         string
	AsOfDate         string
	SourceTimestamp  string
	SourceRevision   string
	Filter           accounting.DashboardFilter
	SalesBasisNote   bool
	Sales            dashboardSalesJSON
	Expenses         dashboardExpenseJSON
	Cash             dashboardCashJSON
	Receivables      dashboardBalanceJSON
	Payables         dashboardBalanceJSON
	Commitments      dashboardCommitmentJSON
	TrendGranularity string
	TrendRows        []dashboardTrendRowView
	Queues           dashboardQueuesJSON
	ShowExports      bool
	Links            dashboardLinks
	Disclaimers      []string
}

type paymentActivityPageView struct {
	CompanyLegalName string
	Currency         string
	AsOfDate         string
	SourceTimestamp  string
	SourceRevision   string
	Filter           accounting.PaymentActivityFilter
	Summary          dashboardCashJSON
	Items            []paymentActivityRowJSON
	OverviewURL      string
	Disclaimers      []string
}

type dashboardPage struct {
	basePage
	Dashboard       *dashboardPageView
	DashboardFilter accounting.DashboardFilter
}

type paymentActivityPage struct {
	basePage
	PaymentActivity       *paymentActivityPageView
	PaymentActivityFilter accounting.PaymentActivityFilter
}

func (s *Server) dashboardWebRoutes(r *webRouter) {
	if s.dashboard == nil {
		return
	}
	r.Get("/overview", s.webDashboard).
		Get("/dashboard", func(w http.ResponseWriter, req *http.Request, _ session) {
			target := "/overview"
			if req.URL.RawQuery != "" {
				target += "?" + req.URL.RawQuery
			}
			http.Redirect(w, req, target, http.StatusSeeOther)
		}).
		Get("/payments", s.webPayments)
}

func (s *Server) webDashboard(w http.ResponseWriter, r *http.Request, current session) {
	input := dashboardFilterFromRequest(r)
	report, err := s.dashboard.Get(r.Context(), current.actor, input)
	if err != nil {
		if errors.Is(err, accounting.ErrDashboardInvalid) {
			status := http.StatusBadRequest
			if isHTMX(r) {
				status = http.StatusOK
			}
			if input.DateBasis == "" {
				input.DateBasis = "document_date"
			}
			s.render(w, status, "dashboard", dashboardPage{
				basePage:        basePage{Actor: current.actor, CSRF: current.csrf, Section: "overview", Error: err.Error()},
				DashboardFilter: input,
			})
			return
		}
		s.webError(w, r, current, err)
		return
	}
	view := buildDashboardPageView(report, current.actor.CanExport())
	s.render(w, http.StatusOK, "dashboard", dashboardPage{
		basePage:        basePage{Actor: current.actor, CSRF: current.csrf, Section: "overview"},
		DashboardFilter: report.Filter, Dashboard: &view,
	})
}

func (s *Server) webPayments(w http.ResponseWriter, r *http.Request, current session) {
	input := paymentActivityFilterFromRequest(r)
	activity, err := s.dashboard.ListPaymentActivity(r.Context(), current.actor, input)
	if err != nil {
		if errors.Is(err, accounting.ErrDashboardInvalid) {
			status := http.StatusBadRequest
			if isHTMX(r) {
				status = http.StatusOK
			}
			s.render(w, status, "payments-list", paymentActivityPage{
				basePage:              basePage{Actor: current.actor, CSRF: current.csrf, Section: "payments", Error: err.Error()},
				PaymentActivityFilter: input,
			})
			return
		}
		s.webError(w, r, current, err)
		return
	}
	payload := toPaymentActivityJSON(activity)
	view := paymentActivityPageView{
		CompanyLegalName: payload.Metadata.CompanyLegalName,
		Currency:         payload.Metadata.Currency,
		AsOfDate:         payload.Metadata.AsOfDate,
		SourceTimestamp:  activity.Metadata.SourceTimestamp.UTC().Format("2006-01-02 15:04:05 UTC"),
		SourceRevision:   payload.Metadata.SourceRevision,
		Filter:           activity.Filter,
		Summary:          payload.Summary,
		Items:            payload.Items,
		OverviewURL: queryWithParams("/overview", map[string]string{
			"from": activity.Filter.PeriodStart, "to": activity.Filter.PeriodEnd, "time_zone": activity.Filter.TimeZone,
		}),
		Disclaimers: activity.Disclaimers,
	}
	s.render(w, http.StatusOK, "payments-list", paymentActivityPage{
		basePage:              basePage{Actor: current.actor, CSRF: current.csrf, Section: "payments"},
		PaymentActivityFilter: activity.Filter, PaymentActivity: &view,
	})
}

func buildDashboardPageView(report accounting.Dashboard, canExport bool) dashboardPageView {
	links := buildDashboardLinks(report.Filter, canExport)
	payload := toDashboardJSON(report, links)
	maxTrend := int64(0)
	for _, b := range report.Trend.Buckets {
		salesMag := absInt64(b.IssuedSalesSatang)
		if salesMag > maxTrend {
			maxTrend = salesMag
		}
		expMag := absInt64(b.ApprovedExpensesSatang)
		if expMag > maxTrend {
			maxTrend = expMag
		}
	}
	trendRows := make([]dashboardTrendRowView, len(report.Trend.Buckets))
	for i, b := range report.Trend.Buckets {
		trendRows[i] = dashboardTrendRowView{
			Bucket:           b.Bucket,
			IssuedSales:      payload.Trend.Buckets[i].IssuedSales,
			ApprovedExpenses: payload.Trend.Buckets[i].ApprovedExpenses,
			IncomingCash:     payload.Trend.Buckets[i].IncomingCash,
			OutgoingCash:     payload.Trend.Buckets[i].OutgoingCash,
			NetCashMovement:  payload.Trend.Buckets[i].NetCashMovement,
			SalesBarWidth:    trendBarWidth(b.IssuedSalesSatang, maxTrend),
			ExpensesBarWidth: trendBarWidth(b.ApprovedExpensesSatang, maxTrend),
			SalesNegative:    b.IssuedSalesSatang < 0,
		}
	}
	return dashboardPageView{
		CompanyLegalName: payload.Metadata.CompanyLegalName,
		CompanyTaxID:     payload.Metadata.CompanyTaxID,
		Currency:         payload.Metadata.Currency,
		AsOfDate:         payload.Metadata.AsOfDate,
		SourceTimestamp:  report.Metadata.SourceTimestamp.UTC().Format("2006-01-02 15:04:05 UTC"),
		SourceRevision:   payload.Metadata.SourceRevision,
		Filter:           report.Filter,
		SalesBasisNote:   report.Filter.DateBasis == "tax_date",
		Sales:            payload.Measures.IssuedSales,
		Expenses:         payload.Measures.ApprovedExpenses,
		Cash:             payload.Measures.CashMovement,
		Receivables:      payload.Measures.OutstandingReceivables,
		Payables:         payload.Measures.OutstandingPayables,
		Commitments:      payload.Measures.OpenPurchaseCommitments,
		TrendGranularity: report.Trend.Granularity,
		TrendRows:        trendRows,
		Queues:           payload.Queues,
		ShowExports:      canExport && payload.Queues.RecentExports != nil,
		Links:            links,
		Disclaimers:      report.Disclaimers,
	}
}

func absInt64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func trendBarWidth(valueSatang, maxSatang int64) int {
	mag := absInt64(valueSatang)
	if mag == 0 || maxSatang <= 0 {
		return 0
	}
	width := int((mag * 100) / maxSatang)
	if width < 4 {
		return 4
	}
	if width > 100 {
		return 100
	}
	return width
}
