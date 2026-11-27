package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"agentaccount/accounting"
	"agentaccount/document"
	"agentaccount/party"
)

func (s *Store) CompanyProfile(ctx context.Context, companyID string) (party.CompanyProfile, error) {
	return readCompanyProfile(ctx, s.db, companyID)
}

func readCompanyProfile(ctx context.Context, q querier, companyID string) (party.CompanyProfile, error) {
	var profile party.CompanyProfile
	var createdAt, updatedAt string
	err := q.QueryRowContext(ctx, `SELECT company_id, legal_name, address, tax_id, branch, output_language,
		currency, time_zone, contact_email, website, include_signature, include_stamp, version, created_at, updated_at
		FROM company_profiles WHERE company_id = ?`, companyID).Scan(
		&profile.CompanyID, &profile.LegalName, &profile.Address, &profile.TaxID, &profile.Branch,
		&profile.OutputLanguage, &profile.Currency, &profile.TimeZone, &profile.ContactEmail, &profile.Website,
		&profile.IncludeSignature, &profile.IncludeStamp, &profile.Version, &createdAt, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return party.CompanyProfile{}, accounting.ErrNotFound
	}
	if err != nil {
		return party.CompanyProfile{}, fmt.Errorf("read company profile: %w", err)
	}
	if profile.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt); err != nil {
		return party.CompanyProfile{}, err
	}
	if profile.UpdatedAt, err = time.Parse(time.RFC3339Nano, updatedAt); err != nil {
		return party.CompanyProfile{}, err
	}
	rows, err := q.QueryContext(ctx, `SELECT asset_kind, attachment_id FROM company_assets WHERE company_id = ?`, companyID)
	if err != nil {
		return party.CompanyProfile{}, fmt.Errorf("read company assets: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var kind document.AssetKind
		var id string
		if err := rows.Scan(&kind, &id); err != nil {
			return party.CompanyProfile{}, err
		}
		switch kind {
		case document.AssetLogo:
			profile.LogoAssetID = id
		case document.AssetSignature:
			profile.SignatureAssetID = id
		case document.AssetStamp:
			profile.StampAssetID = id
		}
	}
	if err := rows.Close(); err != nil {
		return party.CompanyProfile{}, err
	}
	return profile, profile.Validate()
}

func (s *Store) CreateCompanyProfile(ctx context.Context, profile party.CompanyProfile) error {
	profile = profile.WithDefaults()
	now := time.Now().UTC()
	if profile.CreatedAt.IsZero() {
		profile.CreatedAt = now
	}
	if profile.UpdatedAt.IsZero() {
		profile.UpdatedAt = profile.CreatedAt
	}
	if err := profile.Validate(); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO company_profiles (
		company_id, legal_name, address, tax_id, branch, output_language, currency, time_zone, contact_email, website,
		include_signature, include_stamp, version, created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, profile.CompanyID, profile.LegalName, profile.Address, profile.TaxID,
		profile.Branch, profile.OutputLanguage, profile.Currency, profile.TimeZone, profile.ContactEmail, profile.Website,
		profile.IncludeSignature, profile.IncludeStamp, profile.Version, timeString(profile.CreatedAt), timeString(profile.UpdatedAt)); err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return accounting.ErrConflict
		}
		return err
	}
	for _, documentType := range []document.Type{document.TypePurchaseOrder, document.TypeQuotation, document.TypeInvoice, document.TypeTaxInvoice, document.TypeReceipt, document.TypeCreditNote, document.TypeDebitNote} {
		if err := saveNumberingPolicyTx(ctx, tx, document.DefaultNumberingPolicy(profile.CompanyID, documentType)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) SaveNumberingPolicy(ctx context.Context, policy document.NumberingPolicy) error {
	if policy.FormatVersion == 0 {
		policy.FormatVersion = document.NumberingFormatVersion1
	}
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
	if policy.FormatVersion == 0 {
		policy.FormatVersion = document.NumberingFormatVersion1
	}
	defaults := document.DefaultNumberingPolicy(policy.CompanyID, policy.DocumentType)
	if policy.ID == "" {
		policy.ID = defaults.ID
	}
	if policy.CreatedAt.IsZero() {
		policy.CreatedAt = defaults.CreatedAt
	}
	if policy.UpdatedAt.IsZero() {
		policy.UpdatedAt = policy.CreatedAt
	}
	if err := policy.Validate(); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO numbering_policies (
		id, company_id, document_type, prefix, period_rule, next_value, format, format_version, version, created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(company_id, document_type) DO UPDATE SET
		prefix = excluded.prefix, period_rule = excluded.period_rule, next_value = excluded.next_value,
		format = excluded.format, format_version = excluded.format_version, version = excluded.version, updated_at = excluded.updated_at`,
		policy.ID, policy.CompanyID, policy.DocumentType, policy.Prefix, policy.PeriodRule, policy.NextValue, policy.Format,
		policy.FormatVersion, policy.Version, timeString(policy.CreatedAt), timeString(policy.UpdatedAt))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE numbering_sequences SET next_value = MAX(next_value, ?)
		WHERE company_id = ? AND document_type = ?`, policy.NextValue, policy.CompanyID, policy.DocumentType)
	return err
}

func (s *Store) NumberingPolicy(ctx context.Context, companyID string, documentType document.Type) (document.NumberingPolicy, error) {
	return readNumberingPolicy(ctx, s.db, companyID, documentType)
}

func readNumberingPolicy(ctx context.Context, q querier, companyID string, documentType document.Type) (document.NumberingPolicy, error) {
	var policy document.NumberingPolicy
	var createdAt, updatedAt string
	err := q.QueryRowContext(ctx, `SELECT id, company_id, document_type, prefix, period_rule, next_value, format, format_version, version, created_at, updated_at
		FROM numbering_policies WHERE company_id = ? AND document_type = ?`, companyID, documentType).Scan(
		&policy.ID, &policy.CompanyID, &policy.DocumentType, &policy.Prefix, &policy.PeriodRule, &policy.NextValue,
		&policy.Format, &policy.FormatVersion, &policy.Version, &createdAt, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return document.NumberingPolicy{}, accounting.ErrNotFound
	}
	if err != nil {
		return document.NumberingPolicy{}, fmt.Errorf("read numbering policy: %w", err)
	}
	if policy.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt); err != nil {
		return document.NumberingPolicy{}, err
	}
	if policy.UpdatedAt, err = time.Parse(time.RFC3339Nano, updatedAt); err != nil {
		return document.NumberingPolicy{}, err
	}
	return policy, policy.Validate()
}

func (s *Store) UpdateCompanyProfile(ctx context.Context, profile party.CompanyProfile, expectedVersion uint64, event accounting.AuditEvent, key accounting.Idempotency) (party.CompanyProfile, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return party.CompanyProfile{}, err
	}
	defer tx.Rollback()
	var replay party.CompanyProfile
	if ok, err := replaySettingsTx(ctx, tx, profile.CompanyID, key, &replay); err != nil || ok {
		return replay, err
	}
	before, err := readCompanyProfile(ctx, tx, profile.CompanyID)
	if err != nil {
		return party.CompanyProfile{}, err
	}
	if before.Version != expectedVersion {
		return party.CompanyProfile{}, accounting.ErrConflict
	}
	profile.CreatedAt = before.CreatedAt
	profile.LogoAssetID = before.LogoAssetID
	profile.SignatureAssetID = before.SignatureAssetID
	profile.StampAssetID = before.StampAssetID
	result, err := tx.ExecContext(ctx, `UPDATE company_profiles SET legal_name = ?, address = ?, tax_id = ?, branch = ?,
		output_language = ?, currency = ?, time_zone = ?, contact_email = ?, website = ?, include_signature = ?, include_stamp = ?,
		version = ?, updated_at = ? WHERE company_id = ? AND version = ?`, profile.LegalName, profile.Address, profile.TaxID,
		profile.Branch, profile.OutputLanguage, profile.Currency, profile.TimeZone, profile.ContactEmail, profile.Website,
		profile.IncludeSignature, profile.IncludeStamp, profile.Version, timeString(profile.UpdatedAt), profile.CompanyID, expectedVersion)
	if err != nil {
		return party.CompanyProfile{}, err
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		return party.CompanyProfile{}, accounting.ErrConflict
	}
	event.CompanyID = profile.CompanyID
	event.AggregateType = "company_profile"
	event.AggregateID = profile.CompanyID
	event.Action = "company_profile.update"
	event.RequestID = key.Key
	event.Before = accounting.MaterialCompany(before)
	event.After = accounting.MaterialCompany(profile)
	if err := auditTx(ctx, tx, event); err != nil {
		return party.CompanyProfile{}, err
	}
	if err := settingsIdempotencyTx(ctx, tx, profile.CompanyID, profile.CompanyID, profile.UpdatedAt, profile, key); err != nil {
		return party.CompanyProfile{}, err
	}
	if err := tx.Commit(); err != nil {
		return party.CompanyProfile{}, err
	}
	return profile, nil
}

func (s *Store) UpdateNumberingPolicy(ctx context.Context, policy document.NumberingPolicy, expectedVersion uint64, event accounting.AuditEvent, key accounting.Idempotency) (document.NumberingPolicy, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return document.NumberingPolicy{}, err
	}
	defer tx.Rollback()
	var replay document.NumberingPolicy
	if ok, err := replaySettingsTx(ctx, tx, policy.CompanyID, key, &replay); err != nil || ok {
		return replay, err
	}
	before, err := readNumberingPolicy(ctx, tx, policy.CompanyID, policy.DocumentType)
	if err != nil {
		return document.NumberingPolicy{}, err
	}
	if before.Version != expectedVersion {
		return document.NumberingPolicy{}, accounting.ErrConflict
	}
	policy.ID = before.ID
	policy.CreatedAt = before.CreatedAt
	if policy.UpdatedAt.IsZero() {
		policy.UpdatedAt = time.Now().UTC()
	}
	result, err := tx.ExecContext(ctx, `UPDATE numbering_policies SET prefix = ?, period_rule = ?, next_value = ?, format = ?,
		format_version = ?, version = ?, updated_at = ? WHERE company_id = ? AND document_type = ? AND version = ?`, policy.Prefix, policy.PeriodRule,
		policy.NextValue, policy.Format, policy.FormatVersion, policy.Version, timeString(policy.UpdatedAt), policy.CompanyID, policy.DocumentType, expectedVersion)
	if err != nil {
		return document.NumberingPolicy{}, err
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		return document.NumberingPolicy{}, accounting.ErrConflict
	}
	if _, err := tx.ExecContext(ctx, `UPDATE numbering_sequences SET next_value = MAX(next_value, ?)
		WHERE company_id = ? AND document_type = ?`, policy.NextValue, policy.CompanyID, policy.DocumentType); err != nil {
		return document.NumberingPolicy{}, err
	}
	event.CompanyID = policy.CompanyID
	event.AggregateType = "numbering_policy"
	event.AggregateID = string(policy.DocumentType)
	event.Action = "numbering_policy.update"
	event.RequestID = key.Key
	event.Before = accounting.MaterialNumbering(before)
	event.After = accounting.MaterialNumbering(policy)
	if err := auditTx(ctx, tx, event); err != nil {
		return document.NumberingPolicy{}, err
	}
	if err := settingsIdempotencyTx(ctx, tx, policy.CompanyID, string(policy.DocumentType), event.OccurredAt, policy, key); err != nil {
		return document.NumberingPolicy{}, err
	}
	if err := tx.Commit(); err != nil {
		return document.NumberingPolicy{}, err
	}
	return policy, nil
}

func replaySettingsTx(ctx context.Context, tx *sql.Tx, companyID string, key accounting.Idempotency, result any) (bool, error) {
	if key.Key == "" {
		return false, nil
	}
	var fingerprint, responseJSON string
	err := tx.QueryRowContext(ctx, `SELECT fingerprint, response_json FROM idempotency_keys WHERE company_id = ? AND key = ?`, companyID, key.Key).Scan(&fingerprint, &responseJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if fingerprint != key.Fingerprint || responseJSON == "" {
		return false, accounting.ErrIdempotencyConflict
	}
	if err := json.Unmarshal([]byte(responseJSON), result); err != nil {
		return false, fmt.Errorf("decode idempotent settings result: %w", err)
	}
	return true, nil
}

func settingsIdempotencyTx(ctx context.Context, tx *sql.Tx, companyID, recordID string, createdAt time.Time, response any, key accounting.Idempotency) error {
	if key.Key == "" {
		return nil
	}
	responseJSON, err := json.Marshal(response)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO idempotency_keys (company_id, key, fingerprint, record_id, created_at, response_json)
		VALUES (?, ?, ?, ?, ?, ?)`, companyID, key.Key, key.Fingerprint, recordID, timeString(createdAt), responseJSON)
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return accounting.ErrConflict
	}
	return err
}
