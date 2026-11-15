package money_test

import (
	"testing"

	"agentaccount/money"
)

func TestMoneyArithmeticAndFormatting(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input string
		want  int64
		text  string
	}{
		{"0", 0, "0.00"},
		{"1070.00", 107000, "1070.00"},
		{"0.01", 1, "0.01"},
		{"-0.05", -5, "-0.05"},
		{"1.2", 120, "1.20"},
	}
	for _, test := range tests {
		value, err := money.Parse(test.input)
		if err != nil {
			t.Fatalf("Parse(%q): %v", test.input, err)
		}
		if value.Satang() != test.want || value.String() != test.text {
			t.Errorf("Parse(%q) = %d/%q, want %d/%q", test.input, value.Satang(), value.String(), test.want, test.text)
		}
	}
	for _, invalid := range []string{"", "1.001", "1e2", "one", "1."} {
		if _, err := money.Parse(invalid); err == nil {
			t.Errorf("Parse(%q) unexpectedly succeeded", invalid)
		}
	}
}

func TestQuantityMultiplicationRoundsHalfUp(t *testing.T) {
	t.Parallel()
	quantity, err := money.ParseDecimal("1.005")
	if err != nil {
		t.Fatal(err)
	}
	value, err := money.THB(100).Mul(quantity)
	if err != nil {
		t.Fatal(err)
	}
	if value != money.THB(101) {
		t.Fatalf("got %s, want 1.01", value)
	}
	negative, err := money.THB(-100).Mul(quantity)
	if err != nil {
		t.Fatal(err)
	}
	if negative != money.THB(-101) {
		t.Fatalf("got %s, want -1.01", negative)
	}
}
