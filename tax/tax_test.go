package tax_test

import (
	"testing"

	"agentaccount/money"
	"agentaccount/tax"
)

func TestCalculateVAT(t *testing.T) {
	t.Parallel()
	rate := tax.MustRate("7")
	tests := []struct {
		name      string
		treatment tax.VATTreatment
		amount    int64
		base      int64
		vat       int64
		gross     int64
	}{
		{"excluded", tax.VATExcluded, 100000, 100000, 7000, 107000},
		{"included", tax.VATIncluded, 107000, 100000, 7000, 107000},
		{"included rounded", tax.VATIncluded, 100, 93, 7, 100},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := tax.CalculateVAT(money.THB(test.amount), test.treatment, rate)
			if err != nil {
				t.Fatal(err)
			}
			if got.Base.Satang() != test.base || got.Tax.Satang() != test.vat || got.Gross.Satang() != test.gross {
				t.Fatalf("got base=%d vat=%d gross=%d", got.Base.Satang(), got.Tax.Satang(), got.Gross.Satang())
			}
		})
	}
	zero := tax.MustRate("0")
	if got, err := tax.CalculateVAT(money.THB(500), tax.VATNone, zero); err != nil || got.Gross != money.THB(500) {
		t.Fatalf("non-VAT calculation = %+v, %v", got, err)
	}
	if _, err := tax.CalculateVAT(money.THB(500), tax.VATNone, rate); err == nil {
		t.Fatal("non-VAT treatment with a nonzero rate succeeded")
	}
}

func TestWithholdingIsSeparate(t *testing.T) {
	t.Parallel()
	got, err := tax.Withholding(money.THB(100000), tax.MustRate("3"))
	if err != nil {
		t.Fatal(err)
	}
	if got != money.THB(3000) {
		t.Fatalf("got %s, want 30.00", got)
	}
}

func TestRateRejectsNonDecimalAndExcessPrecision(t *testing.T) {
	t.Parallel()
	for _, input := range []string{"1/2", "1e0", "7.001", "7.", "seven"} {
		if _, err := tax.ParseRate(input); err == nil {
			t.Errorf("ParseRate(%q) unexpectedly succeeded", input)
		}
	}
}
