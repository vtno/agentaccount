package payment_test

import (
	"errors"
	"math"
	"strconv"
	"testing"
	"time"

	"agentaccount/document"
	"agentaccount/money"
	"agentaccount/payment"
)

var (
	fixedNow   = time.Date(2026, 11, 15, 9, 30, 0, 0, time.UTC)
	paymentDay = time.Date(2026, 11, 14, 16, 45, 0, 0, time.FixedZone("ICT", 7*60*60))
)

func expenseTarget(gross, withholding int64) payment.Target {
	return payment.Target{
		Document: document.Ref{ID: "exp-001", CompanyID: "company-demo", Type: document.TypeExpense},
		Approved: true, Gross: money.THB(gross), ExpectedWithholding: money.THB(withholding),
	}
}

func paymentInput(cash int64, allocations ...payment.AllocationInput) payment.Input {
	for i := range allocations {
		allocations[i].ID = "allocation-" + strconv.Itoa(i+1)
		allocations[i].AllocatedAt = fixedNow.Add(time.Duration(i) * time.Minute)
	}
	return payment.Input{
		CompanyID: "company-demo", PaymentDate: paymentDay, Method: "bank_transfer",
		Reference: "PAY-202611-001", Cash: money.THB(cash), IdempotencyKey: "idempotency-pay-001", Allocations: allocations,
	}
}

func allocation(target payment.Target, cash, withholding int64) payment.AllocationInput {
	item := payment.AllocationInput{Target: target, Cash: money.THB(cash), ConfirmedWithholding: money.THB(withholding)}
	if withholding != 0 {
		item.WithholdingReference = "WHT-CERT-001"
	}
	return item
}

func record(t *testing.T, id string, input payment.Input) payment.Payment {
	t.Helper()
	record, err := payment.New(id, input, "user-accountant", fixedNow)
	if err != nil {
		t.Fatalf("New(%s): %v", id, err)
	}
	return record
}

func TestPartialAndMultiplePaymentsSettleExactly(t *testing.T) {
	t.Parallel()
	target := expenseTarget(100000, 3000)
	first := record(t, "pay-001", paymentInput(40000, allocation(target, 40000, 0)))
	firstBalance, err := payment.Settlement(target, first.Allocations...)
	if err != nil {
		t.Fatal(err)
	}
	assertBalance(t, firstBalance, 40000, 0, 57000, 3000, payment.SettlementPartiallyPaid)

	secondTarget := target
	secondTarget.PriorCash = firstBalance.Cash
	secondTarget.PriorConfirmedWithholding = firstBalance.ConfirmedWithholding
	second := record(t, "pay-002", paymentInput(57000, allocation(secondTarget, 57000, 3000)))
	settled, err := payment.Settlement(secondTarget, second.Allocations...)
	if err != nil {
		t.Fatal(err)
	}
	assertBalance(t, settled, 97000, 3000, 0, 0, payment.SettlementSettled)

	reversal, err := second.Reverse("reversal-002", "user-owner", "Incorrect final transfer", fixedNow.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	effects := append(append(append([]payment.Allocation(nil), first.Allocations...), second.Allocations...), reversal.Allocations...)
	afterReversal, err := payment.Settlement(target, effects...)
	if err != nil {
		t.Fatal(err)
	}
	assertBalance(t, afterReversal, 40000, 0, 57000, 3000, payment.SettlementPartiallyPaid)

	if first.Direction != payment.DirectionOutgoing || first.CompanyID != target.Document.CompanyID || first.Cash != money.THB(40000) {
		t.Fatalf("payment identity or cash is incorrect: %+v", first)
	}
	wantDate := time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)
	if !first.PaymentDate.Equal(wantDate) || !first.CreatedAt.Equal(fixedNow) || first.CreatedBy != "user-accountant" {
		t.Fatalf("payment metadata is incorrect: %+v", first)
	}
}

func TestSettlementStates(t *testing.T) {
	t.Parallel()
	withoutWithholding := expenseTarget(10000, 0)
	withWithholding := expenseTarget(10000, 1000)
	tests := []struct {
		name        string
		target      payment.Target
		allocations []payment.Allocation
		wantStatus  payment.SettlementStatus
	}{
		{name: "unpaid", target: withoutWithholding, wantStatus: payment.SettlementUnpaid},
		{name: "partial cash", target: withoutWithholding, allocations: positiveAllocations(withoutWithholding, 1, 0), wantStatus: payment.SettlementPartiallyPaid},
		{name: "exact without withholding", target: withoutWithholding, allocations: positiveAllocations(withoutWithholding, 10000, 0), wantStatus: payment.SettlementSettled},
		{name: "net cash without certificate", target: withWithholding, allocations: positiveAllocations(withWithholding, 9000, 0), wantStatus: payment.SettlementPartiallyPaid},
		{name: "withholding without full cash", target: withWithholding, allocations: positiveAllocations(withWithholding, 1, 1000), wantStatus: payment.SettlementPartiallyPaid},
		{name: "exact cash and withholding", target: withWithholding, allocations: positiveAllocations(withWithholding, 9000, 1000), wantStatus: payment.SettlementSettled},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			balance, err := payment.Settlement(test.target, test.allocations...)
			if err != nil {
				t.Fatal(err)
			}
			if balance.Status != test.wantStatus {
				t.Fatalf("status = %s, want %s (balance %+v)", balance.Status, test.wantStatus, balance)
			}
		})
	}
}

func positiveAllocations(target payment.Target, cash, withholding int64) []payment.Allocation {
	return []payment.Allocation{{
		Document: target.Document, Cash: money.THB(cash), ConfirmedWithholding: money.THB(withholding),
		WithholdingReference: "WHT-CERT-001",
	}}
}

func TestReversalCreatesNegativeEffectsAndRecomputesBalance(t *testing.T) {
	t.Parallel()
	target := expenseTarget(10000, 1000)
	recorded := record(t, "pay-reverse", paymentInput(9000, allocation(target, 9000, 1000)))
	originalAllocations := append([]payment.Allocation(nil), recorded.Allocations...)
	reversedAt := fixedNow.Add(2 * time.Hour)
	reversal, err := recorded.Reverse("reversal-001", "user-owner", "Duplicate supplier transfer", reversedAt)
	if err != nil {
		t.Fatal(err)
	}
	if reversal.PaymentID != recorded.ID || reversal.CompanyID != recorded.CompanyID || reversal.ActorID != "user-owner" ||
		reversal.Reason != "Duplicate supplier transfer" || !reversal.ReversedAt.Equal(reversedAt) {
		t.Fatalf("reversal metadata is incorrect: %+v", reversal)
	}
	if len(reversal.Allocations) != 1 || reversal.Allocations[0].Cash != money.THB(-9000) || reversal.Allocations[0].ConfirmedWithholding != money.THB(-1000) {
		t.Fatalf("reversal effects are not negative: %+v", reversal.Allocations)
	}
	if recorded.Allocations[0] != originalAllocations[0] {
		t.Fatalf("original allocation was edited: %+v", recorded.Allocations)
	}
	effects := append(append([]payment.Allocation(nil), recorded.Allocations...), reversal.Allocations...)
	balance, err := payment.Settlement(target, effects...)
	if err != nil {
		t.Fatal(err)
	}
	assertBalance(t, balance, 0, 0, 9000, 1000, payment.SettlementUnpaid)
	if _, err := recorded.Reverse("reversal-002", "user-owner", "Again", reversedAt); !errors.Is(err, payment.ErrAlreadyReversed) {
		t.Fatalf("duplicate reversal error = %v", err)
	}
}

func TestPaymentValidation(t *testing.T) {
	t.Parallel()
	validTarget := expenseTarget(10000, 1000)
	tests := []struct {
		name      string
		id        string
		actor     string
		now       time.Time
		mutate    func(*payment.Input)
		wantField string
		wantLine  int
	}{
		{name: "missing ID", id: " ", actor: "actor", now: fixedNow, wantField: "id", wantLine: -1},
		{name: "missing company", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.CompanyID = "" }, wantField: "company_id", wantLine: -1},
		{name: "missing date", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.PaymentDate = time.Time{} }, wantField: "payment_date", wantLine: -1},
		{name: "missing method", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.Method = " " }, wantField: "method", wantLine: -1},
		{name: "missing reference", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.Reference = "" }, wantField: "reference", wantLine: -1},
		{name: "zero payment cash", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.Cash = 0 }, wantField: "cash", wantLine: -1},
		{name: "negative payment cash", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.Cash = -1 }, wantField: "cash", wantLine: -1},
		{name: "no allocations", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.Allocations = nil }, wantField: "allocations", wantLine: -1},
		{name: "missing actor", id: "pay", actor: " ", now: fixedNow, wantField: "created_by", wantLine: -1},
		{name: "missing timestamp", id: "pay", actor: "actor", wantField: "created_at", wantLine: -1},
		{name: "cross company", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.Allocations[0].Target.Document.CompanyID = "other-company" }, wantField: "target.company_id", wantLine: 0},
		{name: "not approved", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.Allocations[0].Target.Approved = false }, wantField: "target.approved", wantLine: 0},
		{name: "unsupported target", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.Allocations[0].Target.Document.Type = document.TypePurchaseOrder }, wantField: "target.type", wantLine: 0},
		{name: "missing document ID", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.Allocations[0].Target.Document.ID = "" }, wantField: "target.id", wantLine: 0},
		{name: "nonpositive gross", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.Allocations[0].Target.Gross = 0 }, wantField: "target.gross", wantLine: 0},
		{name: "zero allocation cash", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.Allocations[0].Cash = 0 }, wantField: "cash", wantLine: 0},
		{name: "negative allocation cash", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.Allocations[0].Cash = -1 }, wantField: "cash", wantLine: 0},
		{name: "negative withholding", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.Allocations[0].ConfirmedWithholding = -1 }, wantField: "confirmed_withholding", wantLine: 0},
		{name: "missing withholding evidence", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.Allocations[0].WithholdingReference = " " }, wantField: "withholding_reference", wantLine: 0},
		{name: "withholding above expected", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.Allocations[0].ConfirmedWithholding = 1001 }, wantField: "confirmed_withholding", wantLine: 0},
		{name: "cash beyond net due", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.Cash = 9001; in.Allocations[0].Cash = 9001 }, wantField: "cash", wantLine: 0},
		{name: "underallocated payment", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.Allocations[0].Cash = 8999 }, wantField: "cash", wantLine: -1},
		{name: "overallocated payment", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.Cash = 8000 }, wantField: "cash", wantLine: -1},
		{name: "prior cash beyond net due", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.Allocations[0].Target.PriorCash = 9001 }, wantField: "cash", wantLine: 0},
		{name: "prior withholding above expected", id: "pay", actor: "actor", now: fixedNow, mutate: func(in *payment.Input) { in.Allocations[0].Target.PriorConfirmedWithholding = 1001 }, wantField: "confirmed_withholding", wantLine: 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := paymentInput(9000, allocation(validTarget, 9000, 1000))
			if test.mutate != nil {
				test.mutate(&input)
			}
			_, err := payment.New(test.id, input, test.actor, test.now)
			assertValidation(t, err, test.wantField, test.wantLine)
		})
	}
}

func TestWithholdingIsNotCashOrDiscount(t *testing.T) {
	t.Parallel()
	target := expenseTarget(10000, 1000)
	_, err := payment.New("pay-too-much", paymentInput(10000, allocation(target, 10000, 1000)), "actor", fixedNow)
	assertValidation(t, err, "cash", 0)

	withoutExpected := expenseTarget(10000, 0)
	_, err = payment.New("pay-unexpected-wht", paymentInput(10000, allocation(withoutExpected, 10000, 1)), "actor", fixedNow)
	assertValidation(t, err, "confirmed_withholding", 0)
}

func TestMultipleAllocationsToOneExpenseUseRunningBalance(t *testing.T) {
	t.Parallel()
	target := expenseTarget(10000, 0)
	input := paymentInput(10000, allocation(target, 4000, 0), allocation(target, 6000, 0))
	recorded := record(t, "pay-split", input)
	balance, err := payment.Settlement(target, recorded.Allocations...)
	if err != nil {
		t.Fatal(err)
	}
	assertBalance(t, balance, 10000, 0, 0, 0, payment.SettlementSettled)
}

func TestMoneyOverflowBoundaries(t *testing.T) {
	t.Parallel()
	t.Run("target cash total", func(t *testing.T) {
		target := expenseTarget(math.MaxInt64, 0)
		target.PriorCash = money.THB(math.MaxInt64 - 1)
		input := paymentInput(2, allocation(target, 2, 0))
		_, err := payment.New("pay-overflow-target", input, "actor", fixedNow)
		assertValidation(t, err, "cash", 0)
	})
	t.Run("payment allocation sum", func(t *testing.T) {
		first := expenseTarget(math.MaxInt64, 0)
		second := expenseTarget(100, 0)
		second.Document.ID = "exp-002"
		input := paymentInput(math.MaxInt64, allocation(first, math.MaxInt64, 0), allocation(second, 1, 0))
		_, err := payment.New("pay-overflow-total", input, "actor", fixedNow)
		assertValidation(t, err, "cash", 1)
	})
}

func TestReversalValidation(t *testing.T) {
	t.Parallel()
	target := expenseTarget(10000, 0)
	tests := []struct {
		name      string
		id        string
		actor     string
		reason    string
		now       time.Time
		wantField string
	}{
		{name: "missing ID", actor: "actor", reason: "reason", now: fixedNow, wantField: "reversal_id"},
		{name: "missing actor", id: "rev", reason: "reason", now: fixedNow, wantField: "actor_id"},
		{name: "missing reason", id: "rev", actor: "actor", reason: " ", now: fixedNow, wantField: "reason"},
		{name: "missing timestamp", id: "rev", actor: "actor", reason: "reason", wantField: "reversed_at"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorded := record(t, "pay-reverse-validation", paymentInput(10000, allocation(target, 10000, 0)))
			_, err := recorded.Reverse(test.id, test.actor, test.reason, test.now)
			assertValidation(t, err, test.wantField, -1)
			if recorded.Reversal != nil {
				t.Fatal("invalid reversal changed payment")
			}
		})
	}
}

func assertValidation(t *testing.T, err error, field string, allocation int) {
	t.Helper()
	if !errors.Is(err, payment.ErrInvalid) {
		t.Fatalf("error = %v, want invalid payment", err)
	}
	var validation *payment.ValidationError
	if !errors.As(err, &validation) {
		t.Fatalf("error = %T %v, want ValidationError", err, err)
	}
	if validation.Field != field || validation.Allocation != allocation {
		t.Fatalf("validation = %s at %d, want %s at %d (%v)", validation.Field, validation.Allocation, field, allocation, err)
	}
}

func assertBalance(t *testing.T, got payment.Balance, cash, withholding, outstandingCash, outstandingWithholding int64, status payment.SettlementStatus) {
	t.Helper()
	if got.Cash != money.THB(cash) || got.ConfirmedWithholding != money.THB(withholding) ||
		got.OutstandingCash != money.THB(outstandingCash) || got.OutstandingWithholding != money.THB(outstandingWithholding) || got.Status != status {
		t.Fatalf("balance = %+v, want cash=%d withholding=%d outstanding=%d/%d status=%s", got, cash, withholding, outstandingCash, outstandingWithholding, status)
	}
}
