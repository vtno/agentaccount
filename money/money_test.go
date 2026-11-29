package money_test

import (
	"encoding/json"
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

func TestDecimalAddSubAndCmp(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		left        string
		right       string
		wantSum     string
		wantDiff    string
		wantCompare int
	}{
		{name: "different scales", left: "1.5", right: "0.25", wantSum: "1.75", wantDiff: "1.25", wantCompare: 1},
		{name: "negative result", left: "0.25", right: "1.5", wantSum: "1.75", wantDiff: "-1.25", wantCompare: -1},
		{name: "equal", left: "2.0", right: "2", wantSum: "4", wantDiff: "0", wantCompare: 0},
		{name: "six place precision", left: "0.000001", right: "0.000009", wantSum: "0.00001", wantDiff: "-0.000008", wantCompare: -1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			left, _ := money.ParseDecimal(test.left)
			right, _ := money.ParseDecimal(test.right)
			sum, err := left.Add(right)
			if err != nil || sum.String() != test.wantSum {
				t.Fatalf("sum = %s, %v; want %s", sum, err, test.wantSum)
			}
			difference, err := left.Sub(right)
			if err != nil || difference.String() != test.wantDiff {
				t.Fatalf("difference = %s, %v; want %s", difference, err, test.wantDiff)
			}
			comparison, err := left.Cmp(right)
			if err != nil || comparison != test.wantCompare {
				t.Fatalf("comparison = %d, %v; want %d", comparison, err, test.wantCompare)
			}
		})
	}
}

func TestDecimalArithmeticOverflow(t *testing.T) {
	t.Parallel()
	max, _ := money.ParseDecimal("9223372036854775807")
	one, _ := money.ParseDecimal("1")
	if _, err := max.Add(one); err == nil {
		t.Fatal("expected addition overflow")
	}
	if _, err := max.Sub(money.Decimal{}); err != nil {
		t.Fatalf("valid subtraction overflowed: %v", err)
	}
}

func TestDecimalAlignmentAvoidsIntermediateOverflow(t *testing.T) {
	t.Parallel()
	max, _ := money.ParseDecimal("9223372036854775807")
	zero, _ := money.ParseDecimal("0.0")
	sum, err := max.Add(zero)
	if err != nil || sum.String() != max.String() {
		t.Fatalf("max plus scaled zero = %s, %v", sum, err)
	}
	comparison, err := max.Cmp(zero)
	if err != nil || comparison != 1 {
		t.Fatalf("max compared with scaled zero = %d, %v", comparison, err)
	}
}

func TestDecimalStringHandlesMinimumCoefficient(t *testing.T) {
	t.Parallel()
	minimum, _ := money.ParseDecimal("-922337203685477580.7")
	fraction, _ := money.ParseDecimal("0.1")
	result, err := minimum.Sub(fraction)
	if err != nil {
		t.Fatal(err)
	}
	const expected = "-922337203685477580.8"
	if result.String() != expected {
		t.Fatalf("minimum subtraction = %q, want %q", result.String(), expected)
	}
	if _, err := money.ParseDecimal(result.String()); err != nil {
		t.Fatalf("minimum result cannot be parsed: %v", err)
	}
}

func TestDecimalJSONRoundTrip(t *testing.T) {
	t.Parallel()
	original, _ := money.ParseDecimal("-12.340001")
	encoded, err := json.Marshal(original)
	if err != nil || string(encoded) != `"-12.340001"` {
		t.Fatalf("JSON = %s, %v", encoded, err)
	}
	var decoded money.Decimal
	if err := json.Unmarshal(encoded, &decoded); err != nil || decoded.String() != original.String() {
		t.Fatalf("round trip = %s, %v", decoded.String(), err)
	}
}
