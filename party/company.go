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
	for field, value := range map[string]string{
		"company_id": p.CompanyID, "legal_name": p.LegalName, "address": p.Address,
		"tax_id": p.TaxID, "branch": p.Branch,
	} {
		if value == "" {
			return fmt.Errorf("%w: %s is required", ErrInvalid, field)
		}
	}
	if p.OutputLanguage != "en" && p.OutputLanguage != "th" {
		return fmt.Errorf("%w: output_language must be en or th", ErrInvalid)
	}
	if p.Currency != CompanyCurrencyTHB {
		return fmt.Errorf("%w: currency must be THB", ErrInvalid)
	}
	if p.TimeZone != CompanyTimeZoneBangkok {
		return fmt.Errorf("%w: time_zone must be Asia/Bangkok", ErrInvalid)
	}
	if p.Version == 0 {
		return fmt.Errorf("%w: version must be positive", ErrInvalid)
	}
	if p.ContactEmail != "" {
		address, err := mail.ParseAddress(p.ContactEmail)
		if err != nil || address.Address != p.ContactEmail || !strings.Contains(address.Address, "@") {
			return fmt.Errorf("%w: contact_email is invalid", ErrInvalid)
		}
	}
	if p.Website != "" {
		website, err := url.ParseRequestURI(p.Website)
		if err != nil || (website.Scheme != "http" && website.Scheme != "https") || website.Host == "" || website.User != nil {
			return fmt.Errorf("%w: website must be an absolute HTTP or HTTPS URL", ErrInvalid)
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
