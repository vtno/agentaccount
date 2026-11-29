CREATE TABLE attachments (
    company_id TEXT NOT NULL,
    id TEXT NOT NULL,
    owner_type TEXT NOT NULL CHECK (owner_type IN ('expense', 'payment', 'company_profile')),
    owner_id TEXT NOT NULL,
    purpose TEXT NOT NULL CHECK (purpose IN ('supplier_document', 'payment_evidence', 'company_asset', 'other')),
    asset_kind TEXT CHECK (asset_kind IS NULL OR asset_kind IN ('logo', 'signature', 'stamp')),
    storage_key TEXT NOT NULL UNIQUE,
    original_filename TEXT NOT NULL,
    media_type TEXT NOT NULL CHECK (media_type IN ('application/pdf', 'image/png', 'image/jpeg')),
    byte_size INTEGER NOT NULL CHECK (byte_size >= 0),
    sha256 TEXT NOT NULL CHECK (length(sha256) = 64),
    uploaded_by TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status = 'available'),
    scan_status TEXT NOT NULL CHECK (scan_status = 'not_scanned'),
    PRIMARY KEY (company_id, id),
    CHECK ((purpose = 'company_asset' AND asset_kind IS NOT NULL) OR (purpose != 'company_asset' AND asset_kind IS NULL))
);

CREATE INDEX attachments_owner ON attachments(company_id, owner_type, owner_id, created_at, id);

CREATE TRIGGER attachments_immutable_update
BEFORE UPDATE ON attachments
BEGIN
    SELECT RAISE(ABORT, 'attachments are immutable');
END;

CREATE TRIGGER attachments_immutable_delete
BEFORE DELETE ON attachments
BEGIN
    SELECT RAISE(ABORT, 'attachments are immutable');
END;

CREATE TABLE company_assets (
    company_id TEXT NOT NULL,
    asset_kind TEXT NOT NULL CHECK (asset_kind IN ('logo', 'signature', 'stamp')),
    attachment_id TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (company_id, asset_kind),
    FOREIGN KEY (company_id, attachment_id) REFERENCES attachments(company_id, id)
);

CREATE TABLE document_asset_snapshots (
    company_id TEXT NOT NULL,
    document_type TEXT NOT NULL,
    document_id TEXT NOT NULL,
    asset_kind TEXT NOT NULL CHECK (asset_kind IN ('logo', 'signature', 'stamp')),
    attachment_id TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (company_id, document_type, document_id, asset_kind),
    FOREIGN KEY (company_id, attachment_id) REFERENCES attachments(company_id, id)
);

CREATE TRIGGER document_asset_snapshots_immutable_update
BEFORE UPDATE ON document_asset_snapshots
BEGIN
    SELECT RAISE(ABORT, 'document asset snapshots are immutable');
END;

CREATE TRIGGER document_asset_snapshots_immutable_delete
BEFORE DELETE ON document_asset_snapshots
BEGIN
    SELECT RAISE(ABORT, 'document asset snapshots are immutable');
END;
