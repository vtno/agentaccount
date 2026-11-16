package document

import (
	"strings"

	"agentaccount/money"
	"agentaccount/tax"
)

type Line struct {
	Number       int
	Description  string
	CategoryCode string
	CategoryName string
	Quantity     money.Decimal
	Unit         string
	UnitPrice    money.Money
	UnitPriceSet bool
	Discount     money.Money
	VATTreatment tax.VATTreatment
	VATRate      tax.Rate
	VATRateSet   bool
}

type LineTotals struct {
	Subtotal money.Money
	Discount money.Money
	Base     money.Money
	VAT      money.Money
	Gross    money.Money
}

type Totals struct {
	Subtotal    money.Money
	Discount    money.Money
	TaxableBase money.Money
	VAT         money.Money
	Gross       money.Money
	Withholding money.Money
	Net         money.Money
}

func (l Line) Complete() bool {
	return l.Number > 0 && strings.TrimSpace(l.Description) != "" && l.Quantity.Sign() > 0 &&
		strings.TrimSpace(l.Unit) != "" && l.VATTreatment.Valid() &&
		(l.UnitPriceSet || l.UnitPrice != 0) && (l.VATRateSet || l.VATRate != 0)
}

func (l Line) Calculate() (LineTotals, error) {
	if err := l.Validate(); err != nil {
		return LineTotals{}, err
	}
	subtotal, err := l.UnitPrice.Mul(l.Quantity)
	if err != nil {
		return LineTotals{}, err
	}
	amount, err := subtotal.Sub(l.Discount)
	if err != nil {
		return LineTotals{}, err
	}
	vat, err := tax.CalculateVAT(amount, l.VATTreatment, l.VATRate)
	if err != nil {
		return LineTotals{}, NewValidationError(l.Number-1, "vat_rate", err)
	}
	return LineTotals{Subtotal: subtotal, Discount: l.Discount, Base: vat.Base, VAT: vat.Tax, Gross: vat.Gross}, nil
}

func (l Line) ValidatePartial() error {
	index := l.Number - 1
	switch {
	case l.Number < 1:
		return lineValidationError(index, "number", "line number must be positive")
	case l.Quantity.Sign() < 0:
		return lineValidationError(index, "quantity", "quantity must not be negative")
	case l.UnitPrice < 0:
		return lineValidationError(index, "unit_price", "unit price must not be negative")
	case l.Discount < 0:
		return lineValidationError(index, "discount", "discount must not be negative")
	case l.VATTreatment != "" && !l.VATTreatment.Valid():
		return lineValidationError(index, "vat_treatment", "VAT treatment is invalid")
	case l.VATRate < 0 || l.VATRate > 10000:
		return lineValidationError(index, "vat_rate", "VAT rate must be between 0%% and 100%%")
	default:
		return nil
	}
}

func (l Line) Validate() error {
	index := l.Number - 1
	switch {
	case l.Number < 1:
		return lineValidationError(index, "number", "line number is required")
	case strings.TrimSpace(l.Description) == "":
		return lineValidationError(index, "description", "description is required")
	case l.Quantity.Sign() <= 0:
		return lineValidationError(index, "quantity", "quantity must be greater than zero")
	case strings.TrimSpace(l.Unit) == "":
		return lineValidationError(index, "unit", "unit is required")
	case !l.VATTreatment.Valid():
		return lineValidationError(index, "vat_treatment", "VAT treatment is required")
	case !l.UnitPriceSet && l.UnitPrice == 0:
		return lineValidationError(index, "unit_price", "unit price must be explicitly provided, including when zero")
	case !l.VATRateSet && l.VATRate == 0:
		return lineValidationError(index, "vat_rate", "VAT rate must be explicitly provided, including when zero")
	}
	if err := l.ValidatePartial(); err != nil {
		return err
	}
	subtotal, err := l.UnitPrice.Mul(l.Quantity)
	if err != nil {
		return NewValidationError(index, "unit_price", err)
	}
	if l.Discount > subtotal {
		return lineValidationError(index, "discount", "discount exceeds subtotal")
	}
	return nil
}

func CalculateTotals(lines []Line, withholdingRate tax.Rate) (Totals, error) {
	lineTotals := make([]LineTotals, 0, len(lines))
	for i, line := range lines {
		if line.Number != i+1 {
			return Totals{}, lineValidationError(i, "number", "line numbers must be consecutive from 1")
		}
		if err := line.ValidatePartial(); err != nil {
			return Totals{}, err
		}
		if !line.Complete() {
			continue
		}
		totals, err := line.Calculate()
		if err != nil {
			return Totals{}, err
		}
		lineTotals = append(lineTotals, totals)
	}
	return SumLineTotals(lineTotals, withholdingRate)
}

func SumLineTotals(lines []LineTotals, withholdingRate tax.Rate) (Totals, error) {
	var result Totals
	for _, lineTotals := range lines {
		values := []struct {
			destination *money.Money
			value       money.Money
		}{
			{&result.Subtotal, lineTotals.Subtotal}, {&result.Discount, lineTotals.Discount},
			{&result.TaxableBase, lineTotals.Base}, {&result.VAT, lineTotals.VAT}, {&result.Gross, lineTotals.Gross},
		}
		for _, value := range values {
			sum, err := value.destination.Add(value.value)
			if err != nil {
				return Totals{}, err
			}
			*value.destination = sum
		}
	}
	withholding, err := tax.Withholding(result.TaxableBase, withholdingRate)
	if err != nil {
		return Totals{}, NewValidationError(-1, "withholding_rate", err)
	}
	net, err := result.Gross.Sub(withholding)
	if err != nil {
		return Totals{}, err
	}
	result.Withholding = withholding
	result.Net = net
	return result, nil
}

func CalculateLineTotals(lines []Line) ([]LineTotals, error) {
	result := make([]LineTotals, len(lines))
	for i, line := range lines {
		if !line.Complete() {
			continue
		}
		totals, err := line.Calculate()
		if err != nil {
			return nil, err
		}
		result[i] = totals
	}
	return result, nil
}
