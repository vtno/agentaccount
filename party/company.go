package party

import (
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"strings"
	"time"
)

const (
	CompanyCurrencyTHB     = "THB"
	CompanyTimeZoneBangkok = "Asia/Bangkok"
)

var (
	ErrInvalid    = errors.New("invalid company profile")
	ErrPermission = errors.New("permission denied")
	ErrConflict   = errors.New("concurrent modification conflict")
)

type ValidationError struct {
	Field string
	Cause error
}

func NewValidationError(field string, cause error) *ValidationError {
	return &ValidationError{Field: field, Cause: cause}
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("%s: %v", e.Field, e.Cause)
}

func (e *ValidationError) Unwrap() []error {
	return []error{ErrInvalid, e.Cause}
}

type CompanyProfile struct {
	CompanyID        string
	LegalName        string
	Address          string
	TaxID            string
	Branch           string
	OutputLanguage   string
	Currency         string
	TimeZone         string
	ContactEmail     string
	Website          string
	IncludeSignature bool
	IncludeStamp     bool
	LogoAssetID      string
	SignatureAssetID string
	StampAssetID     string
	CreatedAt        time.Time
	UpdatedAt        time.Time
	Version          uint64
}

func (p CompanyProfile) Normalize() CompanyProfile {
	p.CompanyID = strings.TrimSpace(p.CompanyID)
	p.LegalName = strings.TrimSpace(p.LegalName)
	p.Address = strings.TrimSpace(p.Address)
	p.TaxID = strings.TrimSpace(p.TaxID)
	p.Branch = strings.TrimSpace(p.Branch)
	p.OutputLanguage = strings.TrimSpace(p.OutputLanguage)
	p.Currency = strings.TrimSpace(p.Currency)
	p.TimeZone = strings.TrimSpace(p.TimeZone)
	p.ContactEmail = strings.TrimSpace(p.ContactEmail)
	p.Website = strings.TrimSpace(p.Website)
	return p
}

func (p CompanyProfile) WithDefaults() CompanyProfile {
	p = p.Normalize()
	if p.Currency == "" {
		p.Currency = CompanyCurrencyTHB
	}
	if p.TimeZone == "" {
		p.TimeZone = CompanyTimeZoneBangkok
	}
	if p.Version == 0 {
		p.Version = 1
	}
	return p
}

func (p CompanyProfile) Validate() error {
	p = p.Normalize()
	invalid := func(field, format string, args ...any) error {
		return NewValidationError(field, fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...)))
	}
	for _, required := range []struct {
		field string
		value string
	}{
		{"company_id", p.CompanyID}, {"legal_name", p.LegalName}, {"address", p.Address},
		{"tax_id", p.TaxID}, {"branch", p.Branch},
	} {
		if required.value == "" {
			return invalid(required.field, "%s is required", required.field)
		}
	}
	if p.OutputLanguage != "en" && p.OutputLanguage != "th" {
		return invalid("output_language", "output_language must be en or th")
	}
	if p.Currency != CompanyCurrencyTHB {
		return invalid("currency", "currency must be THB")
	}
	if p.TimeZone != CompanyTimeZoneBangkok {
		return invalid("time_zone", "time_zone must be Asia/Bangkok")
	}
	if p.Version == 0 {
		return invalid("version", "version must be positive")
	}
	if p.ContactEmail != "" {
		address, err := mail.ParseAddress(p.ContactEmail)
		if err != nil || address.Address != p.ContactEmail || !strings.Contains(address.Address, "@") {
			return invalid("contact_email", "contact_email is invalid")
		}
	}
	if p.Website != "" {
		website, err := url.ParseRequestURI(p.Website)
		if err != nil || (website.Scheme != "http" && website.Scheme != "https") || website.Host == "" || website.User != nil {
			return invalid("website", "website must be an absolute HTTP or HTTPS URL")
		}
	}
	return nil
}

func (p CompanyProfile) Update(actor Actor, expectedVersion uint64, now time.Time) (CompanyProfile, error) {
	if !actor.Authenticated() || actor.Role != RoleOwner {
		return CompanyProfile{}, ErrPermission
	}
	if expectedVersion == 0 || p.Version != expectedVersion {
		return CompanyProfile{}, ErrConflict
	}
	updated := p.Normalize()
	updated.CompanyID = actor.CompanyID
	updated.Version = expectedVersion + 1
	updated.UpdatedAt = now.UTC()
	if err := updated.Validate(); err != nil {
		return CompanyProfile{}, err
	}
	return updated, nil
}
