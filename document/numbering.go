package document

import (
	"fmt"
	"strings"
	"time"
)

type NumberingPeriodRule string

const (
	NumberingPeriodMonthly NumberingPeriodRule = "monthly"
	NumberingPeriodYearly  NumberingPeriodRule = "yearly"
)

const (
	NumberingFormatPrefixPeriodSequence        = "prefix-period-sequence"
	NumberingFormatVersion1             uint64 = 1
)

type NumberingPolicy struct {
	CompanyID     string
	DocumentType  Type
	Prefix        string
	PeriodRule    NumberingPeriodRule
	NextValue     uint64
	Format        string
	FormatVersion uint64
	Version       uint64
}

func DefaultNumberingPolicy(companyID string, documentType Type) NumberingPolicy {
	return NumberingPolicy{
		CompanyID: companyID, DocumentType: documentType, Prefix: "PO", PeriodRule: NumberingPeriodMonthly,
		NextValue: 1, Format: NumberingFormatPrefixPeriodSequence, FormatVersion: NumberingFormatVersion1, Version: 1,
	}
}

func (p NumberingPolicy) Validate() error {
	if strings.TrimSpace(p.CompanyID) == "" || strings.TrimSpace(string(p.DocumentType)) == "" {
		return fmt.Errorf("%w: numbering company and document type are required", ErrInvalid)
	}
	if strings.TrimSpace(p.Prefix) == "" {
		return fmt.Errorf("%w: numbering prefix is required", ErrInvalid)
	}
	if p.NextValue == 0 {
		return fmt.Errorf("%w: numbering next value must be positive", ErrInvalid)
	}
	formatVersion := p.FormatVersion
	if formatVersion == 0 && p.Version == NumberingFormatVersion1 {
		formatVersion = NumberingFormatVersion1
	}
	if p.Format != NumberingFormatPrefixPeriodSequence || formatVersion != NumberingFormatVersion1 {
		return fmt.Errorf("%w: unsupported numbering format %q version %d", ErrInvalid, p.Format, formatVersion)
	}
	if p.Version == 0 {
		return fmt.Errorf("%w: numbering policy version must be positive", ErrInvalid)
	}
	if p.PeriodRule != NumberingPeriodMonthly && p.PeriodRule != NumberingPeriodYearly {
		return fmt.Errorf("%w: unsupported numbering period %q", ErrInvalid, p.PeriodRule)
	}
	return nil
}

func (p NumberingPolicy) Period(on time.Time) (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	return p.period(on), nil
}

func (p NumberingPolicy) Number(on time.Time, value uint64) (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	if value == 0 {
		return "", fmt.Errorf("%w: document sequence must be positive", ErrInvalid)
	}
	return fmt.Sprintf("%s-%s-%04d", strings.TrimSpace(p.Prefix), p.period(on), value), nil
}

func (p NumberingPolicy) period(on time.Time) string {
	if p.PeriodRule == NumberingPeriodYearly {
		return on.Format("2006")
	}
	return on.Format("200601")
}
