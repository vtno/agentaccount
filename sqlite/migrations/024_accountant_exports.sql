ALTER TABLE expense_lines ADD COLUMN account_mapping TEXT NOT NULL DEFAULT '';

UPDATE expense_lines
SET account_mapping = COALESCE((
    SELECT c.account_mapping
    FROM categories c
    JOIN expenses e ON e.company_id = expense_lines.company_id AND e.id = expense_lines.expense_id
    WHERE c.company_id = expense_lines.company_id
      AND c.code = expense_lines.category_code
      AND c.name = expense_lines.category_name
      AND (c.mapping_valid_from = '' OR c.mapping_valid_from <= e.document_date)
      AND (c.mapping_valid_to = '' OR c.mapping_valid_to >= e.document_date)
      AND e.status = 'approved'
    ORDER BY c.id
    LIMIT 1
), '')
WHERE EXISTS (
    SELECT 1 FROM expenses e
    WHERE e.company_id = expense_lines.company_id
      AND e.id = expense_lines.expense_id
      AND e.status = 'approved'
);

CREATE TABLE export_jobs (
    id TEXT NOT NULL,
    company_id TEXT NOT NULL,
    requester_id TEXT NOT NULL,
    filter_json TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('queued', 'running', 'succeeded', 'failed')),
    filename TEXT NOT NULL,
    checksum_sha256 TEXT NOT NULL DEFAULT '',
    row_counts_json TEXT NOT NULL DEFAULT '{}',
    summary_json TEXT NOT NULL DEFAULT '[]',
    source_revision TEXT NOT NULL DEFAULT '',
    source_timestamp TEXT,
    generated_at TEXT,
    workbook BLOB,
    error TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    downloaded_at TEXT,
    PRIMARY KEY (company_id, id),
    CHECK ((status = 'succeeded' AND workbook IS NOT NULL AND length(checksum_sha256) = 64)
        OR (status <> 'succeeded' AND workbook IS NULL))
);
CREATE INDEX export_jobs_company_created ON export_jobs(company_id, created_at, id);

CREATE TABLE export_idempotency (
    company_id TEXT NOT NULL,
    key TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    export_job_id TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (company_id, key),
    FOREIGN KEY (company_id, export_job_id) REFERENCES export_jobs(company_id, id)
);
