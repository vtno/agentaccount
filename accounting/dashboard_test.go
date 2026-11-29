package accounting_test

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/party"
)

type dashboardFakeReader struct {
	timeZone       string
	gotFilter      accounting.DashboardFilter
	gotPayFilter   accounting.PaymentActivityFilter
	gotAsOfDate    string
	gotIncludeExp  bool
	snapshot       accounting.DashboardSnapshot
	timeZoneErr    error
	readErr        error
	forceExportRow bool
}

func (f *dashboardFakeReader) ExportTimeZone(_ context.Context, companyID string) (string, error) {
	if f.timeZoneErr != nil {
		return "", f.timeZoneErr
	}
	if companyID != f.snapshot.Metadata.CompanyID {
		return "", accounting.ErrNotFound
	}
	return f.timeZone, nil
}

func (f *dashboardFakeReader) ReadDashboardSnapshot(_ context.Context, companyID string, filter accounting.DashboardFilter, asOfDate string, includeExports bool) (accounting.DashboardSnapshot, error) {
	if f.readErr != nil {
		return accounting.DashboardSnapshot{}, f.readErr
	}
	if companyID != f.snapshot.Metadata.CompanyID {
		return accounting.DashboardSnapshot{}, accounting.ErrNotFound
	}
	f.gotFilter = filter
	f.gotAsOfDate = asOfDate
	f.gotIncludeExp = includeExports
	out := f.snapshot
	out.Metadata.AsOfDate = asOfDate
	if !includeExports && !f.forceExportRow {
		out.RecentExports = nil
	}
	return out, nil
}

func (f *dashboardFakeReader) ReadPaymentActivity(_ context.Context, companyID string, filter accounting.PaymentActivityFilter) (accounting.DashboardMetadata, []accounting.ExportPayment, error) {
	if f.readErr != nil {
		return accounting.DashboardMetadata{}, nil, f.readErr
	}
	if companyID != f.snapshot.Metadata.CompanyID {
		return accounting.DashboardMetadata{}, nil, accounting.ErrNotFound
	}
	f.gotPayFilter = filter
	var filtered []accounting.ExportPayment
	for _, row := range f.snapshot.Payments {
		if filter.Direction != "" && row.Direction != filter.Direction {
			continue
		}
		filtered = append(filtered, row)
	}
	return f.snapshot.Metadata, filtered, nil
}

func sampleDashboardSnapshot(companyID string) accounting.DashboardSnapshot {
	return accounting.DashboardSnapshot{
		Metadata: accounting.DashboardMetadata{
			CompanyID: companyID, CompanyLegalName: "Fictional Siam Co.", CompanyTaxID: "0105551111111",
			Currency: "THB", AsOfDate: "2026-11-15", SourceRevision: "rev-001", SourceTimestamp: time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC),
		},
		Expenses: []accounting.DashboardExpenseRow{
			{
				Expense: accounting.ExportExpense{
					DocumentID: "exp-1", DocumentNumber: "exp-1", DocumentDate: "2026-11-14",
					TaxableBaseSatang: 35000, VATSatang: 2100, GrossSatang: 37100, OutstandingSatang: 26600, Status: "approved",
				},
				ExpectedWithholdingSatang: 1050, CashSettledSatang: 10000, ConfirmedWithholdingSatang: 500,
			},
		},
		Sales: []accounting.DashboardSaleRow{
			{
				Sale: accounting.ExportSale{
					DocumentID: "inv-1", DocumentNumber: "INV-001", DocumentType: "invoice", IssueDate: "2026-11-15", TaxDate: "2026-11-15",
					TaxableBaseSatang: 200000, VATSatang: 14000, GrossSatang: 214000, WithholdingSatang: 6000, NetDueSatang: 208000,
					ReceivedSatang: 30000, OutstandingSatang: 183700, Status: "issued",
				},
				CashSettledSatang: 30000, ConfirmedWithholdingSatang: 300,
			},
			{
				Sale: accounting.ExportSale{
					DocumentID: "cn-1", DocumentNumber: "CN-001", DocumentType: "credit_note", IssueDate: "2026-11-15", TaxDate: "2026-11-17",
					TaxableBaseSatang: -100000, VATSatang: -7000, GrossSatang: -107000, WithholdingSatang: -3000, NetDueSatang: -104000,
					OutstandingSatang: -107000, AdjustmentSign: -1, Status: "issued",
				},
			},
		},
		Payments: []accounting.ExportPayment{
			{PaymentID: "pay-in-1", PaymentDate: "2026-11-15", Direction: "incoming", Method: "bank_transfer", DocumentID: "inv-1", CashSatang: 30000, WithholdingSatang: 300},
			{PaymentID: "pay-out-1", PaymentDate: "2026-11-15", Direction: "outgoing", Method: "bank_transfer", DocumentID: "exp-1", CashSatang: 10000, WithholdingSatang: 500},
		},
		OpenPurchases: []accounting.DashboardOpenPurchaseRow{
			{TaxableBaseSatang: 50000, VATSatang: 3500, GrossSatang: 53500, NetSatang: 53500, HasApprovedBill: true},
		},
		RecentExports: &accounting.DashboardExportSnapshot{
			TotalCount: 1,
			Jobs: []accounting.ExportJob{{
				ID:        "exp-job-1",
				Status:    accounting.ExportSucceeded,
				ExpiresAt: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC),
			}},
		},
		Now: time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC),
	}
}

func TestDashboardServiceCalculationRolesTimezoneAndBalanceSeparation(t *testing.T) {
	// 2026-11-30T18:30:00Z is already 2026-12-01 01:30 in Asia/Bangkok.
	clock := &exportTestClock{now: time.Date(2026, 11, 30, 18, 30, 0, 0, time.UTC)}
	reader := &dashboardFakeReader{timeZone: "Asia/Bangkok", snapshot: sampleDashboardSnapshot("company-th")}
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
		if reader.gotIncludeExp != wantExports || (got.Queues.RecentExports != nil) != wantExports {
			t.Fatalf("role %s export gating failed: include=%v recent=%+v", role, reader.gotIncludeExp, got.Queues.RecentExports)
		}
		if got.Measures.OutstandingReceivables.OutstandingTotalSatang != 183700 ||
			got.Measures.OutstandingReceivables.SignedAdjustmentsSatang != -107000 ||
			got.Measures.OutstandingReceivables.NetAfterAdjustmentsSatang != 76700 ||
			got.Measures.OutstandingReceivables.OpenDocumentCount != 1 ||
			got.Measures.OutstandingReceivables.DocumentCount != 1 {
			t.Fatalf("receivables separation = %+v", got.Measures.OutstandingReceivables)
		}
		if got.Measures.OpenPurchaseCommitments.ExcludedFromExpenses != true || got.Measures.ApprovedExpenses.GrossSatang != 37100 {
			t.Fatalf("PO commitment separation = %+v, expenses=%+v", got.Measures.OpenPurchaseCommitments, got.Measures.ApprovedExpenses)
		}
		if len(got.Disclaimers) < 3 {
			t.Fatalf("expected accounting disclaimers, got %+v", got.Disclaimers)
		}
	}

	// Verify standalone in-period credit note against prior/settled invoice keeps invoice receivable at 0 (never negative).
	creditOnlySnap := sampleDashboardSnapshot("company-th")
	creditOnlySnap.Sales = creditOnlySnap.Sales[1:]
	creditOnlyReader := &dashboardFakeReader{timeZone: "Asia/Bangkok", snapshot: creditOnlySnap}
	creditOnlyService := accounting.NewDashboard(creditOnlyReader, clock)
	owner := party.Actor{UserID: "u-owner", CompanyID: "company-th", Role: party.RoleOwner}
	creditOnly, err := creditOnlyService.Get(context.Background(), owner, accounting.DashboardFilter{PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30", DateBasis: "tax_date"})
	if err != nil {
		t.Fatal(err)
	}
	if creditOnly.Measures.OutstandingReceivables.OutstandingTotalSatang != 0 ||
		creditOnly.Measures.OutstandingReceivables.SignedAdjustmentsSatang != -107000 ||
		creditOnly.Measures.OutstandingReceivables.NetAfterAdjustmentsSatang != -107000 ||
		creditOnly.Measures.ApprovedExpenses.DateBasis != "document_date" ||
		creditOnly.ExportSummary[1].DateBasis != "document_date" ||
		creditOnly.ExportSummary[7].DateBasis != "document_date" {
		t.Fatalf("credit-only / tax_date basis invariants = %+v, summary=%+v", creditOnly.Measures.OutstandingReceivables, creditOnly.ExportSummary)
	}

	for _, input := range []accounting.DashboardFilter{
		{PeriodStart: "2026-11-30", PeriodEnd: "2026-11-01"},
		{PeriodStart: "bad", PeriodEnd: "2026-11-30"},
		{PeriodStart: "2026-11-01", PeriodEnd: "bad"},
		{PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30", DateBasis: "payment_date"},
		{PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30", TimeZone: "Mars/Olympus"},
	} {
		if _, err := service.Get(context.Background(), owner, input); !errors.Is(err, accounting.ErrDashboardInvalid) {
			t.Fatalf("filter %+v error = %v, want ErrDashboardInvalid", input, err)
		}
	}

	// Payment activity filters by direction and aggregates accurately.
	activity, err := service.ListPaymentActivity(context.Background(), owner, accounting.PaymentActivityFilter{
		PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30", Direction: "incoming",
	})
	if err != nil || len(activity.Items) != 1 || activity.Summary.IncomingCashSatang != 30000 || activity.Summary.OutgoingCashSatang != 0 {
		t.Fatalf("incoming activity = %+v, %v", activity, err)
	}
	if _, err := service.ListPaymentActivity(context.Background(), owner, accounting.PaymentActivityFilter{
		PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30", Direction: "sideways",
	}); !errors.Is(err, accounting.ErrDashboardInvalid) {
		t.Fatalf("expected invalid direction error, got %v", err)
	}
}

func TestDashboardOverflowReturnsErrDashboardInvalidAndValidateCatchesMismatches(t *testing.T) {
	if g, err := accounting.DashboardTrendGranularity("2026-11-01", "2026-11-30"); err != nil || g != "day" {
		t.Fatalf("day granularity = %q, %v", g, err)
	}
	if g, err := accounting.DashboardTrendGranularity("2026-01-01", "2026-12-31"); err != nil || g != "month" {
		t.Fatalf("month granularity = %q, %v", g, err)
	}
	if g, err := accounting.DashboardTrendGranularity("2022-01-01", "2026-12-31"); err != nil || g != "year" {
		t.Fatalf("year granularity = %q, %v", g, err)
	}

	overflowSnap := sampleDashboardSnapshot("company-th")
	overflowSnap.Expenses = append(overflowSnap.Expenses, accounting.DashboardExpenseRow{
		Expense: accounting.ExportExpense{DocumentID: "exp-overflow", DocumentDate: "2026-11-15", GrossSatang: math.MaxInt64, OutstandingSatang: math.MaxInt64},
	})
	_, err := accounting.BuildDashboard(accounting.DashboardFilter{PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30", DateBasis: "document_date", TimeZone: "Asia/Bangkok"}, overflowSnap)
	if !errors.Is(err, accounting.ErrDashboardInvalid) {
		t.Fatalf("overflow error = %v, want ErrDashboardInvalid", err)
	}

	filter := accounting.DashboardFilter{PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30", DateBasis: "document_date", TimeZone: "Asia/Bangkok"}
	valid, err := accounting.BuildDashboard(filter, sampleDashboardSnapshot("company-th"))
	if err != nil {
		t.Fatalf("BuildDashboard valid snapshot failed: %v", err)
	}

	poIncluded := valid
	poIncluded.Measures.OpenPurchaseCommitments.ExcludedFromExpenses = false
	if err := poIncluded.Validate(); !errors.Is(err, accounting.ErrDashboardInvalid) {
		t.Fatalf("expected PO exclusion error, got %v", err)
	}

	summaryMismatch := valid
	summaryMismatch.ExportSummary = append([]accounting.ExportSummary(nil), valid.ExportSummary...)
	summaryMismatch.ExportSummary[0].AmountSatang = 999999
	if err := summaryMismatch.Validate(); !errors.Is(err, accounting.ErrDashboardInvalid) {
		t.Fatalf("expected export summary mismatch, got %v", err)
	}

	trendMismatch := valid
	trendMismatch.Trend.Buckets = append([]accounting.DashboardTrendBucket(nil), valid.Trend.Buckets...)
	trendMismatch.Trend.Buckets[0].ApprovedExpensesSatang = 1
	if err := trendMismatch.Validate(); !errors.Is(err, accounting.ErrDashboardInvalid) {
		t.Fatalf("expected trend mismatch, got %v", err)
	}
}

func TestBuildDashboardQueuesOverdueDraftSignAndExportExpiry(t *testing.T) {
	snap := sampleDashboardSnapshot("company-th")
	snap.Metadata.AsOfDate = "2026-11-15"
	snap.Now = time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)
	snap.Drafts = accounting.DashboardDraftQueue{
		ExpenseCount:       1,
		PurchaseOrderCount: 1,
		SalesCount:         1,
		Items: []accounting.DashboardQueueItem{
			{RecordType: "credit_note", ID: "cn-draft", GrossSatang: 25000},
			{RecordType: "expense", ID: "exp-draft", GrossSatang: 10000},
		},
	}
	snap.OverdueCandidates = []accounting.DashboardOverdueCandidate{
		{ID: "settled", DueDate: "2026-10-01", GrossSatang: 10000, CashSettledSatang: 9700, ConfirmedWithholdingSatang: 300},
	}
	for i := 1; i <= 11; i++ {
		snap.SubmittedExpenses = append(snap.SubmittedExpenses, accounting.DashboardExpenseQueueItem{
			ID:           "sub-" + string(rune('a'+i)),
			DocumentDate: "2026-11-10",
			GrossSatang:  1500,
		})
		snap.OverdueCandidates = append(snap.OverdueCandidates, accounting.DashboardOverdueCandidate{
			ID:                "inv-" + string(rune('a'+i)),
			DueDate:           "2026-11-05",
			GrossSatang:       10000,
			CashSettledSatang: 2000,
		})
	}
	snap.RecentExports = &accounting.DashboardExportSnapshot{
		TotalCount: 3,
		Jobs: []accounting.ExportJob{
			{ID: "ok-fresh", Status: accounting.ExportSucceeded, ExpiresAt: snap.Now.Add(time.Hour)},
			{ID: "ok-expired", Status: accounting.ExportSucceeded, ExpiresAt: snap.Now},
			{ID: "failed-fresh", Status: accounting.ExportFailed, ExpiresAt: snap.Now.Add(time.Hour)},
		},
	}

	report, err := accounting.BuildDashboard(accounting.DashboardFilter{
		PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30", DateBasis: "document_date", TimeZone: "Asia/Bangkok",
	}, snap)
	if err != nil {
		t.Fatal(err)
	}
	if report.Queues.Drafts.TotalCount != 3 || report.Queues.Drafts.Items[0].GrossSatang != -25000 || report.Queues.Drafts.Items[1].GrossSatang != 10000 {
		t.Fatalf("draft queue normalization = %+v", report.Queues.Drafts)
	}
	if report.Queues.ExpensesAwaitingReview.TotalCount != 11 || len(report.Queues.ExpensesAwaitingReview.Items) != 10 ||
		report.Queues.ExpensesAwaitingReview.TotalGrossSatang != 16500 {
		t.Fatalf("submitted queue aggregation = %+v", report.Queues.ExpensesAwaitingReview)
	}
	if report.Queues.OverdueInvoices.TotalCount != 11 || len(report.Queues.OverdueInvoices.Items) != 10 ||
		report.Queues.OverdueInvoices.TotalOutstandingSatang != 88000 || report.Queues.OverdueInvoices.Items[0].DaysOverdue != 10 {
		t.Fatalf("overdue queue aggregation = %+v", report.Queues.OverdueInvoices)
	}
	exports := report.Queues.RecentExports
	if exports == nil || exports.TotalCount != 3 || len(exports.Items) != 3 ||
		!exports.Items[0].CanDownload || exports.Items[0].Expired ||
		exports.Items[1].CanDownload || !exports.Items[1].Expired ||
		exports.Items[2].CanDownload || exports.Items[2].Expired {
		t.Fatalf("recent exports expiry flags = %+v", exports)
	}

	overflowSubmitted := snap
	overflowSubmitted.SubmittedExpenses = []accounting.DashboardExpenseQueueItem{
		{ID: "sub-1", GrossSatang: math.MaxInt64},
		{ID: "sub-2", GrossSatang: 1},
	}
	if _, err := accounting.BuildDashboard(accounting.DashboardFilter{
		PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30", DateBasis: "document_date", TimeZone: "Asia/Bangkok",
	}, overflowSubmitted); !errors.Is(err, accounting.ErrDashboardInvalid) {
		t.Fatalf("submitted queue overflow error = %v, want ErrDashboardInvalid", err)
	}
}
