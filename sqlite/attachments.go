package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"agentaccount/accounting"
	"agentaccount/document"
	"agentaccount/expense"
	"agentaccount/payment"
)

var _ accounting.AttachmentStore = (*Store)(nil)

func (s *Store) Attachment(ctx context.Context, companyID, id string) (document.Attachment, error) {
	return readAttachment(ctx, s.db, companyID, id)
}

func readAttachment(ctx context.Context, q querier, companyID, id string) (document.Attachment, error) {
	var record document.Attachment
	var kind sql.NullString
	var createdAt, updatedAt string
	err := q.QueryRowContext(ctx, `SELECT company_id, id, owner_type, owner_id, purpose, asset_kind, storage_key,
		original_filename, media_type, byte_size, sha256, uploaded_by, created_at, updated_at, status, scan_status
		FROM attachments WHERE company_id = ? AND id = ?`, companyID, id).Scan(
		&record.CompanyID, &record.ID, &record.OwnerType, &record.OwnerID, &record.Purpose, &kind, &record.StorageKey,
		&record.Filename, &record.MediaType, &record.ByteSize, &record.SHA256, &record.UploadedBy, &createdAt, &updatedAt,
		&record.Status, &record.ScanStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return document.Attachment{}, accounting.ErrNotFound
	}
	if err != nil {
		return document.Attachment{}, fmt.Errorf("read attachment: %w", err)
	}
	record.AssetKind = document.AssetKind(kind.String)
	if record.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt); err != nil {
		return document.Attachment{}, err
	}
	if record.UpdatedAt, err = time.Parse(time.RFC3339Nano, updatedAt); err != nil {
		return document.Attachment{}, err
	}
	return record, nil
}

func (s *Store) ListAttachments(ctx context.Context, companyID string, ownerType document.OwnerType, ownerID string) ([]document.Attachment, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM attachments WHERE company_id = ? AND owner_type = ? AND owner_id = ?
		ORDER BY created_at ASC, id ASC`, companyID, ownerType, ownerID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	result := make([]document.Attachment, 0, len(ids))
	for _, id := range ids {
		record, err := s.Attachment(ctx, companyID, id)
		if err != nil {
			return nil, err
		}
		result = append(result, record)
	}
	return result, nil
}

func (s *Store) SaveExpenseAttachment(ctx context.Context, record document.Attachment, event accounting.AuditEvent) (document.Attachment, error) {
	if record.OwnerType != document.OwnerExpense || record.Purpose != document.PurposeSupplierDocument || record.AssetKind != "" {
		return document.Attachment{}, fmt.Errorf("invalid expense attachment metadata")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return document.Attachment{}, err
	}
	defer tx.Rollback()
	current, err := readExpense(ctx, tx, record.CompanyID, record.OwnerID)
	if err != nil {
		return document.Attachment{}, err
	}
	if current.Status != expense.StatusDraft {
		return document.Attachment{}, expense.ErrInvalidTransition
	}
	if err := insertAttachmentTx(ctx, tx, record); err != nil {
		return document.Attachment{}, err
	}
	material := accounting.MaterialForAttachment(record)
	before := accounting.Material(current)
	after := before
	after.Attachment = &material
	event.Before = before
	event.After = after
	if err := auditTx(ctx, tx, event); err != nil {
		return document.Attachment{}, err
	}
	if err := tx.Commit(); err != nil {
		return document.Attachment{}, err
	}
	return record, nil
}

func (s *Store) SavePaymentAttachment(ctx context.Context, record document.Attachment, direction payment.Direction, event accounting.PaymentAuditEvent) (document.Attachment, error) {
	if record.OwnerType != document.OwnerPayment || record.Purpose != document.PurposePaymentEvidence || record.AssetKind != "" {
		return document.Attachment{}, fmt.Errorf("invalid payment attachment metadata")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return document.Attachment{}, err
	}
	defer tx.Rollback()
	current, err := readPayment(ctx, tx, record.CompanyID, record.OwnerID)
	if err != nil {
		return document.Attachment{}, err
	}
	if !accounting.PaymentDirectionMatches(current, direction) {
		return document.Attachment{}, accounting.ErrNotFound
	}
	if err := insertAttachmentTx(ctx, tx, record); err != nil {
		return document.Attachment{}, err
	}
	material := accounting.MaterialForAttachment(record)
	before := accounting.PaymentMaterialFor(current)
	after := before
	after.Attachment = &material
	event.Before = before
	event.After = after
	if err := paymentAuditTx(ctx, tx, event); err != nil {
		return document.Attachment{}, err
	}
	if err := tx.Commit(); err != nil {
		return document.Attachment{}, err
	}
	return record, nil
}

func (s *Store) ReplaceCompanyAsset(ctx context.Context, record document.Attachment, event accounting.AuditEvent) (document.Attachment, error) {
	if record.OwnerType != document.OwnerCompany || record.OwnerID != record.CompanyID || record.Purpose != document.PurposeCompanyAsset || !document.ValidAssetKind(record.AssetKind) {
		return document.Attachment{}, fmt.Errorf("invalid company asset metadata")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return document.Attachment{}, err
	}
	defer tx.Rollback()
	current, err := readCompanyProfile(ctx, tx, record.CompanyID)
	if err != nil {
		return document.Attachment{}, err
	}
	if err := insertAttachmentTx(ctx, tx, record); err != nil {
		return document.Attachment{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO company_assets (company_id, asset_kind, attachment_id, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(company_id, asset_kind) DO UPDATE SET attachment_id = excluded.attachment_id, updated_at = excluded.updated_at`,
		record.CompanyID, record.AssetKind, record.ID, timeString(record.UpdatedAt)); err != nil {
		return document.Attachment{}, err
	}
	updated := current
	switch record.AssetKind {
	case document.AssetLogo:
		updated.LogoAssetID = record.ID
	case document.AssetSignature:
		updated.SignatureAssetID = record.ID
	case document.AssetStamp:
		updated.StampAssetID = record.ID
	}
	material := accounting.MaterialForAttachment(record)
	before := accounting.MaterialCompany(current)
	after := accounting.MaterialCompany(updated)
	after.Attachment = &material
	event.Before = before
	event.After = after
	if err := auditTx(ctx, tx, event); err != nil {
		return document.Attachment{}, err
	}
	if err := tx.Commit(); err != nil {
		return document.Attachment{}, err
	}
	return record, nil
}

func insertAttachmentTx(ctx context.Context, tx *sql.Tx, record document.Attachment) error {
	var kind any
	if record.AssetKind != "" {
		kind = record.AssetKind
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO attachments (company_id, id, owner_type, owner_id, purpose, asset_kind, storage_key,
		original_filename, media_type, byte_size, sha256, uploaded_by, created_at, updated_at, status, scan_status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		record.CompanyID, record.ID, record.OwnerType, record.OwnerID, record.Purpose, kind, record.StorageKey,
		record.Filename, record.MediaType, record.ByteSize, record.SHA256, record.UploadedBy,
		timeString(record.CreatedAt), timeString(record.UpdatedAt), record.Status, record.ScanStatus)
	if err != nil {
		return fmt.Errorf("insert attachment: %w", err)
	}
	return nil
}
