package demoseed_test

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/demoseed"
	"agentaccount/document"
	"agentaccount/party"
	"agentaccount/pdf"
	"agentaccount/sqlite"
	"agentaccount/storage"
	"agentaccount/xlsxexport"

	"github.com/xuri/excelize/v2"
)

type fixedSeedClock struct{ now time.Time }

func (c fixedSeedClock) Now() time.Time { return c.now }

type testIDs struct{ n int }

func (g *testIDs) NewID() (string, error) {
	g.n++
	return "non_demo_id_" + string(rune('a'+g.n)), nil
}

func openSeedEnv(t *testing.T) (*sqlite.Store, *storage.Local) {
	t.Helper()
	store, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	files, err := storage.OpenLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = files.Close() })
	return store, files
}

func TestSeedDeterministicAndIdempotent(t *testing.T) {
	ctx := context.Background()
	store1, files1 := openSeedEnv(t)
	deps1 := demoseed.Dependencies{Store: store1, Files: files1, ExportRenderer: xlsxexport.NewRenderer()}

	first, err := demoseed.Seed(ctx, deps1)
	if err != nil {
		t.Fatalf("first seed failed: %v", err)
	}
	if first.AlreadySeeded {
		t.Fatalf("expected AlreadySeeded=false on fresh DB")
	}
	wantCounts := demoseed.Counts{
		Contacts:        6,
		Items:           6,
		Projects:        4,
		Categories:      6,
		PaymentAccounts: 3,
		PurchaseOrders:  4,
		GoodsReceipts:   3,
		Expenses:        8,
		SalesDocuments:  18,
		Payments:        10,
		Attachments:     7,
		ExportJobs:      1,
	}
	if first.Counts != wantCounts {
		t.Fatalf("counts = %+v, want %+v", first.Counts, wantCounts)
	}
	if first.SourceRevision == "" {
		t.Fatal("expected non-empty SourceRevision")
	}

	// Re-run on same DB must be completely idempotent.
	second, err := demoseed.Seed(ctx, deps1)
	if err != nil {
		t.Fatalf("second seed failed: %v", err)
	}
	if !second.AlreadySeeded {
		t.Fatalf("expected AlreadySeeded=true on rerun")
	}
	if second.Counts != first.Counts || second.SourceRevision != first.SourceRevision || second.Samples != first.Samples {
		t.Fatalf("idempotent rerun mismatch:\nfirst:  %+v\nsecond: %+v", first, second)
	}

	// Fresh second DB must yield byte-equivalent counts, samples, and SourceRevision.
	store2, files2 := openSeedEnv(t)
	deps2 := demoseed.Dependencies{Store: store2, Files: files2, ExportRenderer: xlsxexport.NewRenderer()}
	other, err := demoseed.Seed(ctx, deps2)
	if err != nil {
		t.Fatalf("fresh DB seed failed: %v", err)
	}
	if other.AlreadySeeded {
		t.Fatalf("expected AlreadySeeded=false on second fresh DB")
	}
	if other.Counts != first.Counts || other.SourceRevision != first.SourceRevision || other.Samples != first.Samples {
		t.Fatalf("cross-DB determinism mismatch:\nfirst: %+v\nother: %+v", first, other)
	}

	// Dashboard measures & queues for default Nov 2026 period.
	owner := party.Actor{UserID: "user-owner", CompanyID: demoseed.CompanyID, Role: party.RoleOwner}
	dashSvc := accounting.NewDashboard(store1, fixedSeedClock{now: time.Date(2026, 11, 28, 16, 0, 0, 0, time.UTC)})
	dash, err := dashSvc.Get(ctx, owner, accounting.DashboardFilter{
		PeriodStart: "2026-11-01",
		PeriodEnd:   "2026-11-28",
		DateBasis:   "document_date",
		TimeZone:    party.CompanyTimeZoneBangkok,
	})
	if err != nil {
		t.Fatalf("dashboard get failed: %v", err)
	}
	if dash.Measures.IssuedSales.InvoiceCount != 3 || dash.Measures.IssuedSales.CreditNoteCount != 1 || dash.Measures.IssuedSales.DebitNoteCount != 1 {
		t.Fatalf("unexpected Nov sales measure: %+v", dash.Measures.IssuedSales)
	}
	if dash.Measures.ApprovedExpenses.Count != 3 {
		t.Fatalf("unexpected Nov approved expense count: %+v", dash.Measures.ApprovedExpenses)
	}
	if !dash.Measures.OpenPurchaseCommitments.ExcludedFromExpenses || dash.Measures.OpenPurchaseCommitments.Count != 1 || dash.Measures.OpenPurchaseCommitments.LinkedBillCount != 1 {
		t.Fatalf("unexpected open purchase commitments: %+v", dash.Measures.OpenPurchaseCommitments)
	}
	if dash.Queues.Drafts.TotalCount != 3 || dash.Queues.ExpensesAwaitingReview.TotalCount != 1 ||
		dash.Queues.OverdueInvoices.TotalCount != 2 || dash.Queues.RecentExports == nil || dash.Queues.RecentExports.TotalCount != 1 {
		t.Fatalf("unexpected dashboard queues: %+v", dash.Queues)
	}
}

func TestSeedRefusesNonDemoData(t *testing.T) {
	ctx := context.Background()
	store, files := openSeedEnv(t)
	owner := party.Actor{UserID: "user-owner", CompanyID: demoseed.CompanyID, Role: party.RoleOwner}
	contacts := party.NewContacts(store, fixedSeedClock{now: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)}, &testIDs{})
	if _, err := contacts.Create(ctx, owner, party.Contact{
		Role:      party.ContactRoleCustomer,
		LegalName: "Real Customer Co., Ltd.",
		TaxID:     "0105559876543",
		Branch:    "00000",
	}, "real-contact-1"); err != nil {
		t.Fatal(err)
	}

	_, err := demoseed.Seed(ctx, demoseed.Dependencies{Store: store, Files: files, ExportRenderer: xlsxexport.NewRenderer()})
	if !errors.Is(err, demoseed.ErrNonDemoData) {
		t.Fatalf("expected ErrNonDemoData, got %v", err)
	}
	list, err := contacts.List(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("expected no demo contacts added after refusal, got %d", len(list))
	}
}

func TestSeededPDFAndXLSXOutputsValid(t *testing.T) {
	ctx := context.Background()
	store, files := openSeedEnv(t)
	report, err := demoseed.Seed(ctx, demoseed.Dependencies{Store: store, Files: files, ExportRenderer: xlsxexport.NewRenderer()})
	if err != nil {
		t.Fatal(err)
	}

	owner := party.Actor{UserID: "user-owner", CompanyID: demoseed.CompanyID, Role: party.RoleOwner}
	accountant := party.Actor{UserID: "user-accountant", CompanyID: demoseed.CompanyID, Role: party.RoleAccountant}
	clock := fixedSeedClock{now: time.Date(2026, 11, 28, 16, 0, 0, 0, time.UTC)}
	attachments := accounting.NewAttachments(store, files, clock, &testIDs{})
	renderer := pdf.NewRenderer()

	purchasePDF, err := accounting.NewPurchasePDFsWithAssets(store, renderer, attachments).Render(ctx, owner, report.Samples.OpenPurchaseOrderID)
	if err != nil || !bytes.HasPrefix(purchasePDF.Data, []byte("%PDF-")) {
		t.Fatalf("open PO PDF failed: err=%v len=%d", err, len(purchasePDF.Data))
	}

	salesPDFs := accounting.NewSalesPDFsWithAssets(store, renderer, attachments)
	for _, docID := range []string{
		report.Samples.AcceptedQuotationID,
		report.Samples.SettledInvoiceID,
		report.Samples.ReceiptID,
		report.Samples.TaxInvoiceID,
		report.Samples.CreditNoteID,
		report.Samples.DebitNoteID,
	} {
		out, err := salesPDFs.Render(ctx, owner, docID, false)
		if err != nil || !bytes.HasPrefix(out.Data, []byte("%PDF-")) || !bytes.Contains(out.Data, []byte("%%EOF")) {
			t.Fatalf("sales PDF %s failed: err=%v len=%d", docID, err, len(out.Data))
		}
	}
	if err := document.ValidateContent("application/pdf", bytes.NewReader(demoseed.SyntheticSupplierBillPDF("Test Bill", "Synthetic"))); err != nil {
		t.Fatalf("synthetic bill PDF failed ValidateContent: %v", err)
	}

	// Verify XLSX download and reconcile Summary rows against DashboardService.
	exports := accounting.NewAccountingExports(store, xlsxexport.NewRenderer(), store, clock, &testIDs{})
	job, workbookBytes, err := exports.Download(ctx, accountant, report.Samples.ExportJobID)
	if err != nil {
		t.Fatalf("download seeded export failed: %v", err)
	}
	book, err := excelize.OpenReader(bytes.NewReader(workbookBytes))
	if err != nil {
		t.Fatalf("open seeded XLSX failed: %v", err)
	}
	defer book.Close()
	if !reflect.DeepEqual(book.GetSheetList(), accounting.ExportSheets) {
		t.Fatalf("sheets = %v, want %v", book.GetSheetList(), accounting.ExportSheets)
	}

	dash, err := accounting.NewDashboard(store, clock).Get(ctx, owner, accounting.DashboardFilter{
		PeriodStart: job.Filter.PeriodStart,
		PeriodEnd:   job.Filter.PeriodEnd,
		DateBasis:   job.Filter.DateBasis,
		TimeZone:    job.Filter.TimeZone,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(job.Summary, dash.ExportSummary) {
		t.Fatalf("export summary != dashboard summary:\nexport: %+v\ndash:   %+v", job.Summary, dash.ExportSummary)
	}
}
