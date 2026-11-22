package sqlite

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"agentaccount/accounting"
	"agentaccount/masterdata"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/payment"
	"agentaccount/sales"
)

func issuedInvoiceForPayment(t *testing.T, store *Store, companyID, id string, gross, withholding int64) {
	t.Helper()
	_, err := store.db.Exec(`INSERT INTO sales_documents (id, company_id, type, version, status, rounding_policy,
		subtotal_satang, discount_satang, taxable_base_satang, vat_satang, gross_satang, withholding_satang, net_satang,
		created_by, created_at, updated_at, issued_at) VALUES (?, ?, 'invoice', 2, ?, 'thb_half_up_v1', ?, 0, ?, 0, ?, ?, ?, 'preparer', ?, ?, ?)`,
		id, companyID, sales.StatusIssued, gross, gross, gross, withholding, gross-withholding, timeString(testTime), timeString(testTime), timeString(testTime))
	if err != nil {
		t.Fatal(err)
	}
}

func incomingInput(invoiceID string, cash, withholding int64) accounting.RecordIncomingPaymentInput {
	return accounting.RecordIncomingPaymentInput{
		PaymentDate: testTime, Method: "bank_transfer", Reference: "INCOMING-" + invoiceID, Cash: money.THB(cash),
		Allocations: []accounting.IncomingPaymentAllocationInput{{
			InvoiceID: invoiceID, Cash: money.THB(cash), ConfirmedWithholding: money.THB(withholding), WithholdingReference: "WHT-001",
		}},
	}
}

func TestIncomingPaymentPreviewPersistenceReplayAndReversal(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	issuedInvoiceForPayment(t, store, "company-a", "invoice-incoming", 10001, 301)
	account, err := masterdata.NewPaymentAccount("account-a", testPreparer, masterdata.PaymentAccount{DisplayName: "Operating", MethodType: masterdata.PaymentMethodBank}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreatePaymentAccount(ctx, account, masterdata.CreateIdempotency{}); err != nil {
		t.Fatal(err)
	}
	service := accounting.NewIncomingPayments(store, paymentTestClock{testTime}, &paymentTestIDs{})

	balance, err := service.InvoiceBalance(ctx, testApprover, "invoice-incoming")
	if err != nil || balance.Status != payment.SettlementUnpaid || balance.OutstandingCash != money.THB(9700) {
		t.Fatalf("initial balance = %+v, %v", balance, err)
	}
	preview, err := service.PreviewAllocation(ctx, testApprover, accounting.IncomingPaymentAllocationInput{InvoiceID: "invoice-incoming", Cash: money.THB(5000)})
	if err != nil || preview.Status != payment.SettlementPartiallyPaid || preview.OutstandingCash != money.THB(4700) || preview.OutstandingWithholding != money.THB(301) {
		t.Fatalf("preview = %+v, %v", preview, err)
	}
	firstInput := incomingInput("invoice-incoming", 5000, 0)
	firstInput.PaymentAccountID = account.ID
	first, err := service.Record(ctx, testApprover, firstInput, "incoming-first")
	if err != nil {
		t.Fatal(err)
	}
	if first.Direction != payment.DirectionIncoming || first.PaymentAccountID != account.ID || first.Reference != "INCOMING-invoice-incoming" {
		t.Fatalf("incoming payment = %+v", first)
	}
	replay, err := service.Record(ctx, testApprover, firstInput, "incoming-first")
	if err != nil || replay.ID != first.ID || replay.Allocations[0].ID != first.Allocations[0].ID {
		t.Fatalf("incoming replay = %+v, %v", replay, err)
	}
	second, err := service.Record(ctx, testApprover, incomingInput("invoice-incoming", 4700, 301), "incoming-second")
	if err != nil {
		t.Fatal(err)
	}
	balance, err = service.InvoiceBalance(ctx, testApprover, "invoice-incoming")
	if err != nil || balance.Status != payment.SettlementSettled || balance.Cash != money.THB(9700) || balance.ConfirmedWithholding != money.THB(301) {
		t.Fatalf("settled balance = %+v, %v", balance, err)
	}
	var lifecycle string
	if err := store.db.QueryRow(`SELECT status FROM sales_documents WHERE company_id = 'company-a' AND id = 'invoice-incoming'`).Scan(&lifecycle); err != nil || lifecycle != string(sales.StatusIssued) {
		t.Fatalf("payment changed invoice lifecycle = %s, %v", lifecycle, err)
	}

	reversed, err := service.Reverse(ctx, testApprover, second.ID, "Duplicate customer transfer", "incoming-reverse")
	if err != nil || reversed.Reversal == nil || reversed.Reversal.Allocations[0].Cash != money.THB(-4700) || reversed.Allocations[0].Cash != money.THB(4700) {
		t.Fatalf("incoming reversal = %+v, %v", reversed, err)
	}
	balance, err = service.InvoiceBalance(ctx, testApprover, "invoice-incoming")
	if err != nil || balance.Status != payment.SettlementPartiallyPaid || balance.Cash != money.THB(5000) || balance.OutstandingCash != money.THB(4700) {
		t.Fatalf("balance after reversal = %+v, %v", balance, err)
	}
	history, err := service.History(ctx, testApprover, "invoice-incoming")
	if err != nil || len(history) != 2 || history[1].Reversal == nil {
		t.Fatalf("incoming history = %+v, %v", history, err)
	}
	events, err := store.PaymentAuditEvents(ctx, "company-a", second.ID)
	if err != nil || len(events) != 2 || events[0].Action != "payment.record_incoming" || events[1].After.Reversal == nil {
		t.Fatalf("incoming audit = %+v, %v", events, err)
	}
}

func TestIncomingPaymentRejectsInvalidReferencesAndOverpaymentAtomically(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	issuedInvoiceForPayment(t, store, "company-a", "invoice-valid", 10000, 0)
	issuedInvoiceForPayment(t, store, "company-b", "invoice-other", 10000, 0)
	otherAccount, err := masterdata.NewPaymentAccount("account-other", party.Actor{UserID: "other", CompanyID: "company-b", Role: party.RoleOwner}, masterdata.PaymentAccount{DisplayName: "Other", MethodType: masterdata.PaymentMethodBank}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreatePaymentAccount(ctx, otherAccount, masterdata.CreateIdempotency{}); err != nil {
		t.Fatal(err)
	}
	service := accounting.NewIncomingPayments(store, paymentTestClock{testTime}, &paymentTestIDs{})
	overpayment := incomingInput("invoice-valid", 10001, 0)
	crossCompanyInvoice := incomingInput("invoice-other", 100, 0)
	crossCompanyAccount := incomingInput("invoice-valid", 100, 0)
	crossCompanyAccount.PaymentAccountID = otherAccount.ID
	for name, input := range map[string]accounting.RecordIncomingPaymentInput{"overpayment": overpayment, "invoice": crossCompanyInvoice, "account": crossCompanyAccount} {
		if _, err := service.Record(ctx, testApprover, input, "invalid-"+name); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
	var payments, allocations, audits int
	if err := store.db.QueryRow(`SELECT (SELECT COUNT(*) FROM payments), (SELECT COUNT(*) FROM payment_allocations),
		(SELECT COUNT(*) FROM audit_events WHERE aggregate_type = 'payment')`).Scan(&payments, &allocations, &audits); err != nil || payments != 0 || allocations != 0 || audits != 0 {
		t.Fatalf("invalid payments left effects: %d/%d/%d, %v", payments, allocations, audits, err)
	}
	if _, err := service.Record(ctx, testPreparer, incomingInput("invoice-valid", 100, 0), "unauthorized"); !errors.Is(err, accounting.ErrPaymentPermission) {
		t.Fatalf("unauthorized payment = %v", err)
	}
}

func TestConcurrentIncomingPaymentsCannotOverAllocate(t *testing.T) {
	store := openTestStore(t)
	issuedInvoiceForPayment(t, store, "company-a", "invoice-concurrent", 10000, 0)
	service := accounting.NewIncomingPayments(store, paymentTestClock{testTime}, &paymentTestIDs{})
	start := make(chan struct{})
	errs := make(chan error, 2)
	var wait sync.WaitGroup
	for i := range 2 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			input := incomingInput("invoice-concurrent", 6000, 0)
			input.Reference = fmt.Sprintf("incoming-%d", i)
			_, err := service.Record(context.Background(), testApprover, input, fmt.Sprintf("incoming-key-%d", i))
			errs <- err
		}()
	}
	close(start)
	wait.Wait()
	close(errs)
	var successes int
	for err := range errs {
		if err == nil {
			successes++
		} else if !errors.Is(err, accounting.ErrConflict) && !errors.Is(err, payment.ErrInvalid) {
			t.Fatalf("concurrent incoming payment = %v", err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful payments = %d, want 1", successes)
	}
	balance, err := service.InvoiceBalance(context.Background(), testApprover, "invoice-concurrent")
	if err != nil || balance.Cash != money.THB(6000) || balance.OutstandingCash != money.THB(4000) {
		t.Fatalf("concurrent balance = %+v, %v", balance, err)
	}
}

func TestConcurrentIdenticalIncomingPaymentReplaysOriginal(t *testing.T) {
	store := openTestStore(t)
	issuedInvoiceForPayment(t, store, "company-a", "invoice-concurrent-replay", 10000, 0)
	service := accounting.NewIncomingPayments(store, paymentTestClock{testTime}, &paymentTestIDs{})
	input := incomingInput("invoice-concurrent-replay", 4000, 0)
	const attempts = 6
	start := make(chan struct{})
	results := make(chan payment.Payment, attempts)
	errs := make(chan error, attempts)
	var wait sync.WaitGroup
	for range attempts {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			record, err := service.Record(context.Background(), testApprover, input, "incoming-concurrent-replay")
			results <- record
			errs <- err
		}()
	}
	close(start)
	wait.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent identical replay = %v", err)
		}
	}
	var originalID, originalAllocationID string
	for record := range results {
		if originalID == "" {
			originalID, originalAllocationID = record.ID, record.Allocations[0].ID
		}
		if record.ID != originalID || record.Allocations[0].ID != originalAllocationID {
			t.Fatalf("concurrent replay returned a different payment: %+v", record)
		}
	}
	var paymentCount, allocationCount int
	if err := store.db.QueryRow(`SELECT (SELECT COUNT(*) FROM payments), (SELECT COUNT(*) FROM payment_allocations)`).Scan(&paymentCount, &allocationCount); err != nil || paymentCount != 1 || allocationCount != 1 {
		t.Fatalf("concurrent replay counts = %d/%d, %v", paymentCount, allocationCount, err)
	}
	conflicting := input
	conflicting.Reference = "different-reference"
	if _, err := service.Record(context.Background(), testApprover, conflicting, "incoming-concurrent-replay"); !errors.Is(err, accounting.ErrIdempotencyConflict) {
		t.Fatalf("different payload conflict = %v", err)
	}
}

func TestVoidedInvoiceRetainsSettlementHistoryButRejectsNewAllocation(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	issuedInvoiceForPayment(t, store, "company-a", "invoice-void-history", 10000, 0)
	service := accounting.NewIncomingPayments(store, paymentTestClock{testTime}, &paymentTestIDs{})
	recorded, err := service.Record(ctx, testApprover, incomingInput("invoice-void-history", 4000, 0), "void-history-payment")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`UPDATE sales_documents SET status = 'void', version = 3 WHERE company_id = 'company-a' AND id = 'invoice-void-history'`); err != nil {
		t.Fatal(err)
	}
	balance, err := service.InvoiceBalance(ctx, testApprover, "invoice-void-history")
	if err != nil || balance.Status != payment.SettlementPartiallyPaid || balance.Cash != money.THB(4000) || balance.OutstandingCash != money.THB(6000) {
		t.Fatalf("void invoice balance = %+v, %v", balance, err)
	}
	preview, err := service.PreviewAllocation(ctx, testApprover, accounting.IncomingPaymentAllocationInput{InvoiceID: "invoice-void-history"})
	if err != nil || preview != balance {
		t.Fatalf("void invoice preview = %+v, %v", preview, err)
	}
	if _, err := service.Record(ctx, testApprover, incomingInput("invoice-void-history", 1000, 0), "void-new-allocation"); !errors.Is(err, payment.ErrInvalid) {
		t.Fatalf("new allocation to void invoice = %v", err)
	}
	reversed, err := service.Reverse(ctx, testApprover, recorded.ID, "Void payment history correction", "void-history-reverse")
	if err != nil || reversed.Reversal == nil {
		t.Fatalf("void invoice reversal = %+v, %v", reversed, err)
	}
	balance, err = service.InvoiceBalance(ctx, testApprover, "invoice-void-history")
	if err != nil || balance.Status != payment.SettlementUnpaid || balance.Cash != 0 {
		t.Fatalf("void invoice balance after reversal = %+v, %v", balance, err)
	}
}
