package party

import (
	"errors"
	"testing"
	"time"
)

func validCompanyProfile() CompanyProfile {
	return CompanyProfile{
		CompanyID: "company-a", LegalName: "Fictional Co.", Address: "1 Fictional Road", TaxID: "0105551111111",
		Branch: "00000", OutputLanguage: "en", Currency: CompanyCurrencyTHB, TimeZone: CompanyTimeZoneBangkok, Version: 1,
	}
}

func TestCompanyProfileDefaultsAndValidation(t *testing.T) {
	profile := validCompanyProfile()
	profile.Currency, profile.TimeZone, profile.Version = "", "", 0
	profile.ContactEmail, profile.Website = "  owner@example.test  ", "  https://example.test/company  "
	profile = profile.WithDefaults()
	if profile.Currency != CompanyCurrencyTHB || profile.TimeZone != CompanyTimeZoneBangkok || profile.Version != 1 {
		t.Fatalf("defaults = %+v", profile)
	}
	if profile.ContactEmail != "owner@example.test" || profile.Website != "https://example.test/company" {
		t.Fatalf("trimmed contact fields = %+v", profile)
	}
	for _, test := range []struct {
		name, field string
		change      func(*CompanyProfile)
	}{
		{name: "legal name", field: "legal_name", change: func(p *CompanyProfile) { p.LegalName = " " }},
		{name: "address", field: "address", change: func(p *CompanyProfile) { p.Address = "" }},
		{name: "tax ID", field: "tax_id", change: func(p *CompanyProfile) { p.TaxID = "" }},
		{name: "branch", field: "branch", change: func(p *CompanyProfile) { p.Branch = "" }},
		{name: "language", field: "output_language", change: func(p *CompanyProfile) { p.OutputLanguage = "fr" }},
		{name: "currency", field: "currency", change: func(p *CompanyProfile) { p.Currency = "USD" }},
		{name: "time zone", field: "time_zone", change: func(p *CompanyProfile) { p.TimeZone = "UTC" }},
		{name: "email", field: "contact_email", change: func(p *CompanyProfile) { p.ContactEmail = "not-an-email" }},
		{name: "website", field: "website", change: func(p *CompanyProfile) { p.Website = "javascript:alert(1)" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			invalid := profile
			test.change(&invalid)
			err := invalid.Validate()
			var validation *ValidationError
			if !errors.Is(err, ErrInvalid) || !errors.As(err, &validation) || validation.Field != test.field || validation.Cause == nil {
				t.Fatalf("validation error = %v", err)
			}
		})
	}
}

func TestCompanyProfileUpdateOwnerAndVersion(t *testing.T) {
	profile := validCompanyProfile()
	now := time.Date(2026, 11, 22, 8, 0, 0, 0, time.UTC)
	profile.CompanyID = "untrusted-company"
	updated, err := profile.Update(Actor{UserID: "owner", CompanyID: "company-a", Role: RoleOwner}, 1, now)
	if err != nil || updated.CompanyID != "company-a" || updated.Version != 2 || !updated.UpdatedAt.Equal(now) {
		t.Fatalf("updated profile = %+v, %v", updated, err)
	}
	if _, err := profile.Update(Actor{UserID: "member", CompanyID: "company-a", Role: RolePreparer}, 1, now); !errors.Is(err, ErrPermission) {
		t.Fatalf("member update = %v", err)
	}
	if _, err := profile.Update(Actor{UserID: "owner", CompanyID: "company-a", Role: RoleOwner}, 2, now); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale update = %v", err)
	}
}
