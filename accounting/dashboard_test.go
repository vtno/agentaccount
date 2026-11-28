package accounting_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/party"
)

type dashboardFakeReader struct {
	timeZone       string
	gotFilter      accounting.DashboardFilter
	gotAsOfDate    string
	gotIncludeExp  bool
	report         accounting.Dashboard
	timeZoneErr    error
	readErr        error
	forceExportRow bool
}

func (f *dashboardFakeReader) ExportTimeZone(_ context.Context, companyID string) (string, error) {
	if f.timeZoneErr != nil {
		return "", f.timeZoneErr
	}
	if companyID != f.report.Metadata.CompanyID {
		return "", accounting.ErrNotFound
	}
	return f.timeZone, nil
}

func (f *dashboardFakeReader) ReadDashboard(_ context.Context, companyID string, filter accounting.DashboardFilter, asOfDate string, _ time.Time, includeExports bool) (accounting.Dashboard, error) {
	if f.readErr != nil {
		return accounting.Dashboard{}, f.readErr
	}
	if companyID != f.report.Metadata.CompanyID {
		return accounting.Dashboard{}, accounting.ErrNotFound
	}
	f.gotFilter = filter
	f.gotAsOfDate = asOfDate
	f.gotIncludeExp = includeExports
	out := f.report
	out.Filter = filter
	out.Metadata.AsOfDate = asOfDate
	out.Queues.AsOfDate = asOfDate
	if !includeExports && !f.forceExportRow {
		out.Queues.RecentExports = nil
	}
	return out, nil
}

func validDashboardFixture(companyID string) accounting.Dashboard {
	filter := accounting.DashboardFilter{PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30", DateBasis: "document_date", TimeZone: "Asia/Bangkok"}
	return accounting.Dashboard{
		Metadata: accounting.DashboardMetadata{
			CompanyID: companyID, CompanyLegalName: "Fictional Siam Co.", CompanyTaxID: "0105551111111",
			Currency: "THB", AsOfDate: "2026-11-15", SourceRevision: "rev-001", SourceTimestamp: time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC),
		},
		Filter: filter,
		Measures: accounting.DashboardMeasures{
			IssuedSales: accounting.DashboardSalesMeasure{
				DateBasis: "document_date", DocumentStates: []string{"issued"}, DocumentTypes: []string{"invoice", "credit_note", "debit_note"},
				Count: 2, InvoiceCount: 1, CreditNoteCount: 1, TaxableBaseSatang: 100000, VATSatang: 7000, GrossSatang: 107000, ExpectedWithholdingSatang: 3000,
			},
			ApprovedExpenses: accounting.DashboardExpenseMeasure{
				DateBasis: "document_date", DocumentStates: []string{"approved"},
				Count: 1, TaxableBaseSatang: 35000, VATSatang: 2100, GrossSatang: 37100, ExpectedWithholdingSatang: 1050,
			},
			CashMovement: accounting.DashboardCashMeasure{
				DateBasis: "payment_date", IncomingCount: 1, IncomingCashSatang: 30000, IncomingConfirmedWithholdingSatang: 300,
				OutgoingCount: 1, OutgoingCashSatang: 10000, OutgoingConfirmedWithholdingSatang: 500,
				PaymentAllocationCount: 2, NetCashMovementSatang: 20000, ConfirmedWithholdingCount: 2, ConfirmedWithholdingSatang: 800,
			},
			OutstandingReceivables: accounting.DashboardBalanceMeasure{
				DateBasis: "document_date", DocumentStates: []string{"issued"}, DocumentCount: 2, OpenDocumentCount: 1,
				GrossSatang: 107000, CashSettledSatang: 30000, ExpectedWithholdingSatang: 3000, ConfirmedWithholdingSatang: 300,
				OutstandingCashSatang: 74000, OutstandingWithholdingSatang: 2700, OutstandingTotalSatang: 76700,
			},
			OutstandingPayables: accounting.DashboardBalanceMeasure{
				DateBasis: "document_date", DocumentStates: []string{"approved"}, DocumentCount: 1, OpenDocumentCount: 1,
				GrossSatang: 37100, CashSettledSatang: 10000, ExpectedWithholdingSatang: 1050, ConfirmedWithholdingSatang: 500,
				OutstandingCashSatang: 26050, OutstandingWithholdingSatang: 550, OutstandingTotalSatang: 26600,
			},
			OpenPurchaseCommitments: accounting.DashboardCommitmentMeasure{
				DateBasis: "document_date", DocumentStates: []string{"issued"}, ExcludedFromExpenses: true,
				Count: 1, LinkedBillCount: 1, TaxableBaseSatang: 50000, VATSatang: 3500, GrossSatang: 53500, NetSatang: 53500,
			},
		},
		ExportSummary: []accounting.ExportSummary{
			{Measure: "Issued sales", DateBasis: "document_date", Count: 2, AmountSatang: 107000, Currency: "THB"},
			{Measure: "Approved expenses", DateBasis: "document_date", Count: 1, AmountSatang: 37100, Currency: "THB"},
			{Measure: "Incoming cash", DateBasis: "payment_date", Count: 1, AmountSatang: 30000, Currency: "THB"},
			{Measure: "Outgoing cash", DateBasis: "payment_date", Count: 1, AmountSatang: 10000, Currency: "THB"},
			{Measure: "Net cash movement", DateBasis: "payment_date", Count: 2, AmountSatang: 20000, Currency: "THB"},
			{Measure: "Confirmed withholding", DateBasis: "payment_date", Count: 2, AmountSatang: 800, Currency: "THB"},
			{Measure: "Outstanding receivable", DateBasis: "document_date", Count: 2, AmountSatang: 76700, Currency: "THB"},
			{Measure: "Outstanding payable", DateBasis: "document_date", Count: 1, AmountSatang: 26600, Currency: "THB"},
		},
		Trend: accounting.DashboardTrend{
			Granularity: "day",
			Buckets: []accounting.DashboardTrendBucket{
				{Bucket: "2026-11-14", ApprovedExpensesSatang: 37100},
				{Bucket: "2026-11-15", IssuedSalesSatang: 107000, IncomingCashSatang: 30000, OutgoingCashSatang: 10000, NetCashMovementSatang: 20000},
			},
		},
		Queues: accounting.DashboardQueues{
			AsOfDate: "2026-11-15",
			RecentExports: &accounting.DashboardExportQueue{
				TotalCount: 1,
				Items:      []accounting.DashboardExportItem{{ID: "exp-job-1", Status: accounting.ExportSucceeded, WebURL: "/exports/exp-job-1", CanDownload: true}},
			},
		},
	}
}

func TestDashboardServiceAuthorizationTimezoneDefaultsAndValidation(t *testing.T) {
	// 2026-11-30T18:30:00Z is already 2026-12-01 01:30 in Asia/Bangkok.
	clock := &exportTestClock{now: time.Date(2026, 11, 30, 18, 30, 0, 0, time.UTC)}
	base := validDashboardFixture("company-th")
	reader := &dashboardFakeReader{timeZone: "Asia/Bangkok", report: base}
	service := accounting.NewDashboard(reader, clock)

	if _, err := service.Get(context.Background(), party.Actor{}, accounting.DashboardFilter{}); !errors.Is(err, accounting.ErrDashboardPermission) {
		t.Fatalf("unauthenticated error = %v", err)
	}

	for _, role := range []party.Role{party.RolePreparer, party.RoleApprover, party.RoleOwner, party.RoleAccountant} {
		reader.forceExportRow = true
		got, err := service.Get(context.Background(), party.Actor{UserID: "u-" + string(role), CompanyID: "company-th", Role: role}, accounting.DashboardFilter{})
		if err != nil {
			t.Fatalf("role %s get error = %v", role, err)
		}
		if got.Filter.PeriodStart != "2026-12-01" || got.Filter.PeriodEnd != "2026-12-01" || got.Filter.DateBasis != "document_date" || got.Filter.TimeZone != "Asia/Bangkok" || got.Metadata.AsOfDate != "2026-12-01" {
			t.Fatalf("normalized default window for %s = %+v, asOf=%s", role, got.Filter, got.Metadata.AsOfDate)
		}
		wantExports := role == party.RoleOwner || role == party.RoleAccountant
		if reader.gotIncludeExp != wantExports {
			t.Fatalf("role %s includeExports = %v, want %v", role, reader.gotIncludeExp, wantExports)
		}
		if (got.Queues.RecentExports != nil) != wantExports {
			t.Fatalf("role %s RecentExports present = %v, want %v", role, got.Queues.RecentExports != nil, wantExports)
		}
		if len(got.Disclaimers) < 3 {
			t.Fatalf("expected accounting disclaimers, got %+v", got.Disclaimers)
		}
	}

	badFilters := []accounting.DashboardFilter{
		{PeriodStart: "2026-11-30", PeriodEnd: "2026-11-01"},
		{PeriodStart: "bad", PeriodEnd: "2026-11-30"},
		{PeriodStart: "2026-11-01", PeriodEnd: "bad"},
		{PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30", DateBasis: "payment_date"},
		{PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30", TimeZone: "Mars/Olympus"},
	}
	owner := party.Actor{UserID: "u-owner", CompanyID: "company-th", Role: party.RoleOwner}
	for _, input := range badFilters {
		if _, err := service.Get(context.Background(), owner, input); !errors.Is(err, accounting.ErrDashboardInvalid) {
			t.Fatalf("filter %+v error = %v, want ErrDashboardInvalid", input, err)
		}
	}
}

func TestDashboardValidationCatchesMismatchesAndTrendGranularity(t *testing.T) {
	if g, err := accounting.DashboardTrendGranularity("2026-11-01", "2026-11-30"); err != nil || g != "day" {
		t.Fatalf("day granularity = %q, %v", g, err)
	}
	if g, err := accounting.DashboardTrendGranularity("2026-01-01", "2026-12-31"); err != nil || g != "month" {
		t.Fatalf("month granularity = %q, %v", g, err)
	}
	if g, err := accounting.DashboardTrendGranularity("2022-01-01", "2026-12-31"); err != nil || g != "year" {
		t.Fatalf("year granularity = %q, %v", g, err)
	}

	valid := validDashboardFixture("company-th")
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid fixture failed: %v", err)
	}

	poIncluded := validDashboardFixture("company-th")
	poIncluded.Measures.OpenPurchaseCommitments.ExcludedFromExpenses = false
	if err := poIncluded.Validate(); !errors.Is(err, accounting.ErrDashboardInvalid) {
		t.Fatalf("expected PO exclusion error, got %v", err)
	}

	summaryMismatch := validDashboardFixture("company-th")
	summaryMismatch.ExportSummary[0].AmountSatang = 999999
	if err := summaryMismatch.Validate(); !errors.Is(err, accounting.ErrDashboardInvalid) {
		t.Fatalf("expected export summary mismatch, got %v", err)
	}

	trendMismatch := validDashboardFixture("company-th")
	trendMismatch.Trend.Buckets[0].ApprovedExpensesSatang = 1
	if err := trendMismatch.Validate(); !errors.Is(err, accounting.ErrDashboardInvalid) {
		t.Fatalf("expected trend mismatch, got %v", err)
	}
}
