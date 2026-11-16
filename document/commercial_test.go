package document_test

import (
	"errors"
	"testing"

	"agentaccount/document"
	"agentaccount/money"
	"agentaccount/tax"
)

func TestLineCalculateExactTotals(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(*document.Line)
		want   document.LineTotals
	}{
		{
			name: "VAT excluded with quantity and discount",
			change: func(line *document.Line) {
				line.Discount = money.THB(1000)
			},
			want: document.LineTotals{Subtotal: money.THB(100000), Discount: money.THB(1000), Base: money.THB(99000), VAT: money.THB(6930), Gross: money.THB(105930)},
		},
		{
			name: "VAT included",
			change: func(line *document.Line) {
				line.Quantity = decimal(t, "1")
				line.UnitPrice = money.THB(10700)
				line.VATTreatment = tax.VATIncluded
			},
			want: document.LineTotals{Subtotal: money.THB(10700), Base: money.THB(10000), VAT: money.THB(700), Gross: money.THB(10700)},
		},
		{
			name: "non VAT with rounded quantity",
			change: func(line *document.Line) {
				line.Quantity = decimal(t, "1.005")
				line.UnitPrice = money.THB(100)
				line.Discount = money.THB(1)
				line.VATTreatment = tax.VATNone
				line.VATRate = 0
				line.VATRateSet = true
			},
			want: document.LineTotals{Subtotal: money.THB(101), Discount: money.THB(1), Base: money.THB(100), Gross: money.THB(100)},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			line := commercialLine(t)
			test.change(&line)
			got, err := line.Calculate()
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("totals = %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestCalculateTotalsAggregatesCompleteLines(t *testing.T) {
	t.Parallel()
	first := commercialLine(t)
	second := commercialLine(t)
	second.Number = 2
	second.Description = "Delivery"
	second.Quantity = decimal(t, "1")
	second.UnitPrice = money.THB(10000)
	second.Discount = money.THB(1000)
	second.VATTreatment = tax.VATNone
	second.VATRate = 0
	second.VATRateSet = true
	partial := document.Line{Number: 3, Description: "Incomplete"}
	lines := []document.Line{first, second, partial}

	got, err := document.CalculateTotals(lines, tax.MustRate("3"))
	if err != nil {
		t.Fatal(err)
	}
	want := document.Totals{
		Subtotal: money.THB(110000), Discount: money.THB(1000), TaxableBase: money.THB(109000),
		VAT: money.THB(7000), Gross: money.THB(116000), Withholding: money.THB(3270), Net: money.THB(112730),
	}
	if got != want {
		t.Fatalf("totals = %+v, want %+v", got, want)
	}
	lineTotals, err := document.CalculateLineTotals(lines)
	if err != nil {
		t.Fatal(err)
	}
	if len(lineTotals) != 3 || lineTotals[2] != (document.LineTotals{}) {
		t.Fatalf("partial line totals = %+v", lineTotals)
	}
}

func TestLineValidationErrorIdentity(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		change    func(*document.Line)
		wantLine  int
		wantField string
	}{
		{name: "number", change: func(line *document.Line) { line.Number = 0 }, wantLine: -1, wantField: "number"},
		{name: "description", change: func(line *document.Line) { line.Description = " " }, wantLine: 0, wantField: "description"},
		{name: "quantity", change: func(line *document.Line) { line.Quantity = money.Decimal{} }, wantLine: 0, wantField: "quantity"},
		{name: "unit", change: func(line *document.Line) { line.Unit = "" }, wantLine: 0, wantField: "unit"},
		{name: "VAT treatment", change: func(line *document.Line) { line.VATTreatment = "" }, wantLine: 0, wantField: "vat_treatment"},
		{name: "unit price presence", change: func(line *document.Line) { line.UnitPrice = 0; line.UnitPriceSet = false }, wantLine: 0, wantField: "unit_price"},
		{name: "VAT rate presence", change: func(line *document.Line) { line.VATRate = 0; line.VATRateSet = false }, wantLine: 0, wantField: "vat_rate"},
		{name: "negative discount", change: func(line *document.Line) { line.Discount = money.THB(-1) }, wantLine: 0, wantField: "discount"},
		{name: "discount above subtotal", change: func(line *document.Line) { line.Discount = money.THB(100001) }, wantLine: 0, wantField: "discount"},
		{name: "non VAT rate", change: func(line *document.Line) { line.VATTreatment = tax.VATNone }, wantLine: 0, wantField: "vat_rate"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			line := commercialLine(t)
			test.change(&line)
			_, err := line.Calculate()
			assertValidationError(t, err, test.wantLine, test.wantField)
		})
	}
}

func TestCalculateTotalsValidationErrorIdentity(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		lines           func(*testing.T) []document.Line
		withholdingRate tax.Rate
		wantLine        int
		wantField       string
	}{
		{
			name: "consecutive numbers",
			lines: func(t *testing.T) []document.Line {
				first := commercialLine(t)
				second := commercialLine(t)
				second.Number = 3
				return []document.Line{first, second}
			},
			wantLine: 1, wantField: "number",
		},
		{
			name: "partial line field",
			lines: func(t *testing.T) []document.Line {
				line := commercialLine(t)
				line.Quantity = decimal(t, "-1")
				return []document.Line{line}
			},
			wantLine: 0, wantField: "quantity",
		},
		{
			name: "withholding rate",
			lines: func(t *testing.T) []document.Line {
				return []document.Line{commercialLine(t)}
			},
			withholdingRate: tax.Rate(10001),
			wantLine:        -1, wantField: "withholding_rate",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := document.CalculateTotals(test.lines(t), test.withholdingRate)
			assertValidationError(t, err, test.wantLine, test.wantField)
		})
	}
}

func commercialLine(t *testing.T) document.Line {
	t.Helper()
	return document.Line{
		Number: 1, Description: "Software subscription", Quantity: decimal(t, "2"), Unit: "month",
		UnitPrice: money.THB(50000), VATTreatment: tax.VATExcluded, VATRate: tax.MustRate("7"),
	}
}

func decimal(t *testing.T, value string) money.Decimal {
	t.Helper()
	result, err := money.ParseDecimal(value)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func assertValidationError(t *testing.T, err error, line int, field string) {
	t.Helper()
	if !errors.Is(err, document.ErrInvalid) {
		t.Fatalf("error = %v, want invalid document", err)
	}
	var validation *document.ValidationError
	if !errors.As(err, &validation) {
		t.Fatalf("error = %T %v, want ValidationError", err, err)
	}
	if validation.Line != line || validation.Field != field {
		t.Fatalf("validation = line %d field %q, want line %d field %q", validation.Line, validation.Field, line, field)
	}
}
