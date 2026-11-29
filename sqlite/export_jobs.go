package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"agentaccount/accounting"
)

var _ accounting.ExportJobStore = (*Store)(nil)

type exportJobScanner interface {
	Scan(dest ...any) error
}

const exportJobSelect = `SELECT id, company_id, requester_id, filter_json, status, filename, checksum_sha256,
	row_counts_json, summary_json, source_revision, source_timestamp, generated_at, error, created_at, updated_at, expires_at, downloaded_at
	FROM export_jobs`

func scanExportJob(scanner exportJobScanner) (accounting.ExportJob, error) {
	var job accounting.ExportJob
	var filterJSON, countsJSON, summaryJSON, createdAt, updatedAt, expiresAt string
	var sourceTimestamp, generatedAt, downloadedAt sql.NullString
	err := scanner.Scan(&job.ID, &job.CompanyID, &job.RequesterID, &filterJSON, &job.Status, &job.Filename, &job.ChecksumSHA256,
		&countsJSON, &summaryJSON, &job.SourceRevision, &sourceTimestamp, &generatedAt, &job.Error, &createdAt, &updatedAt, &expiresAt, &downloadedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return job, accounting.ErrNotFound
	}
	if err != nil {
		return job, err
	}
	if err := json.Unmarshal([]byte(filterJSON), &job.Filter); err != nil {
		return job, fmt.Errorf("decode export filter: %w", err)
	}
	if err := json.Unmarshal([]byte(countsJSON), &job.RowCounts); err != nil {
		return job, fmt.Errorf("decode export row counts: %w", err)
	}
	if err := json.Unmarshal([]byte(summaryJSON), &job.Summary); err != nil {
		return job, fmt.Errorf("decode export summary: %w", err)
	}
	for destination, value := range map[*time.Time]string{&job.SourceTimestamp: sourceTimestamp.String, &job.GeneratedAt: generatedAt.String, &job.CreatedAt: createdAt, &job.UpdatedAt: updatedAt, &job.ExpiresAt: expiresAt} {
		if value == "" {
			continue
		}
		parsed, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			return job, err
		}
		*destination = parsed
	}
	if job.DownloadedAt, err = nullableTime(downloadedAt); err != nil {
		return job, err
	}
	job.WebURL = "/exports/" + job.ID
	if job.Status == accounting.ExportSucceeded {
		job.ContentURL = "/api/v1/exports/" + job.ID + "/content"
	}
	return job, nil
}

func readExportJobTx(ctx context.Context, tx *sql.Tx, companyID, id string) (accounting.ExportJob, error) {
	return scanExportJob(tx.QueryRowContext(ctx, exportJobSelect+` WHERE company_id = ? AND id = ?`, companyID, id))
}

func (s *Store) ExportJob(ctx context.Context, companyID, id string) (accounting.ExportJob, error) {
	return scanExportJob(s.db.QueryRowContext(ctx, exportJobSelect+` WHERE company_id = ? AND id = ?`, companyID, id))
}

func (s *Store) FindExportJob(ctx context.Context, companyID string, key accounting.Idempotency) (accounting.ExportJob, bool, error) {
	if key.Key == "" {
		return accounting.ExportJob{}, false, nil
	}
	var fingerprint, id string
	err := s.db.QueryRowContext(ctx, `SELECT fingerprint, export_job_id FROM export_idempotency WHERE company_id = ? AND key = ?`, companyID, key.Key).Scan(&fingerprint, &id)
	if errors.Is(err, sql.ErrNoRows) {
		return accounting.ExportJob{}, false, nil
	}
	if err != nil {
		return accounting.ExportJob{}, false, err
	}
	if fingerprint != key.Fingerprint {
		return accounting.ExportJob{}, false, accounting.ErrIdempotencyConflict
	}
	job, err := s.ExportJob(ctx, companyID, id)
	return job, err == nil, err
}

func (s *Store) CreateExportJob(ctx context.Context, job accounting.ExportJob, event accounting.AuditEvent, key accounting.Idempotency) (accounting.ExportJob, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return job, err
	}
	defer tx.Rollback()
	filterJSON, _ := json.Marshal(job.Filter)
	countsJSON, _ := json.Marshal(job.RowCounts)
	summaryJSON, _ := json.Marshal(job.Summary)
	_, err = tx.ExecContext(ctx, `INSERT INTO export_jobs (id, company_id, requester_id, filter_json, status, filename,
		checksum_sha256, row_counts_json, summary_json, source_revision, source_timestamp, generated_at, workbook, error,
		created_at, updated_at, expires_at, downloaded_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, ?, ?, ?, ?, NULL)`,
		job.ID, job.CompanyID, job.RequesterID, filterJSON, job.Status, job.Filename, job.ChecksumSHA256, countsJSON, summaryJSON,
		job.SourceRevision, nullableTimeString(job.SourceTimestamp), nullableTimeString(job.GeneratedAt), job.Error,
		timeString(job.CreatedAt), timeString(job.UpdatedAt), timeString(job.ExpiresAt))
	if err != nil {
		return job, err
	}
	if key.Key != "" {
		_, err = tx.ExecContext(ctx, `INSERT INTO export_idempotency (company_id, key, fingerprint, export_job_id, created_at) VALUES (?, ?, ?, ?, ?)`,
			job.CompanyID, key.Key, key.Fingerprint, job.ID, timeString(job.CreatedAt))
		if err != nil {
			tx.Rollback()
			if strings.Contains(err.Error(), "UNIQUE constraint failed") {
				replay, _, replayErr := s.FindExportJob(ctx, job.CompanyID, key)
				return replay, replayErr
			}
			return job, err
		}
	}
	if err := auditTx(ctx, tx, event); err != nil {
		return job, err
	}
	if err := tx.Commit(); err != nil {
		return job, err
	}
	return job, nil
}

func (s *Store) StartExportJob(ctx context.Context, job accounting.ExportJob, event accounting.AuditEvent) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE export_jobs SET status = 'running', updated_at = ? WHERE company_id = ? AND id = ? AND status = 'queued'`,
		timeString(job.UpdatedAt), job.CompanyID, job.ID)
	if err != nil {
		return err
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		return accounting.ErrConflict
	}
	if err := auditTx(ctx, tx, event); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) CompleteExportJob(ctx context.Context, job accounting.ExportJob, workbook []byte, event accounting.AuditEvent) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	countsJSON, _ := json.Marshal(job.RowCounts)
	summaryJSON, _ := json.Marshal(job.Summary)
	result, err := tx.ExecContext(ctx, `UPDATE export_jobs SET status = 'succeeded', checksum_sha256 = ?, row_counts_json = ?, summary_json = ?,
		source_revision = ?, source_timestamp = ?, generated_at = ?, workbook = ?, error = '', updated_at = ?
		WHERE company_id = ? AND id = ? AND status = 'running'`, job.ChecksumSHA256, countsJSON, summaryJSON, job.SourceRevision,
		timeString(job.SourceTimestamp), timeString(job.GeneratedAt), workbook, timeString(job.UpdatedAt), job.CompanyID, job.ID)
	if err != nil {
		return err
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		return accounting.ErrConflict
	}
	if err := auditTx(ctx, tx, event); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) FailExportJob(ctx context.Context, job accounting.ExportJob, event accounting.AuditEvent) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE export_jobs SET status = 'failed', workbook = NULL, error = ?, updated_at = ?
		WHERE company_id = ? AND id = ? AND status IN ('queued', 'running')`, job.Error, timeString(job.UpdatedAt), job.CompanyID, job.ID)
	if err != nil {
		return err
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		return accounting.ErrConflict
	}
	if err := auditTx(ctx, tx, event); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DownloadExportJob(ctx context.Context, companyID, id string, event accounting.AuditEvent) (accounting.ExportJob, []byte, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return accounting.ExportJob{}, nil, err
	}
	defer tx.Rollback()
	job, err := readExportJobTx(ctx, tx, companyID, id)
	if err != nil {
		return job, nil, err
	}
	if job.Status != accounting.ExportSucceeded {
		return job, nil, accounting.ErrExportNotReady
	}
	var workbook []byte
	if err := tx.QueryRowContext(ctx, `SELECT workbook FROM export_jobs WHERE company_id = ? AND id = ?`, companyID, id).Scan(&workbook); err != nil {
		return job, nil, err
	}
	checksum := sha256.Sum256(workbook)
	if hex.EncodeToString(checksum[:]) != job.ChecksumSHA256 {
		return job, nil, fmt.Errorf("export workbook checksum mismatch")
	}
	job.DownloadedAt, job.UpdatedAt = event.OccurredAt, event.OccurredAt
	if _, err := tx.ExecContext(ctx, `UPDATE export_jobs SET downloaded_at = ?, updated_at = ? WHERE company_id = ? AND id = ?`,
		timeString(job.DownloadedAt), timeString(job.UpdatedAt), companyID, id); err != nil {
		return job, nil, err
	}
	if err := auditTx(ctx, tx, event); err != nil {
		return job, nil, err
	}
	if err := tx.Commit(); err != nil {
		return job, nil, err
	}
	return job, workbook, nil
}

func (s *Store) ExportAuditEvents(ctx context.Context, companyID, id string) ([]accounting.AuditEvent, error) {
	return s.AuditEvents(ctx, companyID, id)
}
