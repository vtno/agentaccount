package money

import (
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

var ErrInvalid = errors.New("invalid monetary value")

// Money is an exact THB amount in satang.
type Money int64

func THB(satang int64) Money { return Money(satang) }

func (m Money) Satang() int64 { return int64(m) }

func (m Money) String() string {
	satang := int64(m)
	baht := satang / 100
	fraction := satang % 100
	if fraction < 0 {
		fraction = -fraction
	}
	if baht == 0 && satang < 0 {
		return fmt.Sprintf("-0.%02d", fraction)
	}
	return fmt.Sprintf("%d.%02d", baht, fraction)
}

func Parse(value string) (Money, error) {
	d, err := ParseDecimal(value)
	if err != nil || d.scale > 2 {
		return 0, fmt.Errorf("%w: %q must have at most two decimal places", ErrInvalid, value)
	}
	scaled, err := d.rescale(2)
	if err != nil {
		return 0, err
	}
	return Money(scaled.coefficient), nil
}

func (m Money) Add(other Money) (Money, error) {
	return checkedMoney(new(big.Int).Add(big.NewInt(int64(m)), big.NewInt(int64(other))))
}

func (m Money) Sub(other Money) (Money, error) {
	return checkedMoney(new(big.Int).Sub(big.NewInt(int64(m)), big.NewInt(int64(other))))
}

func (m Money) Mul(quantity Decimal) (Money, error) {
	value := new(big.Rat).SetInt64(int64(m))
	value.Mul(value, quantity.rat())
	return roundRat(value)
}

func checkedMoney(value *big.Int) (Money, error) {
	if !value.IsInt64() {
		return 0, fmt.Errorf("%w: amount overflows satang", ErrInvalid)
	}
	return Money(value.Int64()), nil
}

func roundRat(value *big.Rat) (Money, error) {
	numerator := new(big.Int).Set(value.Num())
	denominator := value.Denom()
	quotient, remainder := new(big.Int), new(big.Int)
	quotient.QuoRem(numerator, denominator, remainder)
	if remainder.Sign() != 0 {
		twiceRemainder := new(big.Int).Lsh(new(big.Int).Abs(remainder), 1)
		if twiceRemainder.Cmp(denominator) >= 0 {
			if numerator.Sign() < 0 {
				quotient.Sub(quotient, big.NewInt(1))
			} else {
				quotient.Add(quotient, big.NewInt(1))
			}
		}
	}
	return checkedMoney(quotient)
}

// Decimal is an exact base-10 value with at most six fractional digits.
type Decimal struct {
	coefficient int64
	scale       uint32
}

func ParseDecimal(value string) (Decimal, error) {
	original := value
	value = strings.TrimSpace(value)
	if value == "" || strings.ContainsAny(value, "eE") {
		return Decimal{}, fmt.Errorf("%w: invalid decimal %q", ErrInvalid, original)
	}
	sign := int64(1)
	if value[0] == '-' || value[0] == '+' {
		if value[0] == '-' {
			sign = -1
		}
		value = value[1:]
	}
	if value == "" || strings.Count(value, ".") > 1 {
		return Decimal{}, fmt.Errorf("%w: invalid decimal %q", ErrInvalid, original)
	}
	parts := strings.Split(value, ".")
	if parts[0] == "" {
		parts[0] = "0"
	}
	fraction := ""
	if len(parts) == 2 {
		fraction = parts[1]
	}
	if len(fraction) > 6 || parts[0] == "" || !digits(parts[0]) || (len(parts) == 2 && (fraction == "" || !digits(fraction))) {
		return Decimal{}, fmt.Errorf("%w: invalid decimal %q", ErrInvalid, original)
	}
	digitsOnly := strings.TrimLeft(parts[0]+fraction, "0")
	if digitsOnly == "" {
		digitsOnly = "0"
	}
	coefficient, err := strconv.ParseInt(digitsOnly, 10, 64)
	if err != nil {
		return Decimal{}, fmt.Errorf("%w: decimal overflows int64", ErrInvalid)
	}
	return Decimal{coefficient: sign * coefficient, scale: uint32(len(fraction))}, nil
}

func digits(value string) bool {
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (d Decimal) String() string {
	if d.scale == 0 {
		return strconv.FormatInt(d.coefficient, 10)
	}
	sign := ""
	coefficient := int64(d.coefficient)
	if coefficient < 0 {
		sign = "-"
		coefficient = -coefficient
	}
	text := strconv.FormatInt(coefficient, 10)
	for len(text) <= int(d.scale) {
		text = "0" + text
	}
	split := len(text) - int(d.scale)
	return sign + text[:split] + "." + text[split:]
}

func (d Decimal) Sign() int {
	switch {
	case d.coefficient < 0:
		return -1
	case d.coefficient > 0:
		return 1
	default:
		return 0
	}
}

func (d Decimal) rat() *big.Rat {
	denominator := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(d.scale)), nil)
	return new(big.Rat).SetFrac(big.NewInt(d.coefficient), denominator)
}

func (d Decimal) rescale(scale uint32) (Decimal, error) {
	value := d.rat()
	multiplier := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(scale)), nil)
	value.Mul(value, new(big.Rat).SetInt(multiplier))
	if !value.IsInt() {
		return Decimal{}, fmt.Errorf("%w: decimal precision exceeds scale %d", ErrInvalid, scale)
	}
	coefficient := value.Num()
	if !coefficient.IsInt64() {
		return Decimal{}, fmt.Errorf("%w: decimal overflows int64", ErrInvalid)
	}
	return Decimal{coefficient: coefficient.Int64(), scale: scale}, nil
}
