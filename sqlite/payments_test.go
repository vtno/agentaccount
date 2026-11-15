package sqlite

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/expense"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/payment"
	"agentaccount/tax"
)

type paymentTestClock struct{ now time.Time }

func (c paymentTestClock) Now() time.Time { return c.now }

type paymentTestIDs struct{ next atomic.Int64 }

func (g *paymentTestIDs) NewID() (string, error) {
	return fmt.Sprintf("test-id-%04d", g.next.Add(1)), nil
}

func newPaymentService(store *Store) *accounting.Payments {
	return accounting.NewPayments(store, paymentTestClock{testTime}, &paymentTestIDs{})
}

func approvedPaymentExpense(t *testing.T, store *Store, id, companyID, withholdingRate string) expense.Expense {
	t.Helper()
	preparer := party.Actor{UserID: "prep-" + companyID, CompanyID: companyID, Role: party.RolePreparer}
	approver := party.Actor{UserID: "appr-" + companyID, CompanyID: companyID, Role: party.RoleApprover}
	record := makeExpense(t, id, preparer)
	if withholdingRate == "100" {
		record.Lines[0].VATTreatment = tax.VATNone
		record.Lines[0].VATRate = 0
		record.Lines[0].VATRateSet = true
	}
	record.WithholdingRate = tax.MustRate(withholdingRate)
	createRecord(t, store, record, accounting.Idempotency{})
	if err := record.Submit(preparer, 1, testTime); err != nil {
		t.Fatal(err)
	}
	updateWithEvent(t, store, record)
	if err := record.Approve(approver, 2, testTime); err != nil {
		t.Fatal(err)
	}
	updateWithEvent(t, store, record)
	return record
}

func supplierPaymentInput(expenseID string, cash, withholding int64) accounting.RecordPaymentInput {
	return accounting.RecordPaymentInput{
		PaymentDate: testTime, Method: "bank_transfer", Reference: "PAY-" + expenseID, Cash: money.THB(cash),
		Allocations: []accounting.PaymentAllocationInput{{
			ExpenseID: expenseID, Cash: money.THB(cash), ConfirmedWithholding: money.THB(withholding), WithholdingReference: "WHT-CERT-001",
		}},
	}
}

func recordCash(t *testing.T, service *accounting.Payments, input accounting.RecordPaymentInput, key string) payment.Payment {
	t.Helper()
	record, err := service.RecordCash(context.Background(), testApprover, input, key)
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func TestPaymentPersistencePartialMultipleReplayAndFullSettlement(t *testing.T) {
	store := openTestStore(t)
	expenseRecord := approvedPaymentExpense(t, store, "exp-pay-full", "company-a", "3")
	service := newPaymentService(store)
	beforeExpenses, err := store.ApprovedTotal(context.Background(), "company-a", accounting.ExpenseFilter{})
	if err != nil {
		t.Fatal(err)
	}

	firstInput := supplierPaymentInput(expenseRecord.ID, 10000, 0)
	first := recordCash(t, service, firstInput, "payment-first")
	if first.ID != "test-id-0001" || first.Allocations[0].ID != "test-id-0002" || first.IdempotencyKey != "payment-first" ||
		!first.CreatedAt.Equal(testTime) || !first.Allocations[0].AllocatedAt.Equal(testTime) {
		t.Fatalf("domain identities were not preserved: %+v", first)
	}
	page, err := service.Payables(context.Background(), testApprover, accounting.PayableFilter{})
	if err != nil {
		t.Fatal(err)
	}
	assertPayable(t, page.Payables[0], 37100, 1050, 10000, 0, 26050, 1050, 27100, payment.SettlementPartiallyPaid)

	secondInput := supplierPaymentInput(expenseRecord.ID, 26050, 1050)
	second := recordCash(t, service, secondInput, "payment-second")
	replay, err := service.RecordCash(context.Background(), testApprover, secondInput, "payment-second")
	if err != nil || replay.ID != second.ID || replay.Allocations[0].ID != second.Allocations[0].ID {
		t.Fatalf("idempotent replay = %+v, %v", replay, err)
	}
	conflicting := secondInput
	conflicting.Reference = "different-request"
	if _, err := service.RecordCash(context.Background(), testApprover, conflicting, "payment-second"); !errors.Is(err, accounting.ErrIdempotencyConflict) {
		t.Fatalf("idempotency conflict = %v", err)
	}
	var paymentCount, allocationCount int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM payments`).Scan(&paymentCount); err != nil || paymentCount != 2 {
		t.Fatalf("payment count = %d, %v", paymentCount, err)
	}
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM payment_allocations`).Scan(&allocationCount); err != nil || allocationCount != 2 {
		t.Fatalf("allocation count = %d, %v", allocationCount, err)
	}

	page, err = service.Payables(context.Background(), testApprover, accounting.PayableFilter{})
	if err != nil {
		t.Fatal(err)
	}
	assertPayable(t, page.Payables[0], 37100, 1050, 36050, 1050, 0, 0, 0, payment.SettlementSettled)
	history, err := service.History(context.Background(), testApprover, expenseRecord.ID)
	if err != nil || len(history) != 2 {
		t.Fatalf("history = %+v, %v", history, err)
	}
	ids := map[string]bool{}
	for _, record := range history {
		for _, allocation := range record.Allocations {
			if ids[allocation.ID] {
				t.Fatalf("duplicate allocation ID %s", allocation.ID)
			}
			ids[allocation.ID] = true
		}
	}
	afterExpenses, err := store.ApprovedTotal(context.Background(), "company-a", accounting.ExpenseFilter{})
	if err != nil || afterExpenses != beforeExpenses {
		t.Fatalf("payments changed approved expense totals: before=%+v after=%+v err=%v", beforeExpenses, afterExpenses, err)
	}
	var status string
	var revision uint64
	if err := store.db.QueryRow(`SELECT status, source_revision FROM registry_entries WHERE company_id = ? AND record_type = 'payment' AND record_id = ?`, "company-a", first.ID).Scan(&status, &revision); err != nil || status != "recorded" || revision != 1 {
		t.Fatalf("payment registry = %s/%d, %v", status, revision, err)
	}
	if err := store.db.QueryRow(`SELECT status FROM expenses WHERE company_id = ? AND id = ?`, "company-a", expenseRecord.ID).Scan(&status); err != nil || status != string(expense.StatusApproved) {
		t.Fatalf("expense approval status changed to %s, %v", status, err)
	}
	events, err := store.PaymentAuditEvents(context.Background(), "company-a", first.ID)
	if err != nil || len(events) != 1 || events[0].After.Cash != "100.00" || len(events[0].After.Allocations) != 1 || events[0].After.Allocations[0].ID != first.Allocations[0].ID {
		t.Fatalf("payment audit = %+v, %v", events, err)
	}
}

func TestFullyWithheldSettlementAndReversalHaveNoCashMovement(t *testing.T) {
	store := openTestStore(t)
	expenseRecord := approvedPaymentExpense(t, store, "exp-fully-withheld", "company-a", "100")
	service := newPaymentService(store)
	input := supplierPaymentInput(expenseRecord.ID, 0, 35000)
	input.Method = ""
	input.Reference = "WHT-SETTLEMENT-001"
	recorded, err := service.RecordWithholding(context.Background(), testApprover, input, "withholding-settle")
	if err != nil {
		t.Fatal(err)
	}
	if recorded.Kind != payment.KindWithholdingSettlement || recorded.Direction != "" || recorded.Method != "" || recorded.Cash != 0 {
		t.Fatalf("withholding settlement became a transfer: %+v", recorded)
	}
	page, err := service.Payables(context.Background(), testApprover, accounting.PayableFilter{})
	if err != nil {
		t.Fatal(err)
	}
	assertPayable(t, page.Payables[0], 35000, 35000, 0, 35000, 0, 0, 0, payment.SettlementSettled)

	reversed, err := service.Reverse(context.Background(), testApprover, recorded.ID, "Certificate cancelled", "withholding-reverse")
	if err != nil {
		t.Fatal(err)
	}
	if reversed.Reversal == nil || reversed.Reversal.Allocations[0].Cash != 0 || reversed.Reversal.Allocations[0].ConfirmedWithholding != money.THB(-35000) {
		t.Fatalf("withholding reversal = %+v, %v", reversed.Reversal, err)
	}
	page, err = service.Payables(context.Background(), testApprover, accounting.PayableFilter{})
	if err != nil {
		t.Fatal(err)
	}
	assertPayable(t, page.Payables[0], 35000, 35000, 0, 0, 0, 35000, 35000, payment.SettlementUnpaid)
	var cashMovement int64
	if err := store.db.QueryRow(`SELECT COALESCE(SUM(cash_satang), 0) FROM payment_allocations`).Scan(&cashMovement); err != nil || cashMovement != 0 {
		t.Fatalf("withholding created cash movement %d, %v", cashMovement, err)
	}
	events, err := store.PaymentAuditEvents(context.Background(), "company-a", recorded.ID)
	if err != nil || len(events) != 2 || events[1].After.Reversal == nil || events[1].After.Reversal.Allocations[0].ConfirmedWithholding != "-350.00" {
		t.Fatalf("reversal audit effects = %+v, %v", events, err)
	}
}

func TestPaymentRejectsInvalidTargetsOverAllocationAndOtherCompanies(t *testing.T) {
	store := openTestStore(t)
	service := newPaymentService(store)
	for _, status := range []expense.Status{expense.StatusDraft, expense.StatusSubmitted, expense.StatusRejected} {
		record := makeExpense(t, "exp-invalid-"+string(status), testPreparer)
		record.Status = status
		createRecord(t, store, record, accounting.Idempotency{})
		if _, err := service.RecordCash(context.Background(), testApprover, supplierPaymentInput(record.ID, 100, 0), "invalid-"+string(status)); !errors.Is(err, payment.ErrInvalid) {
			t.Fatalf("%s target error = %v", status, err)
		}
	}
	approved := approvedPaymentExpense(t, store, "exp-over-allocation", "company-a", "0")
	input := supplierPaymentInput(approved.ID, 37101, 0)
	if _, err := service.RecordCash(context.Background(), testApprover, input, "over-allocation"); !errors.Is(err, payment.ErrInvalid) {
		t.Fatalf("over-allocation error = %v", err)
	}
	other := approvedPaymentExpense(t, store, "exp-other-company", "company-b", "0")
	if _, err := service.RecordCash(context.Background(), testApprover, supplierPaymentInput(other.ID, 100, 0), "cross-company"); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("cross-company payment error = %v", err)
	}
	page, err := service.Payables(context.Background(), party.Actor{UserID: "other", CompanyID: "company-b"}, accounting.PayableFilter{Party: approved.Supplier.SupplierID})
	if err != nil || page.Total != 1 || page.Payables[0].ExpenseID != other.ID {
		t.Fatalf("company isolation in payables = %+v, %v", page, err)
	}
	var count int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM payments`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("invalid payments persisted: count=%d err=%v", count, err)
	}
}

func TestPaymentReversalIsAppendOnlyAndRetrySafe(t *testing.T) {
	store := openTestStore(t)
	expenseRecord := approvedPaymentExpense(t, store, "exp-reverse", "company-a", "0")
	service := newPaymentService(store)
	recorded := recordCash(t, service, supplierPaymentInput(expenseRecord.ID, 37100, 0), "reverse-original")
	if _, err := service.Reverse(context.Background(), testApprover, recorded.ID, " ", "reverse-missing-reason"); !errors.Is(err, payment.ErrInvalid) {
		t.Fatalf("missing reversal reason error = %v", err)
	}
	reversed, err := service.Reverse(context.Background(), testApprover, recorded.ID, "Duplicate supplier transfer", "reverse-key")
	if err != nil {
		t.Fatal(err)
	}
	if reversed.Reversal == nil || reversed.Reversal.Reason != "Duplicate supplier transfer" || reversed.Reversal.Allocations[0].ID != recorded.Allocations[0].ID ||
		reversed.Reversal.Allocations[0].Cash != money.THB(-37100) || reversed.Allocations[0].Cash != money.THB(37100) {
		t.Fatalf("append-only reversal = %+v", reversed)
	}
	replay, err := service.Reverse(context.Background(), testApprover, recorded.ID, "Duplicate supplier transfer", "reverse-key")
	if err != nil || replay.Reversal == nil || replay.Reversal.ID != reversed.Reversal.ID {
		t.Fatalf("reversal replay = %+v, %v", replay, err)
	}
	if _, err := service.Reverse(context.Background(), testApprover, recorded.ID, "Changed reason", "reverse-key"); !errors.Is(err, accounting.ErrIdempotencyConflict) {
		t.Fatalf("reversal conflict = %v", err)
	}
	if _, err := service.Reverse(context.Background(), testApprover, recorded.ID, "Duplicate supplier transfer", "another-reverse-key"); !errors.Is(err, payment.ErrAlreadyReversed) {
		t.Fatalf("second reversal error = %v", err)
	}
	var reversalCount int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM payment_reversals`).Scan(&reversalCount); err != nil || reversalCount != 1 {
		t.Fatalf("reversal count = %d, %v", reversalCount, err)
	}
	page, err := service.Payables(context.Background(), testApprover, accounting.PayableFilter{})
	if err != nil {
		t.Fatal(err)
	}
	assertPayable(t, page.Payables[0], 37100, 0, 0, 0, 37100, 0, 37100, payment.SettlementUnpaid)
	var status string
	var revision uint64
	if err := store.db.QueryRow(`SELECT status, source_revision FROM registry_entries WHERE record_type = 'payment' AND record_id = ?`, recorded.ID).Scan(&status, &revision); err != nil || status != "reversed" || revision != 2 {
		t.Fatalf("reversed registry = %s/%d, %v", status, revision, err)
	}
	events, err := store.PaymentAuditEvents(context.Background(), "company-a", recorded.ID)
	if err != nil || len(events) != 2 || events[1].Before.Reversal != nil || events[1].After.Reversal == nil || events[1].After.Revision != 2 {
		t.Fatalf("reversal audit = %+v, %v", events, err)
	}
	if _, err := service.Get(context.Background(), party.Actor{UserID: "other", CompanyID: "company-b"}, recorded.ID); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("cross-company payment get = %v", err)
	}
}

func TestPayableFiltersSortingPaginationAndFilteredTotals(t *testing.T) {
	store := openTestStore(t)
	fixtures := []struct {
		id, party, date string
		gross           int64
	}{
		{"exp-payable-a", "party-alpha", "2026-11-01", 10000},
		{"exp-payable-b", "party-alpha", "2026-11-02", 20000},
		{"exp-payable-c", "party-beta", "2026-11-03", 30000},
		{"exp-payable-d", "party-alpha", "2026-11-04", 40000},
		{"exp-payable-e", "party-alpha", "2026-11-05", 50000},
	}
	for _, fixture := range fixtures {
		record := payableFixture(t, fixture.id, fixture.party, fixture.date, fixture.gross)
		createRecord(t, store, record, accounting.Idempotency{})
	}
	service := newPaymentService(store)
	recordCash(t, service, supplierPaymentInput("exp-payable-b", 5000, 0), "filter-pay-b")
	recordCash(t, service, supplierPaymentInput("exp-payable-c", 30000, 0), "filter-pay-c")
	recordCash(t, service, supplierPaymentInput("exp-payable-d", 10000, 0), "filter-pay-d")

	page, err := service.Payables(context.Background(), testApprover, accounting.PayableFilter{Sort: "document_date_asc", Page: 1, PageSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	assertPayableIDs(t, page, 5, 3, "exp-payable-a", "exp-payable-b")
	page, err = service.Payables(context.Background(), testApprover, accounting.PayableFilter{Sort: "document_date_asc", Page: 3, PageSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	assertPayableIDs(t, page, 5, 3, "exp-payable-e")
	page, err = service.Payables(context.Background(), testApprover, accounting.PayableFilter{Party: "party-alpha", Sort: "outstanding_total_desc", Page: 1, PageSize: 1})
	if err != nil {
		t.Fatal(err)
	}
	assertPayableIDs(t, page, 4, 4, "exp-payable-e")
	if page.Totals.Count != 4 || page.Totals.Gross != money.THB(120000) || page.Totals.ExpectedWithholding != 0 ||
		page.Totals.CashPaid != money.THB(15000) || page.Totals.OutstandingCash != money.THB(105000) || page.Totals.OutstandingTotal != money.THB(105000) {
		t.Fatalf("filtered totals = %+v", page.Totals)
	}
	from := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)
	page, err = service.Payables(context.Background(), testApprover, accounting.PayableFilter{Party: "party-alpha", From: &from, To: &to, Sort: "document_date_desc"})
	if err != nil {
		t.Fatal(err)
	}
	assertPayableIDs(t, page, 2, 1, "exp-payable-d", "exp-payable-b")
	settled := payment.SettlementSettled
	page, err = service.Payables(context.Background(), testApprover, accounting.PayableFilter{Status: &settled})
	if err != nil {
		t.Fatal(err)
	}
	assertPayableIDs(t, page, 1, 1, "exp-payable-c")
	page, err = service.Outstanding(context.Background(), testApprover, accounting.PayableFilter{Party: "party-alpha", Sort: "supplier_asc"})
	if err != nil {
		t.Fatal(err)
	}
	assertPayableIDs(t, page, 4, 1, "exp-payable-a", "exp-payable-b", "exp-payable-d", "exp-payable-e")
}

func TestConcurrentPaymentsCannotOverAllocateAndConcurrentReplayIsSafe(t *testing.T) {
	store := openTestStore(t)
	approvedPaymentExpense(t, store, "exp-concurrent-payment", "company-a", "0")
	service := newPaymentService(store)
	start := make(chan struct{})
	errs := make(chan error, 2)
	var wait sync.WaitGroup
	for i := range 2 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			input := supplierPaymentInput("exp-concurrent-payment", 30000, 0)
			input.Reference = fmt.Sprintf("concurrent-%d", i)
			<-start
			_, err := service.RecordCash(context.Background(), testApprover, input, fmt.Sprintf("concurrent-key-%d", i))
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
			t.Fatalf("concurrent payment error = %v", err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful concurrent payments = %d, want 1", successes)
	}
	page, err := service.Payables(context.Background(), testApprover, accounting.PayableFilter{})
	if err != nil {
		t.Fatal(err)
	}
	assertPayable(t, page.Payables[0], 37100, 0, 30000, 0, 7100, 0, 7100, payment.SettlementPartiallyPaid)

	approvedPaymentExpense(t, store, "exp-concurrent-replay", "company-a", "0")
	input := supplierPaymentInput("exp-concurrent-replay", 37100, 0)
	const attempts = 6
	start = make(chan struct{})
	results := make(chan payment.Payment, attempts)
	errs = make(chan error, attempts)
	for range attempts {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			record, err := service.RecordCash(context.Background(), testApprover, input, "concurrent-replay-key")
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
			t.Fatalf("concurrent replay error = %v", err)
		}
	}
	var originalID string
	for record := range results {
		if originalID == "" {
			originalID = record.ID
		}
		if record.ID != originalID {
			t.Fatalf("concurrent replay IDs differ: %s and %s", originalID, record.ID)
		}
	}
	var paymentCount, allocationCount int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM payments WHERE idempotency_key = 'concurrent-replay-key'`).Scan(&paymentCount); err != nil || paymentCount != 1 {
		t.Fatalf("replayed payment count = %d, %v", paymentCount, err)
	}
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM payment_allocations a JOIN payments p ON p.company_id = a.company_id AND p.id = a.payment_id WHERE p.idempotency_key = 'concurrent-replay-key'`).Scan(&allocationCount); err != nil || allocationCount != 1 {
		t.Fatalf("replayed allocation count = %d, %v", allocationCount, err)
	}
}

func payableFixture(t *testing.T, id, supplierID, date string, gross int64) expense.Expense {
	t.Helper()
	record := makeExpense(t, id, testPreparer)
	quantity, _ := money.ParseDecimal("1")
	record.Status = expense.StatusApproved
	record.Supplier.SupplierID = supplierID
	record.Supplier.LegalName = supplierID + " Limited"
	record.DocumentDate, _ = time.Parse("2006-01-02", date)
	record.WithholdingRate = 0
	record.Lines = []expense.Line{{
		Number: 1, Description: "Fictional service", CategoryCode: "SERVICE", CategoryName: "Services",
		Quantity: quantity, Unit: "job", UnitPrice: money.THB(gross), VATTreatment: tax.VATNone, VATRate: 0, VATRateSet: true,
	}}
	return record
}

func assertPayable(t *testing.T, got accounting.Payable, gross, expected, cash, confirmed, outstandingCash, outstandingWithholding, outstandingTotal int64, status payment.SettlementStatus) {
	t.Helper()
	if got.Gross != money.THB(gross) || got.ExpectedWithholding != money.THB(expected) || got.CashPaid != money.THB(cash) ||
		got.ConfirmedWithholding != money.THB(confirmed) || got.OutstandingCash != money.THB(outstandingCash) ||
		got.OutstandingWithholding != money.THB(outstandingWithholding) || got.OutstandingTotal != money.THB(outstandingTotal) || got.Status != status {
		t.Fatalf("payable = %+v, want gross=%d expected=%d cash=%d confirmed=%d outstanding=%d/%d/%d status=%s",
			got, gross, expected, cash, confirmed, outstandingCash, outstandingWithholding, outstandingTotal, status)
	}
}

func assertPayableIDs(t *testing.T, page accounting.PayablePage, total, pages int, ids ...string) {
	t.Helper()
	if page.Total != total || page.TotalPages != pages || len(page.Payables) != len(ids) {
		t.Fatalf("payable page = %+v, want total=%d pages=%d ids=%v", page, total, pages, ids)
	}
	for i, id := range ids {
		if page.Payables[i].ExpenseID != id {
			t.Errorf("payable %d = %s, want %s", i, page.Payables[i].ExpenseID, id)
		}
	}
}

func TestPaymentRecordRollsBackAllEffects(t *testing.T) {
	store := openTestStore(t)
	expenseRecord := approvedPaymentExpense(t, store, "exp-payment-rollback", "company-a", "0")
	target, err := store.PaymentTarget(context.Background(), "company-a", expenseRecord.ID)
	if err != nil {
		t.Fatal(err)
	}
	input := payment.Input{
		CompanyID: "company-a", PaymentDate: testTime, Method: "bank_transfer", Reference: "PAY-ROLLBACK",
		Cash: money.THB(1000), IdempotencyKey: "rollback-key",
		Allocations: []payment.AllocationInput{{ID: "allocation-rollback", AllocatedAt: testTime, Target: target, Cash: money.THB(1000)}},
	}
	record, err := payment.New("payment-rollback", input, testApprover.UserID, testTime)
	if err != nil {
		t.Fatal(err)
	}
	entry := accounting.RegistryForPayment(record)
	entry.CompanyID = "company-b"
	event := accounting.PaymentAuditEvent{
		ID: "audit-payment-rollback", CompanyID: record.CompanyID, AggregateID: record.ID, Action: "payment.record_cash",
		ActorUserID: testApprover.UserID, After: accounting.PaymentMaterialFor(record), OccurredAt: testTime,
	}
	if _, err := store.RecordPayment(context.Background(), record, []payment.Target{target}, entry, event, accounting.Idempotency{Key: "rollback-key", Fingerprint: "rollback-fingerprint"}); err == nil {
		t.Fatal("invalid payment registry unexpectedly committed")
	}
	if _, err := store.Payment(context.Background(), record.CompanyID, record.ID); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("payment survived rollback: %v", err)
	}
	checks := []struct {
		name, query, argument string
	}{
		{"payment_allocations", `SELECT COUNT(*) FROM payment_allocations WHERE payment_id = ?`, record.ID},
		{"registry_entries", `SELECT COUNT(*) FROM registry_entries WHERE record_type = 'payment' AND record_id = ?`, record.ID},
		{"audit_events", `SELECT COUNT(*) FROM audit_events WHERE aggregate_type = 'payment' AND aggregate_id = ?`, record.ID},
		{"idempotency_keys", `SELECT COUNT(*) FROM idempotency_keys WHERE key = ?`, "rollback-key"},
	}
	for _, check := range checks {
		var count int
		if err := store.db.QueryRow(check.query, check.argument).Scan(&count); err != nil || count != 0 {
			t.Fatalf("%s survived rollback: count=%d err=%v", check.name, count, err)
		}
	}
}
