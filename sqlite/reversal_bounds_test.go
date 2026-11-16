package sqlite

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"agentaccount/accounting"
	"agentaccount/money"
	"agentaccount/payment"
)

func TestReversalEffectsCannotExceedOriginalAllocations(t *testing.T) {
	store := openTestStore(t)
	expenseRecord := approvedPaymentExpense(t, store, "exp-reversal-bounds", "company-a", "0")
	service := newPaymentService(store)
	first := recordCash(t, service, supplierPaymentInput(expenseRecord.ID, 10000, 0), "bounds-first")
	second := recordCash(t, service, supplierPaymentInput(expenseRecord.ID, 10000, 0), "bounds-second")

	if err := reverseWithEffect(store, first, "bounds-partial-reversal", "bounds-partial-key", -4000, 0); err != nil {
		t.Fatalf("valid partial reversal: %v", err)
	}
	page, err := service.Payables(context.Background(), testApprover, accounting.PayableFilter{})
	if err != nil || page.Payables[0].CashPaid != money.THB(16000) {
		t.Fatalf("balance after partial reversal = %+v, %v", page, err)
	}
	err = reverseWithEffect(store, second, "bounds-excessive-reversal", "bounds-excessive-key", -20001, 0)
	if !errors.Is(err, payment.ErrInvalid) {
		t.Fatalf("excessive reversal error = %v", err)
	}
	var validation *payment.ValidationError
	if !errors.As(err, &validation) || validation.Field != "cash" {
		t.Fatalf("excessive reversal validation = %T %+v", err, err)
	}
	page, err = service.Payables(context.Background(), testApprover, accounting.PayableFilter{})
	if err != nil || page.Payables[0].CashPaid != money.THB(16000) || page.Payables[0].OutstandingCash != money.THB(21100) {
		t.Fatalf("excessive reversal changed balance = %+v, %v", page, err)
	}
	assertReversalFailureAtomicity(t, store, second.ID, "bounds-excessive-key", 1)
}

func TestWithholdingReversalCannotDriveBalanceNegative(t *testing.T) {
	store := openTestStore(t)
	expenseRecord := approvedPaymentExpense(t, store, "exp-withholding-reversal-bounds", "company-a", "100")
	service := newPaymentService(store)
	input := supplierPaymentInput(expenseRecord.ID, 0, 35000)
	input.Method = ""
	recorded, err := service.RecordWithholding(context.Background(), testApprover, input, "withholding-bounds-original")
	if err != nil {
		t.Fatal(err)
	}
	err = reverseWithEffect(store, recorded, "withholding-excessive-reversal", "withholding-excessive-key", 0, -35001)
	if !errors.Is(err, payment.ErrInvalid) {
		t.Fatalf("excessive withholding reversal error = %v", err)
	}
	var validation *payment.ValidationError
	if !errors.As(err, &validation) || validation.Field != "confirmed_withholding" {
		t.Fatalf("withholding reversal validation = %T %+v", err, err)
	}
	page, queryErr := service.Payables(context.Background(), testApprover, accounting.PayableFilter{})
	if queryErr != nil || page.Payables[0].ConfirmedWithholding != money.THB(35000) || page.Payables[0].OutstandingWithholding != 0 {
		t.Fatalf("excessive withholding reversal changed balance = %+v, %v", page, queryErr)
	}
	assertReversalFailureAtomicity(t, store, recorded.ID, "withholding-excessive-key", 0)
}

func TestConcurrentReversalsCommitOnce(t *testing.T) {
	store := openTestStore(t)
	expenseRecord := approvedPaymentExpense(t, store, "exp-concurrent-reversal", "company-a", "0")
	service := newPaymentService(store)
	recorded := recordCash(t, service, supplierPaymentInput(expenseRecord.ID, 37100, 0), "concurrent-reversal-original")
	start := make(chan struct{})
	errs := make(chan error, 2)
	var wait sync.WaitGroup
	for i := range 2 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			_, err := service.Reverse(context.Background(), testApprover, recorded.ID, "Concurrent reversal", fmt.Sprintf("concurrent-reversal-key-%d", i))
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
		} else if !errors.Is(err, payment.ErrAlreadyReversed) {
			t.Fatalf("concurrent reversal error = %v", err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful reversals = %d, want 1", successes)
	}
	var reversals, reverseKeys int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM payment_reversals`).Scan(&reversals); err != nil || reversals != 1 {
		t.Fatalf("reversal count = %d, %v", reversals, err)
	}
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM idempotency_keys WHERE key LIKE 'concurrent-reversal-key-%'`).Scan(&reverseKeys); err != nil || reverseKeys != 1 {
		t.Fatalf("reversal idempotency outcomes = %d, %v", reverseKeys, err)
	}
	events, err := store.PaymentAuditEvents(context.Background(), "company-a", recorded.ID)
	if err != nil || len(events) != 2 {
		t.Fatalf("concurrent reversal audit events = %+v, %v", events, err)
	}
	page, err := service.Payables(context.Background(), testApprover, accounting.PayableFilter{})
	if err != nil || page.Payables[0].CashPaid != 0 || page.Payables[0].OutstandingCash != money.THB(37100) {
		t.Fatalf("balance after concurrent reversals = %+v, %v", page, err)
	}
}

func reverseWithEffect(store *Store, original payment.Payment, reversalID, key string, cash, withholding int64) error {
	ctx := context.Background()
	target, err := store.PaymentTarget(ctx, original.CompanyID, original.Allocations[0].Document.ID)
	if err != nil {
		return err
	}
	before := cloneStoredPayment(original)
	changed := cloneStoredPayment(original)
	reversal, err := changed.Reverse(reversalID, testApprover.UserID, "Reversal bounds test", testTime)
	if err != nil {
		return err
	}
	changed.Reversal.Allocations[0].Cash = money.THB(cash)
	changed.Reversal.Allocations[0].ConfirmedWithholding = money.THB(withholding)
	event := accounting.PaymentAuditEvent{
		ID: "audit-" + reversalID, CompanyID: original.CompanyID, AggregateID: original.ID, Action: "payment.reverse",
		ActorUserID: testApprover.UserID, RequestID: key, Reason: reversal.Reason,
		Before: accounting.PaymentMaterialFor(before), After: accounting.PaymentMaterialFor(changed), OccurredAt: testTime,
	}
	_, err = store.ReversePayment(ctx, changed, []payment.Target{target}, accounting.RegistryForPayment(changed), event, accounting.Idempotency{Key: key, Fingerprint: "fingerprint-" + key})
	return err
}

func assertReversalFailureAtomicity(t *testing.T, store *Store, _, key string, wantReversals int) {
	t.Helper()
	var reversals, outcomes, events int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM payment_reversals`).Scan(&reversals); err != nil || reversals != wantReversals {
		t.Fatalf("reversal count = %d, want %d (err=%v)", reversals, wantReversals, err)
	}
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM idempotency_keys WHERE key = ?`, key).Scan(&outcomes); err != nil || outcomes != 0 {
		t.Fatalf("failed reversal idempotency outcomes = %d, %v", outcomes, err)
	}
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM audit_events WHERE aggregate_type = 'payment' AND action = 'payment.reverse'`).Scan(&events); err != nil || events != wantReversals {
		t.Fatalf("reversal audit events = %d, want %d (err=%v)", events, wantReversals, err)
	}
}
