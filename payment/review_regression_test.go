package payment_test

import (
	"testing"
	"time"

	"agentaccount/money"
	"agentaccount/payment"
)

func TestPaymentAndAllocationIdentitiesSurviveConstructionAndReversal(t *testing.T) {
	t.Parallel()
	target := expenseTarget(10000, 0)
	input := paymentInput(10000, allocation(target, 10000, 0))
	input.IdempotencyKey = " company-request-042 "
	input.Allocations[0].ID = " allocation-042 "
	allocatedAt := fixedNow.Add(15 * time.Minute)
	input.Allocations[0].AllocatedAt = allocatedAt
	recorded, err := payment.New("pay-identity", input, "user-accountant", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if recorded.Kind != payment.KindCashPayment || recorded.IdempotencyKey != "company-request-042" || recorded.CompanyID != "company-demo" {
		t.Fatalf("payment identity was not retained: %+v", recorded)
	}
	if len(recorded.Allocations) != 1 || recorded.Allocations[0].ID != "allocation-042" || !recorded.Allocations[0].AllocatedAt.Equal(allocatedAt) {
		t.Fatalf("allocation identity was not retained: %+v", recorded.Allocations)
	}
	reversal, err := recorded.Reverse("reversal-identity", "user-owner", "Incorrect payment", fixedNow.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if reversal.Allocations[0].ID != "allocation-042" || !reversal.Allocations[0].AllocatedAt.Equal(allocatedAt) {
		t.Fatalf("reversal lost allocation identity: %+v", reversal.Allocations[0])
	}
}

func TestAllocationIdentityValidation(t *testing.T) {
	t.Parallel()
	target := expenseTarget(10000, 0)
	tests := []struct {
		name      string
		mutate    func(*payment.Input)
		wantField string
		wantLine  int
	}{
		{name: "missing payment idempotency key", mutate: func(in *payment.Input) { in.IdempotencyKey = " " }, wantField: "idempotency_key", wantLine: -1},
		{name: "missing allocation ID", mutate: func(in *payment.Input) { in.Allocations[0].ID = "" }, wantField: "id", wantLine: 0},
		{name: "missing allocation timestamp", mutate: func(in *payment.Input) { in.Allocations[0].AllocatedAt = time.Time{} }, wantField: "allocated_at", wantLine: 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := paymentInput(10000, allocation(target, 10000, 0))
			test.mutate(&input)
			_, err := payment.New("pay-invalid-identity", input, "actor", fixedNow)
			assertValidation(t, err, test.wantField, test.wantLine)
		})
	}

	t.Run("duplicate allocation ID", func(t *testing.T) {
		input := paymentInput(10000, allocation(target, 4000, 0), allocation(target, 6000, 0))
		input.Allocations[1].ID = input.Allocations[0].ID
		_, err := payment.New("pay-duplicate-allocation", input, "actor", fixedNow)
		assertValidation(t, err, "id", 1)
	})
}

func TestFullyWithheldExpenseSettlesWithoutCashOrTransferMetadata(t *testing.T) {
	t.Parallel()
	target := expenseTarget(10000, 10000)
	input := withholdingInput(target, 10000)
	recorded, err := payment.NewWithholdingSettlement("pay-fully-withheld", input, "user-accountant", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if recorded.Kind != payment.KindWithholdingSettlement || recorded.Direction != "" || recorded.Method != "" || recorded.Cash != 0 {
		t.Fatalf("withholding settlement looks like an external transfer: %+v", recorded)
	}
	balance, err := payment.Settlement(target, recorded.Allocations...)
	if err != nil {
		t.Fatal(err)
	}
	assertBalance(t, balance, 0, 10000, 0, 0, payment.SettlementSettled)

	reversal, err := recorded.Reverse("reversal-fully-withheld", "user-owner", "Certificate cancelled", fixedNow.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if reversal.Allocations[0].Cash != 0 || reversal.Allocations[0].ConfirmedWithholding != money.THB(-10000) ||
		reversal.Allocations[0].ID != recorded.Allocations[0].ID || !reversal.Allocations[0].AllocatedAt.Equal(recorded.Allocations[0].AllocatedAt) {
		t.Fatalf("withholding reversal effects are incorrect: %+v", reversal.Allocations[0])
	}
	effects := append(append([]payment.Allocation(nil), recorded.Allocations...), reversal.Allocations...)
	balance, err = payment.Settlement(target, effects...)
	if err != nil {
		t.Fatal(err)
	}
	assertBalance(t, balance, 0, 0, 0, 10000, payment.SettlementUnpaid)
}

func TestZeroCashWithholdingSettlementValidation(t *testing.T) {
	t.Parallel()
	target := expenseTarget(10000, 10000)
	tests := []struct {
		name      string
		ordinary  bool
		mutate    func(*payment.Input)
		wantField string
		wantLine  int
	}{
		{name: "ordinary payment still requires cash", ordinary: true, wantField: "cash", wantLine: -1},
		{name: "record cash must be zero", mutate: func(in *payment.Input) { in.Cash = 1 }, wantField: "cash", wantLine: -1},
		{name: "allocation cash must be zero", mutate: func(in *payment.Input) { in.Allocations[0].Cash = 1 }, wantField: "cash", wantLine: 0},
		{name: "positive confirmed withholding required", mutate: func(in *payment.Input) {
			in.Allocations[0].ConfirmedWithholding = 0
			in.Allocations[0].WithholdingReference = ""
		}, wantField: "confirmed_withholding", wantLine: -1},
		{name: "partial withholding does not settle", mutate: func(in *payment.Input) { in.Allocations[0].ConfirmedWithholding = 9999 }, wantField: "confirmed_withholding", wantLine: 0},
		{name: "outstanding cash does not settle", mutate: func(in *payment.Input) { in.Allocations[0].Target.Gross = 10001 }, wantField: "cash", wantLine: 0},
		{name: "bank method is not transfer evidence", mutate: func(in *payment.Input) { in.Method = "bank_transfer" }, wantField: "method", wantLine: -1},
		{name: "certificate remains required", mutate: func(in *payment.Input) { in.Allocations[0].WithholdingReference = "" }, wantField: "withholding_reference", wantLine: 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := withholdingInput(target, 10000)
			if test.mutate != nil {
				test.mutate(&input)
			}
			var err error
			if test.ordinary {
				input.Method = "bank_transfer"
				_, err = payment.New("pay-ordinary-zero", input, "actor", fixedNow)
			} else {
				_, err = payment.NewWithholdingSettlement("pay-invalid-withholding", input, "actor", fixedNow)
			}
			assertValidation(t, err, test.wantField, test.wantLine)
		})
	}
}

func withholdingInput(target payment.Target, withholding int64) payment.Input {
	input := paymentInput(0, allocation(target, 0, withholding))
	input.Method = ""
	input.Reference = "WHT-SETTLEMENT-001"
	input.IdempotencyKey = "idempotency-withholding-001"
	return input
}
