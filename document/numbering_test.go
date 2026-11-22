package document

import (
	"errors"
	"testing"
)

func TestNumberingPolicyMetadataAndValidationFields(t *testing.T) {
	policy := DefaultNumberingPolicy("company-a", TypePurchaseOrder)
	again := DefaultNumberingPolicy("company-a", TypePurchaseOrder)
	if policy.ID == "" || policy.ID != again.ID || policy.CreatedAt.IsZero() || !policy.UpdatedAt.Equal(policy.CreatedAt) {
		t.Fatalf("default metadata = %+v", policy)
	}
	for _, test := range []struct {
		name, field string
		change      func(*NumberingPolicy)
	}{
		{"company", "company_id", func(p *NumberingPolicy) { p.CompanyID = "" }},
		{"document type", "document_type", func(p *NumberingPolicy) { p.DocumentType = "" }},
		{"prefix", "prefix", func(p *NumberingPolicy) { p.Prefix = "" }},
		{"period", "period_rule", func(p *NumberingPolicy) { p.PeriodRule = "daily" }},
		{"next value", "next_value", func(p *NumberingPolicy) { p.NextValue = 0 }},
		{"format", "format", func(p *NumberingPolicy) { p.Format = "opaque" }},
		{"format version", "format_version", func(p *NumberingPolicy) { p.FormatVersion = 2 }},
	} {
		t.Run(test.name, func(t *testing.T) {
			invalid := policy
			test.change(&invalid)
			err := invalid.Validate()
			var validation *ValidationError
			if !errors.Is(err, ErrInvalid) || !errors.As(err, &validation) || validation.Field != test.field || validation.Line != -1 || validation.Cause == nil {
				t.Fatalf("validation error = %v", err)
			}
		})
	}
}
