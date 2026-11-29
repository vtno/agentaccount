package sqlite

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/masterdata"
	"agentaccount/party"
	"agentaccount/purchase"
	"agentaccount/sales"
	"agentaccount/xlsxexport"
)

func exportFilterFixture() accounting.ExportFilter {
	return accounting.ExportFilter{PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30", DateBasis: "document_date", TimeZone: "Asia/Bangkok", DocumentTypes: []string{"expense", "invoice", "credit_note", "debit_note"}, Statuses: []string{"approved", "issued"}, SchemaVersion: "1.0", Granularity: "document_and_lines"}
}

func createExportCategory(t *testing.T, store *Store, id, name, code, mapping string) {
	t.Helper()
	_, err := store.CreateCategory(context.Background(), masterdata.Category{
		ID: id, CompanyID: "company-a", Name: name, Code: code, AccountMapping: mapping, Active: true,
		MappingValidFrom: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Version: 1, CreatedAt: testTime, UpdatedAt: testTime,
	}, masterdata.CreateIdempotency{})
	if err != nil {
		t.Fatal(err)
	}
}

func TestExportReadModelReconciliationFiltersAndPersistedJob(t *testing.T) {
	ctx := context.Background()
	store, salesService, preparer, approver, input := salesLifecycleFixture(t)
	createExportCategory(t, store, "cat-software", "Software", "SOFTWARE", "5000-01")
	createExportCategory(t, store, "cat-office", "Office", "OFFICE", "6000-01")
	expenseRecord := approvedPaymentExpense(t, store, "exp-export", "company-a", "3")
	purchaseOrder := createLinkedPurchase(t, store, preparer, purchase.StatusIssued)
	if _, err := store.db.Exec(`INSERT INTO expense_purchase_links (company_id, expense_id, purchase_order_id, relation_type, created_by, created_at)
		VALUES (?, ?, ?, 'fulfills', ?, ?)`, expenseRecord.CompanyID, expenseRecord.ID, purchaseOrder.ID, approver.UserID, timeString(testTime)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`UPDATE categories SET account_mapping = '9999-99' WHERE company_id = 'company-a' AND id = 'cat-software'`); err != nil {
		t.Fatal(err)
	}

	input.Type = sales.TypeInvoice
	invoice, err := salesService.Create(ctx, preparer, input, "export-invoice-create")
	if err != nil {
		t.Fatal(err)
	}
	invoice, err = salesService.Issue(ctx, preparer, invoice.ID, 1, "", "", "export-invoice-issue")
	if err != nil {
		t.Fatal(err)
	}
	credit, err := salesService.CreateAdjustment(ctx, preparer, salesAdjustmentDraft(t, sales.TypeCreditNote, invoice, 100000), "export-credit-create")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = salesService.Issue(ctx, preparer, credit.ID, 1, "", "", "export-credit-issue"); err != nil {
		t.Fatal(err)
	}

	outgoingService := accounting.NewPayments(store, paymentTestClock{testTime}, &prefixedPurchaseIDs{prefix: "outgoing"})
	outgoingInput := supplierPaymentInput(expenseRecord.ID, 10000, 500)
	if _, err := outgoingService.RecordCash(ctx, approver, outgoingInput, "export-outgoing"); err != nil {
		t.Fatal(err)
	}
	incomingService := accounting.NewIncomingPayments(store, paymentTestClock{testTime}, &prefixedPurchaseIDs{prefix: "incoming"})
	firstIncoming := incomingInput(invoice.ID, 30000, 300)
	if _, err := incomingService.Record(ctx, approver, firstIncoming, "export-incoming-first"); err != nil {
		t.Fatal(err)
	}
	secondInput := incomingInput(invoice.ID, 20000, 600)
	second, err := incomingService.Record(ctx, approver, secondInput, "export-incoming-second")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := incomingService.Reverse(ctx, approver, second.ID, "Duplicate test transfer", "export-incoming-reverse"); err != nil {
		t.Fatal(err)
	}

	filter := exportFilterFixture()
	data, err := store.ReadExport(ctx, "company-a", filter)
	if err != nil {
		t.Fatal(err)
	}
	if err := data.Validate(); err != nil {
		t.Fatalf("reconciliation = %v", err)
	}
	if len(data.Expenses) != 1 || len(data.ExpenseLines) != 2 || len(data.Sales) != 2 || len(data.Payments) != 4 || len(data.Tax) != 4 {
		t.Fatalf("row counts = expenses %d lines %d sales %d payments %d tax %d", len(data.Expenses), len(data.ExpenseLines), len(data.Sales), len(data.Payments), len(data.Tax))
	}
	for _, row := range data.Tax {
		if row.DocumentType != "expense" && (row.TaxInvoiceNumber != "" || row.TaxInvoiceDate != "") {
			t.Fatalf("ordinary sales tax fields = %+v", row)
		}
	}
	if data.Expenses[0].Category != "Split" || data.Expenses[0].InternalNotes != "" || data.Expenses[0].OutstandingSatang != 26600 {
		t.Fatalf("expense row = %+v", data.Expenses[0])
	}
	if data.ExpenseLines[0].AccountMapping != "5000-01" || data.ExpenseLines[0].LinkedPONumber != purchaseOrder.Number {
		t.Fatalf("frozen expense line = %+v", data.ExpenseLines[0])
	}
	var invoiceRow, creditRow *accounting.ExportSale
	for i := range data.Sales {
		switch data.Sales[i].DocumentType {
		case "invoice":
			invoiceRow = &data.Sales[i]
		case "credit_note":
			creditRow = &data.Sales[i]
		}
	}
	if invoiceRow == nil || invoiceRow.ReceivedSatang != 30000 || invoiceRow.OutstandingSatang != 183700 {
		t.Fatalf("invoice balance = %+v", invoiceRow)
	}
	if creditRow == nil || creditRow.GrossSatang != -107000 || creditRow.AdjustmentSign != -1 {
		t.Fatalf("signed credit = %+v", creditRow)
	}
	var reversed *accounting.ExportPayment
	for i := range data.Payments {
		if data.Payments[i].ReversedPaymentID != "" {
			reversed = &data.Payments[i]
		}
	}
	if reversed == nil || reversed.CashSatang != -20000 || reversed.WithholdingSatang != -600 || reversed.ReversedPaymentID != second.ID || reversed.PaymentDate != "2026-11-15" {
		t.Fatalf("reversal = %+v", reversed)
	}
	summary := map[string]accounting.ExportSummary{}
	for _, row := range data.Summary {
		summary[row.Measure] = row
	}
	if summary["Issued sales"].AmountSatang != 107000 || summary["Approved expenses"].AmountSatang != 37100 ||
		summary["Incoming cash"].AmountSatang != 30000 || summary["Outgoing cash"].AmountSatang != 10000 ||
		summary["Net cash movement"].AmountSatang != 20000 || summary["Confirmed withholding"].AmountSatang != 800 ||
		summary["Outstanding receivable"].AmountSatang != 76700 || summary["Outstanding payable"].AmountSatang != 26600 {
		t.Fatalf("summary = %+v", data.Summary)
	}

	withNotes := filter
	withNotes.IncludeInternalNotes, withNotes.ConfirmInternalNotes = true, true
	privateData, err := store.ReadExport(ctx, "company-a", withNotes)
	if err != nil || privateData.Expenses[0].InternalNotes != "Internal only" {
		t.Fatalf("authorized notes = %+v, %v", privateData.Expenses, err)
	}
	invoiceOnly := filter
	invoiceOnly.DocumentTypes = []string{"invoice", "credit_note"}
	invoiceOnly.Statuses = []string{"issued"}
	salesOnly, err := store.ReadExport(ctx, "company-a", invoiceOnly)
	if err != nil || len(salesOnly.Expenses) != 0 || len(salesOnly.Sales) != 2 || len(salesOnly.Payments) != 3 {
		t.Fatalf("document filter = %+v, %v", salesOnly.RowCounts(), err)
	}
	taxBasis := filter
	taxBasis.DateBasis = "tax_date"
	taxBasis.PeriodStart, taxBasis.PeriodEnd = "2026-11-15", "2026-11-15"
	taxData, err := store.ReadExport(ctx, "company-a", taxBasis)
	if err != nil || len(taxData.Sales) != 1 || taxData.Sales[0].DocumentType != "credit_note" || len(taxData.Payments) != 4 {
		t.Fatalf("tax-date filter = sales %+v payments %+v, %v", taxData.Sales, taxData.Payments, err)
	}
	if err := store.CreateCompanyProfile(ctx, companyProfileFixture("company-b")); err != nil {
		t.Fatal(err)
	}
	other, err := store.ReadExport(ctx, "company-b", filter)
	if err != nil || len(other.Expenses) != 0 || len(other.Sales) != 0 || len(other.Payments) != 0 {
		t.Fatalf("company isolation = %+v, %v", other.RowCounts(), err)
	}

	owner := party.Actor{UserID: "owner", CompanyID: "company-a", Role: party.RoleOwner, AgentID: "sqlite-export-test"}
	service := accounting.NewAccountingExports(store, xlsxexport.NewRenderer(), store, paymentTestClock{testTime}, &prefixedPurchaseIDs{prefix: "export-job"})
	job, err := service.Create(ctx, owner, filter, "export-job-key")
	if err != nil || job.Status != accounting.ExportSucceeded {
		t.Fatalf("persisted job = %+v, %v", job, err)
	}
	replayed, err := service.Create(ctx, owner, filter, "export-job-key")
	if err != nil || replayed.ID != job.ID {
		t.Fatalf("persisted replay = %+v, %v", replayed, err)
	}
	_, workbook, err := service.Download(ctx, owner, job.ID)
	if err != nil || !bytes.HasPrefix(workbook, []byte("PK")) {
		t.Fatalf("persisted workbook = %d bytes, %v", len(workbook), err)
	}
	if _, err := store.ExportJob(ctx, "company-b", job.ID); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("cross-company job = %v", err)
	}
	events, err := service.Audit(ctx, owner, job.ID)
	if err != nil || len(events) != 4 || events[3].Action != "export.downloaded" || events[3].AgentID != "sqlite-export-test" {
		t.Fatalf("persisted audit = %+v, %v", events, err)
	}
}

func TestExportSalesTaxUsesLinkedIssuedTaxInvoice(t *testing.T) {
	ctx := context.Background()
	store, service, preparer, approver, input := salesLifecycleFixture(t)
	input.Type = sales.TypeInvoice
	invoice, err := service.Create(ctx, preparer, input, "export-linked-invoice-create")
	if err != nil {
		t.Fatal(err)
	}
	invoice, err = service.Issue(ctx, preparer, invoice.ID, 1, "", "", "export-linked-invoice-issue")
	if err != nil {
		t.Fatal(err)
	}
	payments := accounting.NewIncomingPayments(store, paymentTestClock{testTime}, &paymentTestIDs{})
	payment, err := payments.Record(ctx, approver, incomingInput(invoice.ID, 5000, 0), "export-linked-payment")
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := service.CreateReceipt(ctx, preparer, sales.ReceiptDraft{
		SourceInvoiceID: invoice.ID, AllocationIDs: []string{payment.Allocations[0].ID}, DocumentDate: testTime,
	}, "export-linked-receipt-create")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Issue(ctx, preparer, receipt.ID, 1, "", "", "export-linked-receipt-issue"); err != nil {
		t.Fatal(err)
	}
	taxInvoice, err := service.CreateTaxInvoice(ctx, approver, sales.TaxInvoiceDraft{
		SourceInvoiceID: invoice.ID, DocumentDate: testTime, TaxDate: testTime.AddDate(0, 0, -1),
	}, "export-linked-tax-create")
	if err != nil {
		t.Fatal(err)
	}
	owner := party.Actor{UserID: "owner", CompanyID: approver.CompanyID, Role: party.RoleOwner}
	taxInvoice, err = service.Issue(ctx, owner, taxInvoice.ID, 1, "", "", "export-linked-tax-issue")
	if err != nil {
		t.Fatal(err)
	}
	debit, err := service.CreateAdjustment(ctx, preparer, salesAdjustmentDraft(t, sales.TypeDebitNote, taxInvoice, 50000), "export-linked-debit-create")
	if err != nil {
		t.Fatal(err)
	}
	debit, err = service.Issue(ctx, preparer, debit.ID, 1, "", "", "export-linked-debit-issue")
	if err != nil {
		t.Fatal(err)
	}
	data, err := store.ReadExport(ctx, invoice.CompanyID, exportFilterFixture())
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Sales) != 2 || len(data.Tax) != 2 {
		t.Fatalf("linked export rows = sales %+v tax %+v", data.Sales, data.Tax)
	}
	for _, id := range []string{invoice.ID, debit.ID} {
		var rows []accounting.ExportTax
		for _, row := range data.Tax {
			if row.DocumentID == id {
				rows = append(rows, row)
			}
		}
		if len(rows) != 1 || rows[0].TaxInvoiceNumber != taxInvoice.Number || rows[0].TaxInvoiceDate != "2026-11-14" {
			t.Fatalf("tax source for %s = %+v, want %s at 2026-11-14", id, rows, taxInvoice.Number)
		}
		if rows[0].TaxInvoiceNumber == debit.Number {
			t.Fatalf("adjustment used its own tax invoice number: %+v", rows[0])
		}
	}
}

func TestExportTaxRowsAreGloballyOrderedByDocumentDate(t *testing.T) {
	ctx := context.Background()
	store, service, preparer, _, input := salesLifecycleFixture(t)
	before := approvedPaymentExpense(t, store, "exp-export-before", "company-a", "0")
	after := approvedPaymentExpense(t, store, "exp-export-after", "company-a", "0")
	for id, date := range map[string]string{before.ID: "2026-11-10", after.ID: "2026-11-20"} {
		if _, err := store.db.Exec(`UPDATE expenses SET document_date = ? WHERE company_id = 'company-a' AND id = ?`, date, id); err != nil {
			t.Fatal(err)
		}
	}
	input.Type = sales.TypeInvoice
	input.DocumentDate = time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)
	invoice, err := service.Create(ctx, preparer, input, "export-order-invoice-create")
	if err != nil {
		t.Fatal(err)
	}
	invoice, err = service.Issue(ctx, preparer, invoice.ID, 1, "", "", "export-order-invoice-issue")
	if err != nil {
		t.Fatal(err)
	}
	data, err := store.ReadExport(ctx, invoice.CompanyID, exportFilterFixture())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, row := range data.Tax {
		got = append(got, fmt.Sprintf("%s/%d", row.DocumentID, row.ComponentNumber))
	}
	want := []string{before.ID + "/1", before.ID + "/2", invoice.ID + "/1", after.ID + "/1", after.ID + "/2"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("global tax order = %v, want %v", got, want)
	}
}

type exportRendererFunc func(context.Context, accounting.ExportData) ([]byte, error)

func (f exportRendererFunc) Render(ctx context.Context, data accounting.ExportData) ([]byte, error) {
	return f(ctx, data)
}

func TestExportCancellationIsTerminallyPersisted(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	store, _, _, _, _ := salesLifecycleFixture(t)
	renderer := exportRendererFunc(func(ctx context.Context, _ accounting.ExportData) ([]byte, error) {
		cancel()
		return nil, ctx.Err()
	})
	owner := party.Actor{UserID: "owner", CompanyID: "company-a", Role: party.RoleOwner}
	service := accounting.NewAccountingExports(store, renderer, store, paymentTestClock{testTime}, &prefixedPurchaseIDs{prefix: "cancelled-export"})
	filter := exportFilterFixture()
	job, err := service.Create(ctx, owner, filter, "cancelled-export-key")
	if !errors.Is(err, context.Canceled) || job.Status != accounting.ExportFailed {
		t.Fatalf("cancelled export = %+v, %v", job, err)
	}
	stored, err := store.ExportJob(context.Background(), owner.CompanyID, job.ID)
	if err != nil || stored.Status != accounting.ExportFailed || stored.ContentURL != "" {
		t.Fatalf("stored cancellation = %+v, %v", stored, err)
	}
	if _, _, err := service.Download(context.Background(), owner, job.ID); !errors.Is(err, accounting.ErrExportNotReady) {
		t.Fatalf("cancelled workbook download = %v", err)
	}
	replayed, err := service.Create(context.Background(), owner, filter, "cancelled-export-key")
	if err != nil || replayed.Status != accounting.ExportFailed {
		t.Fatalf("cancelled replay = %+v, %v", replayed, err)
	}
	events, err := store.ExportAuditEvents(context.Background(), owner.CompanyID, job.ID)
	if err != nil || len(events) != 3 || events[2].Action != "export.failed" {
		t.Fatalf("cancellation audit = %+v, %v", events, err)
	}
}

func readExportPaymentsAtLimit(t *testing.T, store *Store, filter accounting.ExportFilter, rowLimit int) []accounting.ExportPayment {
	t.Helper()
	tx, err := store.db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	payments, err := readExportPayments(context.Background(), tx, "company-a", filter, rowLimit)
	if err != nil {
		t.Fatal(err)
	}
	return payments
}

func TestExportPaymentLimitIsAppliedAfterEligibilityAndPeriodFilters(t *testing.T) {
	t.Run("ordinary allocations", func(t *testing.T) {
		store := openTestStore(t)
		excluded := approvedPaymentExpense(t, store, "a-excluded", "company-a", "0")
		eligible := approvedPaymentExpense(t, store, "z-eligible", "company-a", "0")
		service := newPaymentService(store)
		for index, expenseID := range []string{excluded.ID, excluded.ID, eligible.ID} {
			recordCash(t, service, supplierPaymentInput(expenseID, 100, 0), fmt.Sprintf("bounded-export-payment-%d", index))
		}
		if _, err := store.db.Exec(`UPDATE expenses SET status = 'draft' WHERE company_id = 'company-a' AND id = ?`, excluded.ID); err != nil {
			t.Fatal(err)
		}
		payments := readExportPaymentsAtLimit(t, store, exportFilterFixture(), 1)
		if len(payments) != 1 || payments[0].DocumentID != eligible.ID {
			t.Fatalf("bounded eligible payments = %+v", payments)
		}
	})

	t.Run("reversal period", func(t *testing.T) {
		store := openTestStore(t)
		expenseRecord := approvedPaymentExpense(t, store, "exp-reversal-bound", "company-a", "0")
		service := newPaymentService(store)
		var reversalIDs []string
		for index := 0; index < 3; index++ {
			recorded := recordCash(t, service, supplierPaymentInput(expenseRecord.ID, 100, 0), fmt.Sprintf("bounded-export-original-%d", index))
			reversed, err := service.Reverse(context.Background(), testApprover, recorded.ID, "Bounded export fixture", fmt.Sprintf("bounded-export-reversal-%d", index))
			if err != nil {
				t.Fatal(err)
			}
			reversalIDs = append(reversalIDs, reversed.Reversal.ID)
		}
		if _, err := store.db.Exec(`UPDATE payments SET payment_date = '2026-10-01' WHERE company_id = 'company-a'`); err != nil {
			t.Fatal(err)
		}
		for index, reversedAt := range []string{"2026-10-01T00:00:00Z", "2026-10-02T00:00:00Z", "2026-11-14T17:30:00Z"} {
			if _, err := store.db.Exec(`UPDATE payment_reversals SET reversed_at = ? WHERE id = ?`, reversedAt, reversalIDs[index]); err != nil {
				t.Fatal(err)
			}
		}
		filter := exportFilterFixture()
		filter.PeriodStart, filter.PeriodEnd = "2026-11-15", "2026-11-15"
		payments := readExportPaymentsAtLimit(t, store, filter, 1)
		if len(payments) != 1 || payments[0].PaymentID != reversalIDs[2] || payments[0].PaymentDate != "2026-11-15" {
			t.Fatalf("bounded in-period reversals = %+v", payments)
		}
	})
}
