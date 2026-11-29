CREATE TABLE expenses (
    id TEXT NOT NULL UNIQUE,
    company_id TEXT NOT NULL,
    version INTEGER NOT NULL CHECK (version > 0),
    status TEXT NOT NULL CHECK (status IN ('draft', 'submitted', 'approved', 'rejected')),
    supplier_id TEXT NOT NULL,
    supplier_legal_name TEXT NOT NULL,
    supplier_tax_id TEXT NOT NULL,
    supplier_branch TEXT NOT NULL,
    supplier_address TEXT NOT NULL,
    document_date TEXT NOT NULL,
    supplier_document_number TEXT NOT NULL,
    project TEXT NOT NULL,
    reference TEXT NOT NULL,
    remarks TEXT NOT NULL,
    internal_notes TEXT NOT NULL,
    withholding_rate_bp INTEGER NOT NULL,
    rounding_policy TEXT NOT NULL,
    subtotal_satang INTEGER NOT NULL,
    discount_satang INTEGER NOT NULL,
    taxable_base_satang INTEGER NOT NULL,
    vat_satang INTEGER NOT NULL,
    gross_satang INTEGER NOT NULL,
    withholding_satang INTEGER NOT NULL,
    net_satang INTEGER NOT NULL,
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    submitted_by TEXT NOT NULL,
    submitted_at TEXT,
    approved_by TEXT NOT NULL,
    approved_at TEXT,
    rejected_by TEXT NOT NULL,
    rejected_at TEXT,
    rejection_reason TEXT NOT NULL,
    PRIMARY KEY (company_id, id)
);

CREATE TABLE expense_lines (
    company_id TEXT NOT NULL,
    expense_id TEXT NOT NULL,
    line_number INTEGER NOT NULL CHECK (line_number > 0),
    description TEXT NOT NULL,
    category_code TEXT NOT NULL,
    category_name TEXT NOT NULL,
    quantity TEXT NOT NULL,
    unit TEXT NOT NULL,
    unit_price_satang INTEGER NOT NULL,
    discount_satang INTEGER NOT NULL,
    vat_treatment TEXT NOT NULL,
    vat_rate_bp INTEGER NOT NULL,
    subtotal_satang INTEGER NOT NULL,
    base_satang INTEGER NOT NULL,
    vat_satang INTEGER NOT NULL,
    gross_satang INTEGER NOT NULL,
    PRIMARY KEY (company_id, expense_id, line_number),
    FOREIGN KEY (company_id, expense_id) REFERENCES expenses(company_id, id) ON DELETE CASCADE
);

CREATE TABLE registry_entries (
    id TEXT PRIMARY KEY,
    company_id TEXT NOT NULL,
    record_type TEXT NOT NULL,
    record_id TEXT NOT NULL,
    document_number TEXT NOT NULL,
    status TEXT NOT NULL,
    occurred_on TEXT NOT NULL,
    source_revision INTEGER NOT NULL,
    UNIQUE (company_id, record_type, record_id),
    FOREIGN KEY (company_id, record_id) REFERENCES expenses(company_id, id)
);

CREATE INDEX registry_company_status_date ON registry_entries(company_id, record_type, status, occurred_on);

CREATE TABLE audit_events (
    id TEXT PRIMARY KEY,
    company_id TEXT NOT NULL,
    aggregate_type TEXT NOT NULL,
    aggregate_id TEXT NOT NULL,
    action TEXT NOT NULL,
    actor_user_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    request_id TEXT NOT NULL,
    reason TEXT NOT NULL,
    before_status TEXT NOT NULL,
    before_version INTEGER NOT NULL,
    before_document_number TEXT NOT NULL,
    after_status TEXT NOT NULL,
    after_version INTEGER NOT NULL,
    after_document_number TEXT NOT NULL,
    occurred_at TEXT NOT NULL,
    FOREIGN KEY (company_id, aggregate_id) REFERENCES expenses(company_id, id)
);

CREATE INDEX audit_company_aggregate ON audit_events(company_id, aggregate_type, aggregate_id, occurred_at, id);

CREATE TABLE idempotency_keys (
    company_id TEXT NOT NULL,
    key TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    record_id TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (company_id, key),
    FOREIGN KEY (company_id, record_id) REFERENCES expenses(company_id, id)
);
