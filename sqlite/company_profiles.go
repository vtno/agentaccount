package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"agentaccount/accounting"
	"agentaccount/document"
	"agentaccount/party"
)

func (s *Store) CompanyProfile(ctx context.Context, companyID string) (party.CompanyProfile, error) {
	var profile party.CompanyProfile
	err := s.db.QueryRowContext(ctx, `SELECT company_id, legal_name, address, tax_id, branch, output_language,
		include_signature, include_stamp FROM company_profiles WHERE company_id = ?`, companyID).Scan(
		&profile.CompanyID, &profile.LegalName, &profile.Address, &profile.TaxID, &profile.Branch,
		&profile.OutputLanguage, &profile.IncludeSignature, &profile.IncludeStamp)
	if errors.Is(err, sql.ErrNoRows) {
		return party.CompanyProfile{}, accounting.ErrNotFound
	}
	if err != nil {
		return party.CompanyProfile{}, fmt.Errorf("read company profile: %w", err)
	}
	return profile, nil
}

func (s *Store) CreateCompanyProfile(ctx context.Context, profile party.CompanyProfile) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO company_profiles (
		company_id, legal_name, address, tax_id, branch, output_language, include_signature, include_stamp
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, profile.CompanyID, profile.LegalName, profile.Address, profile.TaxID,
		profile.Branch, profile.OutputLanguage, profile.IncludeSignature, profile.IncludeStamp); err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return accounting.ErrConflict
		}
		return err
	}
	if err := saveNumberingPolicyTx(ctx, tx, document.DefaultNumberingPolicy(profile.CompanyID, document.TypePurchaseOrder)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SaveNumberingPolicy(ctx context.Context, policy document.NumberingPolicy) error {
	if err := policy.Validate(); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := saveNumberingPolicyTx(ctx, tx, policy); err != nil {
		return err
	}
	return tx.Commit()
}

func saveNumberingPolicyTx(ctx context.Context, tx *sql.Tx, policy document.NumberingPolicy) error {
	if err := policy.Validate(); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO numbering_policies (
		company_id, document_type, prefix, period_rule, next_value, format, version
	) VALUES (?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(company_id, document_type) DO UPDATE SET
		prefix = excluded.prefix, period_rule = excluded.period_rule, next_value = excluded.next_value,
		format = excluded.format, version = excluded.version`,
		policy.CompanyID, policy.DocumentType, policy.Prefix, policy.PeriodRule, policy.NextValue, policy.Format, policy.Version)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE numbering_sequences SET next_value = MAX(next_value, ?)
		WHERE company_id = ? AND document_type = ?`, policy.NextValue, policy.CompanyID, policy.DocumentType)
	return err
}

func readNumberingPolicy(ctx context.Context, q querier, companyID string, documentType document.Type) (document.NumberingPolicy, error) {
	var policy document.NumberingPolicy
	err := q.QueryRowContext(ctx, `SELECT company_id, document_type, prefix, period_rule, next_value, format, version
		FROM numbering_policies WHERE company_id = ? AND document_type = ?`, companyID, documentType).Scan(
		&policy.CompanyID, &policy.DocumentType, &policy.Prefix, &policy.PeriodRule, &policy.NextValue, &policy.Format, &policy.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return document.NumberingPolicy{}, accounting.ErrNotFound
	}
	if err != nil {
		return document.NumberingPolicy{}, fmt.Errorf("read numbering policy: %w", err)
	}
	return policy, policy.Validate()
}
