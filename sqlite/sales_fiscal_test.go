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
	if err != nil || receipt.Number != "RC-202611-0001" || receipt.TotalSnapshot != invoice.TotalSnapshot {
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
	if err != nil || voided.Status != sales.StatusVoid || !reflect.DeepEqual(voided.PaymentSnapshots, receipt.PaymentSnapshots) || voided.SourceInvoiceID != invoice.ID {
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
