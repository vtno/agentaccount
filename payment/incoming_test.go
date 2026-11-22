package payment_test

import (
	"errors"
	"testing"
	"time"

	"agentaccount/document"
	"agentaccount/money"
	"agentaccount/payment"
)

func invoiceTarget(gross, withholding int64) payment.Target {
	return payment.Target{
		Document: document.Ref{ID: "invoice-001", CompanyID: "company-demo", Type: document.TypeInvoice},
		Issued:   true, Gross: money.THB(gross), ExpectedWithholding: money.THB(withholding),
	}
}

func TestIncomingPaymentTracksCashAndConfirmedWithholdingSeparately(t *testing.T) {
	t.Parallel()
	target := invoiceTarget(10001, 301)
	input := paymentInput(9700, allocation(target, 9700, 301))
	input.PaymentAccountID = "account-001"
	recorded, err := payment.NewIncoming("incoming-001", input, "user-owner", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if recorded.Direction != payment.DirectionIncoming || recorded.Reference != "PAY-202611-001" || recorded.PaymentAccountID != "account-001" {
		t.Fatalf("incoming payment metadata = %+v", recorded)
	}
	balance, err := payment.Settlement(target, recorded.Allocations...)
	if err != nil {
		t.Fatal(err)
	}
	assertBalance(t, balance, 9700, 301, 0, 0, payment.SettlementSettled)
}

func TestIncomingPaymentRequiresReference(t *testing.T) {
	t.Parallel()
	input := paymentInput(10000, allocation(invoiceTarget(10000, 0), 10000, 0))
	input.Reference = " "
	_, err := payment.NewIncoming("incoming-missing-reference", input, "user-owner", fixedNow)
	assertValidation(t, err, "reference", -1)
}

func TestIncomingPaymentRejectsDraftOverpaymentAndUnexpectedWithholding(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		target payment.Target
		cash   int64
		wht    int64
		field  string
	}{
		{name: "draft", target: func() payment.Target { target := invoiceTarget(10000, 0); target.Issued = false; return target }(), cash: 10000, field: "target.issued"},
		{name: "overpayment by one satang", target: invoiceTarget(10000, 0), cash: 10001, field: "cash"},
		{name: "unexpected withholding", target: invoiceTarget(10000, 0), cash: 10000, wht: 1, field: "confirmed_withholding"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := paymentInput(test.cash, allocation(test.target, test.cash, test.wht))
			_, err := payment.NewIncoming("incoming-invalid", input, "user-owner", fixedNow)
			assertValidation(t, err, test.field, 0)
		})
	}
}

func TestIncomingReversalRestoresInvoiceBalanceWithoutEditingHistory(t *testing.T) {
	t.Parallel()
	target := invoiceTarget(10000, 0)
	recorded, err := payment.NewIncoming("incoming-reverse", paymentInput(4000, allocation(target, 4000, 0)), "user-owner", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	original := recorded.Allocations[0]
	if _, err := recorded.Reverse("reversal-incoming", "user-owner", "Duplicate customer transfer", fixedNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if recorded.Allocations[0] != original || recorded.Reversal.Allocations[0].Cash != money.THB(-4000) {
		t.Fatalf("reversal edited original history: %+v", recorded)
	}
	balance, err := payment.Settlement(target, append(recorded.Allocations, recorded.Reversal.Allocations...)...)
	if err != nil {
		t.Fatal(err)
	}
	assertBalance(t, balance, 0, 0, 10000, 0, payment.SettlementUnpaid)
	if _, err := recorded.Reverse("reversal-again", "user-owner", "Again", fixedNow); !errors.Is(err, payment.ErrAlreadyReversed) {
		t.Fatalf("duplicate reversal error = %v", err)
	}
}
