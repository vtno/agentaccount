package tax

import (
	"errors"
	"fmt"
	"math/big"
	"strings"

	"agentaccount/money"
)

var ErrInvalid = errors.New("invalid tax input")

const RoundingPolicyTHBHalfUpV1 = "THB-half-up-v1"

type VATTreatment string

const (
	VATNone     VATTreatment = "none"
	VATExcluded VATTreatment = "excluded"
	VATIncluded VATTreatment = "included"
)

func (t VATTreatment) Valid() bool {
	return t == VATNone || t == VATExcluded || t == VATIncluded
}

// Rate stores a percentage as basis points: 7% is 700.
type Rate int64

func BasisPoints(value int64) (Rate, error) {
	if value < 0 || value > 10000 {
		return 0, fmt.Errorf("%w: rate must be between 0%% and 100%%", ErrInvalid)
	}
	return Rate(value), nil
}

func ParseRate(percent string) (Rate, error) {
	value := strings.TrimSpace(percent)
	unsigned := strings.TrimPrefix(strings.TrimPrefix(value, "+"), "-")
	if unsigned == "" || strings.HasSuffix(unsigned, ".") {
		return 0, fmt.Errorf("%w: invalid rate %q", ErrInvalid, percent)
	}
	dot := false
	for _, character := range unsigned {
		if character == '.' && !dot {
			dot = true
			continue
		}
		if character < '0' || character > '9' {
			return 0, fmt.Errorf("%w: invalid rate %q", ErrInvalid, percent)
		}
	}
	rat, ok := new(big.Rat).SetString(value)
	if !ok {
		return 0, fmt.Errorf("%w: invalid rate %q", ErrInvalid, percent)
	}
	rat.Mul(rat, big.NewRat(100, 1))
	if !rat.IsInt() || !rat.Num().IsInt64() {
		return 0, fmt.Errorf("%w: rate supports at most two decimal places", ErrInvalid)
	}
	return BasisPoints(rat.Num().Int64())
}

func (r Rate) BasisPoints() int64 { return int64(r) }

func (r Rate) String() string {
	value := new(big.Rat).SetFrac64(int64(r), 100)
	return value.FloatString(2)
}

type VAT struct {
	Base  money.Money
	Tax   money.Money
	Gross money.Money
}

func CalculateVAT(amount money.Money, treatment VATTreatment, rate Rate) (VAT, error) {
	if amount < 0 || !treatment.Valid() || rate < 0 || rate > 10000 {
		return VAT{}, fmt.Errorf("%w: negative amount, invalid treatment, or invalid rate", ErrInvalid)
	}
	if treatment == VATNone {
		if rate != 0 {
			return VAT{}, fmt.Errorf("%w: non-VAT lines must have a zero rate", ErrInvalid)
		}
		return VAT{Base: amount, Gross: amount}, nil
	}
	if treatment == VATExcluded {
		taxAmount, err := percentage(amount, rate)
		if err != nil {
			return VAT{}, err
		}
		gross, err := amount.Add(taxAmount)
		return VAT{Base: amount, Tax: taxAmount, Gross: gross}, err
	}
	denominator := int64(10000 + rate)
	value := new(big.Rat).SetInt64(amount.Satang())
	value.Mul(value, big.NewRat(10000, denominator))
	base, err := round(value)
	if err != nil {
		return VAT{}, err
	}
	taxAmount, err := amount.Sub(base)
	return VAT{Base: base, Tax: taxAmount, Gross: amount}, err
}

func Withholding(base money.Money, rate Rate) (money.Money, error) {
	return percentage(base, rate)
}

func percentage(amount money.Money, rate Rate) (money.Money, error) {
	if amount < 0 || rate < 0 || rate > 10000 {
		return 0, fmt.Errorf("%w: amount and rate must be in range", ErrInvalid)
	}
	value := new(big.Rat).SetInt64(amount.Satang())
	value.Mul(value, big.NewRat(int64(rate), 10000))
	return round(value)
}

func round(value *big.Rat) (money.Money, error) {
	numerator := value.Num()
	denominator := value.Denom()
	quotient, remainder := new(big.Int), new(big.Int)
	quotient.QuoRem(numerator, denominator, remainder)
	if new(big.Int).Lsh(new(big.Int).Abs(remainder), 1).Cmp(denominator) >= 0 {
		quotient.Add(quotient, big.NewInt(1))
	}
	if !quotient.IsInt64() {
		return 0, fmt.Errorf("%w: result overflows satang", ErrInvalid)
	}
	return money.THB(quotient.Int64()), nil
}

func MustRate(percent string) Rate {
	rate, err := ParseRate(percent)
	if err != nil {
		panic(err)
	}
	return rate
}
