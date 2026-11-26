package document

import (
	"crypto/sha256"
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
	ID            string
	CompanyID     string
	DocumentType  Type
	Prefix        string
	PeriodRule    NumberingPeriodRule
	NextValue     uint64
	Format        string
	FormatVersion uint64
	Version       uint64
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

func DefaultNumberingPolicy(companyID string, documentType Type) NumberingPolicy {
	identity := sha256.Sum256([]byte(companyID + "\x00" + string(documentType)))
	now := time.Now().UTC()
	prefix := "PO"
	if documentType == TypeQuotation {
		prefix = "QT"
	} else if documentType == TypeInvoice {
		prefix = "INV"
	} else if documentType == TypeTaxInvoice {
		prefix = "TIV"
	} else if documentType == TypeReceipt {
		prefix = "RC"
	} else if documentType == TypeCreditNote {
		prefix = "CN"
	} else if documentType == TypeDebitNote {
		prefix = "DN"
	}
	return NumberingPolicy{
		ID: fmt.Sprintf("num_%x", identity[:16]), CompanyID: companyID, DocumentType: documentType,
		Prefix: prefix, PeriodRule: NumberingPeriodMonthly, NextValue: 1,
		Format: NumberingFormatPrefixPeriodSequence, FormatVersion: NumberingFormatVersion1, Version: 1,
		CreatedAt: now, UpdatedAt: now,
	}
}

func (p NumberingPolicy) Validate() error {
	invalid := func(field, format string, args ...any) error {
		return NewValidationError(-1, field, fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...)))
	}
	if strings.TrimSpace(p.CompanyID) == "" {
		return invalid("company_id", "numbering company is required")
	}
	if strings.TrimSpace(string(p.DocumentType)) == "" {
		return invalid("document_type", "numbering document type is required")
	}
	if strings.TrimSpace(p.Prefix) == "" {
		return invalid("prefix", "numbering prefix is required")
	}
	if p.PeriodRule != NumberingPeriodMonthly && p.PeriodRule != NumberingPeriodYearly {
		return invalid("period_rule", "unsupported numbering period %q", p.PeriodRule)
	}
	if p.NextValue == 0 {
		return invalid("next_value", "numbering next value must be positive")
	}
	if p.Format != NumberingFormatPrefixPeriodSequence {
		return invalid("format", "unsupported numbering format %q", p.Format)
	}
	formatVersion := p.FormatVersion
	if formatVersion == 0 && p.Version == NumberingFormatVersion1 {
		formatVersion = NumberingFormatVersion1
	}
	if formatVersion != NumberingFormatVersion1 {
		return invalid("format_version", "unsupported numbering format version %d", formatVersion)
	}
	if p.Version == 0 {
		return invalid("version", "numbering policy version must be positive")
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
