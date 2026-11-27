package sqlite

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"agentaccount/accounting"
	"agentaccount/party"
	"agentaccount/sales"
)

func TestSalesFiscalDocumentsPersistSnapshotsNumberingReplayAndVoid(t *testing.T) {
	ctx := context.Background()
	store, service, preparer, approver, input := salesLifecycleFixture(t)
	input.Type = sales.TypeInvoice
	invoice, err := service.Create(ctx, preparer, input, "fiscal-invoice-create")
	if err != nil {
		t.Fatal(err)
	}
	invoice, err = service.Issue(ctx, preparer, invoice.ID, 1, "", "", "fiscal-invoice-issue")
	if err != nil {
		t.Fatal(err)
	}
	payments := accounting.NewIncomingPayments(store, paymentTestClock{testTime}, &paymentTestIDs{})
	payment, err := payments.Record(ctx, approver, incomingInput(invoice.ID, 5000, 0), "fiscal-payment")
	if err != nil {
		t.Fatal(err)
	}
	allocationID := payment.Allocations[0].ID
	receiptInput := sales.ReceiptDraft{SourceInvoiceID: invoice.ID, AllocationIDs: []string{allocationID}, DocumentDate: testTime, Reference: "receipt-ref", Remarks: "Payment received"}
	receipt, err := service.CreateReceipt(ctx, preparer, receiptInput, "fiscal-receipt-create")
	if err != nil {
		t.Fatal(err)
	}
	if receipt.SourceInvoiceID != invoice.ID || receipt.SourceInvoiceNumber != invoice.Number || len(receipt.PaymentSnapshots) != 1 || receipt.ReceivedCash() != payment.Cash {
		t.Fatalf("receipt draft = %+v", receipt)
	}
	replayed, err := service.CreateReceipt(ctx, preparer, receiptInput, "fiscal-receipt-create")
	if err != nil || !reflect.DeepEqual(replayed, receipt) {
		t.Fatalf("receipt create replay = %+v, %v", replayed, err)
	}
	receipt, err = service.Issue(ctx, preparer, receipt.ID, 1, "", "", "fiscal-receipt-issue")
	if err != nil || receipt.Number != "RC-202611-0001" || receipt.TotalSnapshot != invoice.TotalSnapshot ||
		receipt.ReceiptBalance == nil || *receipt.ReceiptBalance != (sales.ReceiptBalanceSnapshot{OutstandingCash: 203000, OutstandingWithholding: 6000}) {
		t.Fatalf("issued receipt = %+v, %v", receipt, err)
	}
	loaded, err := service.Get(ctx, preparer, receipt.ID)
	if err != nil || !reflect.DeepEqual(loaded, receipt) {
		t.Fatalf("receipt round trip = %+v, %v", loaded, err)
	}
	relations, err := service.Relations(ctx, preparer, receipt.ID)
	if err != nil || len(relations) != 1 || relations[0].RelationType != sales.RelationReferences || relations[0].TargetDocumentID != invoice.ID {
		t.Fatalf("receipt relations = %+v, %v", relations, err)
	}
	taxInput := sales.TaxInvoiceDraft{SourceInvoiceID: invoice.ID, DocumentDate: testTime, TaxDate: testTime.AddDate(0, 0, -1), Reference: "tax-ref"}
	if _, err := service.CreateTaxInvoice(ctx, preparer, taxInput, "fiscal-tax-denied"); !errors.Is(err, sales.ErrPermission) {
		t.Fatalf("preparer tax invoice = %v", err)
	}
	taxInvoice, err := service.CreateTaxInvoice(ctx, approver, taxInput, "fiscal-tax-create")
	if err != nil || taxInvoice.TaxTimingApprovedBy != approver.UserID || dateString(taxInvoice.TaxDate) != dateString(taxInput.TaxDate) {
		t.Fatalf("tax invoice draft = %+v, %v", taxInvoice, err)
	}
	taxInvoice, err = service.Issue(ctx, party.Actor{UserID: "owner", CompanyID: approver.CompanyID, Role: party.RoleOwner}, taxInvoice.ID, 1, "", "", "fiscal-tax-issue")
	if err != nil || taxInvoice.Number != "TIV-202611-0001" {
		t.Fatalf("issued tax invoice = %+v, %v", taxInvoice, err)
	}
	voided, err := service.Void(ctx, approver, receipt.ID, 2, "Incorrect receipt", "fiscal-receipt-void")
	if err != nil || voided.Status != sales.StatusVoid || !reflect.DeepEqual(voided.PaymentSnapshots, receipt.PaymentSnapshots) || !reflect.DeepEqual(voided.ReceiptBalance, receipt.ReceiptBalance) || voided.SourceInvoiceID != invoice.ID {
		t.Fatalf("void receipt = %+v, %v", voided, err)
	}
	history, err := payments.History(ctx, approver, invoice.ID)
	if err != nil || len(history) != 1 || history[0].ID != payment.ID || history[0].Reversal != nil {
		t.Fatalf("void changed payment history = %+v, %v", history, err)
	}
	events, err := service.Audit(ctx, approver, receipt.ID)
	if err != nil || len(events) != 3 {
		t.Fatalf("receipt audit = %+v, %v", events, err)
	}
	actions := map[string]accounting.AuditEvent{}
	for _, event := range events {
		actions[event.Action] = event
	}
	if actions["sales.create_receipt"].After.SourceInvoiceID != invoice.ID || len(actions["sales.create_receipt"].After.PaymentSnapshots) != 1 || actions["sales.void"].After.Status != "void" {
		t.Fatalf("receipt audit material = %+v", events)
	}
	commercial, err := service.List(ctx, preparer, accounting.SalesFilter{})
	if err != nil || commercial.Total != 1 || commercial.Totals != invoice.TotalSnapshot {
		t.Fatalf("unfiltered commercial totals = %+v, %v", commercial, err)
	}
	receiptType := sales.TypeReceipt
	receipts, err := service.List(ctx, preparer, accounting.SalesFilter{Type: &receiptType})
	if err != nil || receipts.Total != 1 || receipts.Totals != receipt.TotalSnapshot {
		t.Fatalf("filtered receipt totals = %+v, %v", receipts, err)
	}
}

func TestReceiptRejectsForeignInventedAndReversedAllocationsAtomically(t *testing.T) {
	ctx := context.Background()
	store, service, preparer, approver, input := salesLifecycleFixture(t)
	input.Type = sales.TypeInvoice
	invoice, err := service.Create(ctx, preparer, input, "fiscal-invalid-invoice-create")
	if err != nil {
		t.Fatal(err)
	}
	invoice, err = service.Issue(ctx, preparer, invoice.ID, 1, "", "", "fiscal-invalid-invoice-issue")
	if err != nil {
		t.Fatal(err)
	}
	payments := accounting.NewIncomingPayments(store, paymentTestClock{testTime}, &paymentTestIDs{})
	payment, err := payments.Record(ctx, approver, incomingInput(invoice.ID, 1000, 0), "fiscal-invalid-payment")
	if err != nil {
		t.Fatal(err)
	}
	allocationID := payment.Allocations[0].ID
	for name, ids := range map[string][]string{"invented": {"invented"}, "duplicate": {allocationID, allocationID}, "empty": {}} {
		if _, err := service.CreateReceipt(ctx, preparer, sales.ReceiptDraft{SourceInvoiceID: invoice.ID, AllocationIDs: ids, DocumentDate: testTime}, "fiscal-invalid-"+name); !errors.Is(err, sales.ErrInvalid) {
			t.Fatalf("%s allocation = %v", name, err)
		}
	}
	if _, err := payments.Reverse(ctx, approver, payment.ID, "Returned", "fiscal-invalid-reverse"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateReceipt(ctx, preparer, sales.ReceiptDraft{SourceInvoiceID: invoice.ID, AllocationIDs: []string{allocationID}, DocumentDate: testTime}, "fiscal-reversed-receipt"); !errors.Is(err, sales.ErrInvalid) {
		t.Fatalf("reversed allocation = %v", err)
	}
	var receipts, relations, audits int
	if err := store.db.QueryRow(`SELECT (SELECT COUNT(*) FROM sales_documents WHERE type = 'receipt'),
		(SELECT COUNT(*) FROM sales_document_relations WHERE relation_type = 'references'),
		(SELECT COUNT(*) FROM audit_events WHERE action = 'sales.create_receipt')`).Scan(&receipts, &relations, &audits); err != nil || receipts != 0 || relations != 0 || audits != 0 {
		t.Fatalf("invalid receipts left effects = %d/%d/%d, %v", receipts, relations, audits, err)
	}
}

func TestFiscalIssueRevalidatesSourceAndPaymentHistory(t *testing.T) {
	ctx := context.Background()
	store, service, preparer, approver, input := salesLifecycleFixture(t)
	input.Type = sales.TypeInvoice
	invoice, err := service.Create(ctx, preparer, input, "issue-revalidation-invoice-create")
	if err != nil {
		t.Fatal(err)
	}
	invoice, err = service.Issue(ctx, preparer, invoice.ID, 1, "", "", "issue-revalidation-invoice-issue")
	if err != nil {
		t.Fatal(err)
	}
	payments := accounting.NewIncomingPayments(store, paymentTestClock{testTime}, &paymentTestIDs{})
	payment, err := payments.Record(ctx, approver, incomingInput(invoice.ID, 1000, 0), "issue-revalidation-payment")
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := service.CreateReceipt(ctx, preparer, sales.ReceiptDraft{
		SourceInvoiceID: invoice.ID, AllocationIDs: []string{payment.Allocations[0].ID}, DocumentDate: testTime,
	}, "issue-revalidation-receipt-create")
	if err != nil {
		t.Fatal(err)
	}
	taxInvoice, err := service.CreateTaxInvoice(ctx, approver, sales.TaxInvoiceDraft{
		SourceInvoiceID: invoice.ID, DocumentDate: testTime, TaxDate: testTime,
	}, "issue-revalidation-tax-create")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := payments.Reverse(ctx, approver, payment.ID, "Returned before receipt issue", "issue-revalidation-reverse"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Void(ctx, approver, invoice.ID, 2, "Void before fiscal issue", "issue-revalidation-source-void"); err != nil {
		t.Fatal(err)
	}
	owner := party.Actor{UserID: "owner", CompanyID: approver.CompanyID, Role: party.RoleOwner}
	for name, id := range map[string]string{"receipt": receipt.ID, "tax_invoice": taxInvoice.ID} {
		if _, err := service.Issue(ctx, owner, id, 1, "", "", "issue-revalidation-"+name); !errors.Is(err, sales.ErrInvalid) {
			t.Fatalf("%s issue after history change = %v", name, err)
		}
		record, err := service.Get(ctx, preparer, id)
		if err != nil || record.Status != sales.StatusDraft || record.Number != "" || record.Version != 1 {
			t.Fatalf("failed %s issue changed draft = %+v, %v", name, record, err)
		}
	}
}

func TestReceiptUsesRemainingAllocationAmountsAfterPartialReversal(t *testing.T) {
	ctx := context.Background()
	store, service, preparer, approver, input := salesLifecycleFixture(t)
	input.Type = sales.TypeInvoice
	invoice, err := service.Create(ctx, preparer, input, "partial-receipt-invoice-create")
	if err != nil {
		t.Fatal(err)
	}
	invoice, err = service.Issue(ctx, preparer, invoice.ID, 1, "", "", "partial-receipt-invoice-issue")
	if err != nil {
		t.Fatal(err)
	}
	otherInvoice, err := service.Create(ctx, preparer, input, "partial-receipt-other-invoice-create")
	if err != nil {
		t.Fatal(err)
	}
	otherInvoice, err = service.Issue(ctx, preparer, otherInvoice.ID, 1, "", "", "partial-receipt-other-invoice-issue")
	if err != nil {
		t.Fatal(err)
	}
	payments := accounting.NewIncomingPayments(store, paymentTestClock{testTime}, &paymentTestIDs{})
	paymentInput := incomingInput(invoice.ID, 1600, 0)
	paymentInput.Allocations = []accounting.IncomingPaymentAllocationInput{
		{InvoiceID: invoice.ID, Cash: 1000, ConfirmedWithholding: 3000, WithholdingReference: "WHT-1"},
		{InvoiceID: invoice.ID, Cash: 500, ConfirmedWithholding: 3000, WithholdingReference: "WHT-2"},
		{InvoiceID: otherInvoice.ID, Cash: 100},
	}
	payment, err := payments.Record(ctx, approver, paymentInput, "partial-receipt-payment")
	if err != nil {
		t.Fatal(err)
	}
	partial := payment.Allocations[0]
	if _, err := store.db.Exec(`INSERT INTO payment_reversals (id, company_id, payment_id, actor_id, reversed_at, reason)
		VALUES ('partial-reversal', ?, ?, ?, ?, 'Partial return')`, invoice.CompanyID, payment.ID, approver.UserID, timeString(testTime)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`INSERT INTO payment_reversal_allocations (
		company_id, payment_id, reversal_id, allocation_id, document_id, allocation_index, allocated_at,
		cash_satang, confirmed_withholding_satang, withholding_reference
	) VALUES (?, ?, 'partial-reversal', ?, ?, 0, ?, -400, -1000, ?)`,
		invoice.CompanyID, payment.ID, partial.ID, invoice.ID, timeString(partial.AllocatedAt), partial.WithholdingReference); err != nil {
		t.Fatal(err)
	}
	other := payment.Allocations[2]
	if _, err := store.db.Exec(`INSERT INTO payment_reversal_allocations (
		company_id, payment_id, reversal_id, allocation_id, document_id, allocation_index, allocated_at,
		cash_satang, confirmed_withholding_satang, withholding_reference
	) VALUES (?, ?, 'partial-reversal', ?, ?, 1, ?, -100, 0, '')`,
		invoice.CompanyID, payment.ID, other.ID, otherInvoice.ID, timeString(other.AllocatedAt)); err != nil {
		t.Fatal(err)
	}
	receipt, err := service.CreateReceipt(ctx, preparer, sales.ReceiptDraft{
		SourceInvoiceID: invoice.ID, AllocationIDs: []string{partial.ID, payment.Allocations[1].ID}, DocumentDate: testTime,
	}, "partial-receipt-create")
	if err != nil {
		t.Fatal(err)
	}
	if receipt.PaymentSnapshots[0].Cash != 600 || receipt.PaymentSnapshots[0].ConfirmedWithholding != 2000 ||
		receipt.PaymentSnapshots[1].Cash != 500 || receipt.ReceivedCash() != 1100 || receipt.ReceivedWithholding() != 5000 {
		t.Fatalf("partially reversed receipt snapshots = %+v", receipt.PaymentSnapshots)
	}
	issued, err := service.Issue(ctx, preparer, receipt.ID, 1, "", "", "partial-receipt-issue")
	if err != nil || issued.ReceiptBalance == nil || *issued.ReceiptBalance != (sales.ReceiptBalanceSnapshot{OutstandingCash: 206900, OutstandingWithholding: 1000}) {
		t.Fatalf("partially reversed issued balance = %+v, %v", issued.ReceiptBalance, err)
	}
	loaded, err := service.Get(ctx, preparer, receipt.ID)
	if err != nil || !reflect.DeepEqual(loaded.ReceiptBalance, issued.ReceiptBalance) {
		t.Fatalf("partially reversed balance round trip = %+v, %v", loaded.ReceiptBalance, err)
	}
	if _, err := service.CreateReceipt(ctx, preparer, sales.ReceiptDraft{
		SourceInvoiceID: otherInvoice.ID, AllocationIDs: []string{other.ID}, DocumentDate: testTime,
	}, "fully-reversed-other-allocation"); !errors.Is(err, sales.ErrInvalid) {
		t.Fatalf("fully reversed allocation = %v", err)
	}
}
