package sqlite

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/purchase"
	"agentaccount/sales"
	"agentaccount/xlsxexport"

	"github.com/xuri/excelize/v2"
)

func TestDashboardReadModelReconciliationQueuesAndIsolation(t *testing.T) {
	ctx := context.Background()
	store, salesService, preparer, approver, input := salesLifecycleFixture(t)
	owner := party.Actor{UserID: "owner-a", CompanyID: "company-a", Role: party.RoleOwner}
	otherCompany := "company-b"
	if err := store.CreateCompanyProfile(ctx, party.CompanyProfile{
		CompanyID: otherCompany, LegalName: "Other Company B", Address: "99 Other Road", TaxID: "0105559999999",
		Branch: "00000", OutputLanguage: "en", TimeZone: "Asia/Bangkok",
	}); err != nil {
		t.Fatal(err)
	}

	// Open PO with a linked approved supplier bill (must not double-count PO in expenses).
	po := createLinkedPurchase(t, store, preparer, purchase.StatusIssued)
	approvedBill := approvedPaymentExpense(t, store, "exp-dash-approved", "company-a", "3")
	if _, err := store.db.Exec(`INSERT INTO expense_purchase_links (company_id, expense_id, purchase_order_id, relation_type, created_by, created_at)
		VALUES (?, ?, ?, 'fulfills', ?, ?)`, approvedBill.CompanyID, approvedBill.ID, po.ID, approver.UserID, timeString(testTime)); err != nil {
		t.Fatal(err)
	}

	// Draft and submitted expenses belong in queues, NOT in ApprovedExpenses or OutstandingPayables.
	expensesService := accounting.NewExpensesWithPurchase(store, store, paymentTestClock{testTime}, &prefixedPurchaseIDs{prefix: "exp-q"})
	draftExp, err := expensesService.Create(ctx, preparer, sqliteDraft(), "dash-draft-exp")
	if err != nil {
		t.Fatal(err)
	}
	submittedExp, err := expensesService.Create(ctx, preparer, sqliteDraft(), "dash-sub-exp")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := expensesService.Submit(ctx, preparer, submittedExp.ID, 1, "dash-sub-exp-submit"); err != nil {
		t.Fatal(err)
	}
	_ = draftExp

	// Other company approved expense (must stay completely isolated).
	_ = approvedPaymentExpense(t, store, "exp-other-company", otherCompany, "3")

	// Draft PO belongs in Drafts queue, NOT OpenPurchaseCommitments.
	purchaseService := accounting.NewPurchases(store, purchaseClock{now: testTime}, &prefixedPurchaseIDs{prefix: "dash-draft-po"})
	if _, err := purchaseService.Create(ctx, preparer, purchaseDraftFixture(), "dash-draft-po-create"); err != nil {
		t.Fatal(err)
	}

	// Issued invoice + credit note + quotation + draft invoice + older overdue invoice.
	input.Type = sales.TypeInvoice
	inv1, err := salesService.Create(ctx, preparer, input, "dash-inv-1")
	if err != nil {
		t.Fatal(err)
	}
	inv1, err = salesService.Issue(ctx, preparer, inv1.ID, 1, "", "", "dash-inv-1-issue")
	if err != nil {
		t.Fatal(err)
	}
	credit, err := salesService.CreateAdjustment(ctx, preparer, salesAdjustmentDraft(t, sales.TypeCreditNote, inv1, 100000), "dash-cn-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := salesService.Issue(ctx, preparer, credit.ID, 1, "", "", "dash-cn-1-issue"); err != nil {
		t.Fatal(err)
	}

	quoteInput := input
	quoteInput.Type = sales.TypeQuotation
	quote, err := salesService.Create(ctx, preparer, quoteInput, "dash-quote-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := salesService.Issue(ctx, preparer, quote.ID, 1, "", "", "dash-quote-1-issue"); err != nil {
		t.Fatal(err)
	}
	draftSaleInput := input
	draftSaleInput.Type = sales.TypeInvoice
	if _, err := salesService.Create(ctx, preparer, draftSaleInput, "dash-draft-inv"); err != nil {
		t.Fatal(err)
	}

	// Out-of-period older overdue invoice (should show up in company-wide OverdueInvoices queue!).
	overdueInput := input
	overdueInput.DocumentDate = time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	overdueInput.DueDate = time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC)
	overdueInv, err := salesService.Create(ctx, preparer, overdueInput, "dash-overdue-inv")
	if err != nil {
		t.Fatal(err)
	}
	if overdueInv, err = salesService.Issue(ctx, preparer, overdueInv.ID, 1, "", "", "dash-overdue-issue"); err != nil {
		t.Fatal(err)
	}

	// Payments + partial reversal.
	outgoingService := accounting.NewPayments(store, paymentTestClock{testTime}, &prefixedPurchaseIDs{prefix: "out-pay"})
	if _, err := outgoingService.RecordCash(ctx, approver, supplierPaymentInput(approvedBill.ID, 10000, 500), "dash-out-1"); err != nil {
		t.Fatal(err)
	}
	incomingService := accounting.NewIncomingPayments(store, paymentTestClock{testTime}, &prefixedPurchaseIDs{prefix: "in-pay"})
	if _, err := incomingService.Record(ctx, approver, incomingInput(inv1.ID, 30000, 300), "dash-in-1"); err != nil {
		t.Fatal(err)
	}
	revCandidate, err := incomingService.Record(ctx, approver, incomingInput(inv1.ID, 20000, 600), "dash-in-2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := incomingService.Reverse(ctx, approver, revCandidate.ID, "Bank error", "dash-in-2-rev"); err != nil {
		t.Fatal(err)
	}

	// Create one accountant export job for company-a so RecentExports can be checked.
	now := testTime
	exportsService := accounting.NewAccountingExports(store, xlsxexport.NewRenderer(), store, paymentTestClock{now}, &prefixedPurchaseIDs{prefix: "exp-job"})
	job, err := exportsService.Create(ctx, owner, accounting.ExportFilter{PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30"}, "dash-export-job")
	if err != nil {
		t.Fatal(err)
	}

	dashService := accounting.NewDashboard(store, paymentTestClock{now})
	report, err := dashService.Get(ctx, owner, accounting.DashboardFilter{PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30"})
	if err != nil {
		t.Fatalf("dashboard get: %v", err)
	}

	// Verify open PO commitment separated cleanly from expenses.
	poTotals, _ := po.Totals()
	if !report.Measures.OpenPurchaseCommitments.ExcludedFromExpenses ||
		report.Measures.OpenPurchaseCommitments.Count != 1 ||
		report.Measures.OpenPurchaseCommitments.LinkedBillCount != 1 ||
		report.Measures.OpenPurchaseCommitments.GrossSatang != poTotals.Gross.Satang() {
		t.Fatalf("open PO commitments = %+v, want gross %d", report.Measures.OpenPurchaseCommitments, poTotals.Gross.Satang())
	}
	if report.Measures.ApprovedExpenses.Count != 1 || report.Measures.ApprovedExpenses.GrossSatang != 37100 {
		t.Fatalf("approved expenses = %+v", report.Measures.ApprovedExpenses)
	}
	if report.Measures.IssuedSales.Count != 2 || report.Measures.IssuedSales.InvoiceCount != 1 || report.Measures.IssuedSales.CreditNoteCount != 1 || report.Measures.IssuedSales.GrossSatang != 107000 {
		t.Fatalf("issued sales = %+v", report.Measures.IssuedSales)
	}
	if report.Measures.CashMovement.IncomingCashSatang != 30000 ||
		report.Measures.CashMovement.OutgoingCashSatang != 10000 ||
		report.Measures.CashMovement.NetCashMovementSatang != 20000 ||
		report.Measures.CashMovement.ConfirmedWithholdingSatang != 800 ||
		report.Measures.CashMovement.IncomingConfirmedWithholdingSatang != 300 ||
		report.Measures.CashMovement.OutgoingConfirmedWithholdingSatang != 500 {
		t.Fatalf("cash movement = %+v", report.Measures.CashMovement)
	}
	if report.Measures.OutstandingReceivables.OutstandingTotalSatang != 183700 ||
		report.Measures.OutstandingReceivables.SignedAdjustmentsSatang != -107000 ||
		report.Measures.OutstandingReceivables.NetAfterAdjustmentsSatang != 76700 ||
		report.Measures.OutstandingReceivables.OpenDocumentCount != 1 ||
		report.Measures.OutstandingReceivables.DocumentCount != 1 ||
		report.Measures.OutstandingPayables.OutstandingTotalSatang != 26600 ||
		report.Measures.OutstandingPayables.OpenDocumentCount != 1 {
		t.Fatalf("balances = receivables %+v, payables %+v", report.Measures.OutstandingReceivables, report.Measures.OutstandingPayables)
	}

	// Reconcile identically against ReadExport AND rendered XLSX Summary sheet.
	exportData, err := store.ReadExport(ctx, "company-a", report.Filter.ExportFilter())
	if err != nil {
		t.Fatal(err)
	}
	if len(report.ExportSummary) != len(exportData.Summary) {
		t.Fatalf("summary length %d != %d", len(report.ExportSummary), len(exportData.Summary))
	}
	for i := range exportData.Summary {
		if report.ExportSummary[i] != exportData.Summary[i] {
			t.Fatalf("dashboard vs export mismatch at %d: %+v != %+v", i, report.ExportSummary[i], exportData.Summary[i])
		}
	}
	workbookBytes, err := xlsxexport.NewRenderer().Render(ctx, exportData)
	if err != nil {
		t.Fatal(err)
	}
	workbook, err := excelize.OpenReader(bytes.NewReader(workbookBytes))
	if err != nil {
		t.Fatal(err)
	}
	defer workbook.Close()
	for i, s := range report.ExportSummary {
		row := i + 2
		measure, _ := workbook.GetCellValue("Summary", cellCoord("A", row))
		basis, _ := workbook.GetCellValue("Summary", cellCoord("B", row))
		amount, _ := workbook.GetCellValue("Summary", cellCoord("D", row), excelize.Options{RawCellValue: true})
		if measure != s.Measure || basis != s.DateBasis || amount != money.THB(s.AmountSatang).String() {
			t.Fatalf("XLSX Summary row %d = (%q, %q, %q), want (%q, %q, %q)", row, measure, basis, amount, s.Measure, s.DateBasis, money.THB(s.AmountSatang).String())
		}
	}

	// Verify queues (Drafts across 3 aggregates, submitted expenses, overdue invoice out-of-period, recent export).
	if report.Queues.Drafts.TotalCount != 3 || report.Queues.Drafts.ExpenseCount != 1 || report.Queues.Drafts.PurchaseOrderCount != 1 || report.Queues.Drafts.SalesCount != 1 {
		t.Fatalf("draft queue = %+v", report.Queues.Drafts)
	}
	if report.Queues.ExpensesAwaitingReview.TotalCount != 1 || report.Queues.ExpensesAwaitingReview.Items[0].ID != submittedExp.ID {
		t.Fatalf("submitted queue = %+v", report.Queues.ExpensesAwaitingReview)
	}
	if report.Queues.OverdueInvoices.TotalCount != 1 || report.Queues.OverdueInvoices.Items[0].ID != overdueInv.ID || report.Queues.OverdueInvoices.Items[0].DaysOverdue != 36 {
		t.Fatalf("overdue queue = %+v", report.Queues.OverdueInvoices)
	}
	if report.Queues.RecentExports == nil || report.Queues.RecentExports.TotalCount != 1 || report.Queues.RecentExports.Items[0].ID != job.ID || !report.Queues.RecentExports.Items[0].CanDownload {
		t.Fatalf("recent exports = %+v", report.Queues.RecentExports)
	}

	// Preparer role must NOT receive RecentExports.
	prepReport, err := dashService.Get(ctx, preparer, accounting.DashboardFilter{PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30"})
	if err != nil {
		t.Fatal(err)
	}
	if prepReport.Queues.RecentExports != nil {
		t.Fatalf("preparer should not receive RecentExports: %+v", prepReport.Queues.RecentExports)
	}

	// Closing the PO removes it from OpenPurchaseCommitments without altering ApprovedExpenses.
	if _, err := store.db.Exec(`UPDATE purchase_orders SET status = 'closed' WHERE company_id = 'company-a' AND id = ?`, po.ID); err != nil {
		t.Fatal(err)
	}
	afterClose, err := dashService.Get(ctx, owner, accounting.DashboardFilter{PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30"})
	if err != nil {
		t.Fatal(err)
	}
	if afterClose.Measures.OpenPurchaseCommitments.Count != 0 || afterClose.Measures.ApprovedExpenses.GrossSatang != 37100 {
		t.Fatalf("after close PO = %+v, expenses = %+v", afterClose.Measures.OpenPurchaseCommitments, afterClose.Measures.ApprovedExpenses)
	}

	// Tax-date basis shifts only sales onto tax_date while keeping expenses on document_date.
	// Note that only the credit note is in 2026-11-15..2026-11-15 when filtered on tax_date; verify OutstandingReceivables stays 0 (never negative!) and DateBasis labels are honest.
	taxBasis, err := dashService.Get(ctx, owner, accounting.DashboardFilter{PeriodStart: "2026-11-15", PeriodEnd: "2026-11-15", DateBasis: "tax_date"})
	if err != nil {
		t.Fatal(err)
	}
	if taxBasis.Measures.IssuedSales.Count != 1 || taxBasis.Measures.IssuedSales.CreditNoteCount != 1 || taxBasis.Measures.ApprovedExpenses.Count != 0 ||
		taxBasis.Measures.ApprovedExpenses.DateBasis != "document_date" ||
		taxBasis.ExportSummary[1].DateBasis != "document_date" ||
		taxBasis.Measures.OutstandingReceivables.OutstandingTotalSatang != 0 ||
		taxBasis.Measures.OutstandingReceivables.SignedAdjustmentsSatang != -107000 ||
		taxBasis.Measures.OutstandingReceivables.NetAfterAdjustmentsSatang != -107000 {
		t.Fatalf("tax-date basis = sales %+v expenses %+v rec %+v", taxBasis.Measures.IssuedSales, taxBasis.Measures.ApprovedExpenses, taxBasis.Measures.OutstandingReceivables)
	}

	// Verify ListSales Scope ("recognized", "all") + DateBasis ("tax_date") and ReadPaymentActivity direction filter.
	fromNov, _ := time.Parse("2006-01-02", "2026-11-15")
	issuedStatus := sales.StatusIssued
	recognizedPage, err := store.ListSales(ctx, "company-a", accounting.SalesFilter{
		Scope: "recognized", Status: &issuedStatus, DateBasis: "tax_date", From: &fromNov, To: &fromNov, Sort: "document_date_desc", Page: 1, PageSize: 20,
	})
	if err != nil || recognizedPage.Total != 1 || recognizedPage.Totals.Gross.Satang() != -107000 {
		t.Fatalf("recognized tax_date ListSales = %+v, %v", recognizedPage, err)
	}
	draftStatus := sales.StatusDraft
	allDrafts, err := store.ListSales(ctx, "company-a", accounting.SalesFilter{
		Scope: "all", Status: &draftStatus, Sort: "document_date_desc", Page: 1, PageSize: 20,
	})
	if err != nil || allDrafts.Total != 1 {
		t.Fatalf("all draft ListSales = %+v, %v", allDrafts, err)
	}
	inAct, err := dashService.ListPaymentActivity(ctx, owner, accounting.PaymentActivityFilter{
		PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30", Direction: "incoming",
	})
	if err != nil || len(inAct.Items) != 3 || inAct.Summary.IncomingCashSatang != 30000 || inAct.Summary.OutgoingCashSatang != 0 {
		t.Fatalf("incoming PaymentActivity = %+v, %v", inAct, err)
	}

	// Settling then reversing the overdue invoice removes then restores it from OverdueInvoices.
	overdueTarget, err := store.IncomingPaymentTarget(ctx, "company-a", overdueInv.ID)
	if err != nil {
		t.Fatal(err)
	}
	fullPay, err := incomingService.Record(ctx, approver, incomingInput(overdueInv.ID, overdueTarget.Gross.Satang()-overdueTarget.ExpectedWithholding.Satang(), overdueTarget.ExpectedWithholding.Satang()), "dash-overdue-settle")
	if err != nil {
		t.Fatal(err)
	}
	cleared, err := dashService.Get(ctx, owner, accounting.DashboardFilter{PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30"})
	if err != nil {
		t.Fatal(err)
	}
	if cleared.Queues.OverdueInvoices.TotalCount != 0 {
		t.Fatalf("expected overdue cleared after full settlement, got %+v", cleared.Queues.OverdueInvoices)
	}
	if _, err := incomingService.Reverse(ctx, approver, fullPay.ID, "Bounced cheque", "dash-overdue-rev"); err != nil {
		t.Fatal(err)
	}
	restored, err := dashService.Get(ctx, owner, accounting.DashboardFilter{PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30"})
	if err != nil {
		t.Fatal(err)
	}
	if restored.Queues.OverdueInvoices.TotalCount != 1 || restored.Queues.OverdueInvoices.Items[0].ID != overdueInv.ID {
		t.Fatalf("expected overdue restored after reversal, got %+v", restored.Queues.OverdueInvoices)
	}

	// Other company sees zero records from company-a in measures or queues.
	otherOwner := party.Actor{UserID: "owner-b", CompanyID: otherCompany, Role: party.RoleOwner}
	otherReport, err := dashService.Get(ctx, otherOwner, accounting.DashboardFilter{PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30"})
	if err != nil {
		t.Fatal(err)
	}
	if otherReport.Measures.ApprovedExpenses.Count != 1 || otherReport.Measures.IssuedSales.Count != 0 ||
		otherReport.Queues.Drafts.TotalCount != 0 || otherReport.Queues.OverdueInvoices.TotalCount != 0 ||
		otherReport.Queues.RecentExports.TotalCount != 0 {
		t.Fatalf("company-b leaked data: %+v", otherReport)
	}
}

func cellCoord(col string, row int) string {
	return fmt.Sprintf("%s%d", col, row)
}
