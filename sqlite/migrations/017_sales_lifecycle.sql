ALTER TABLE sales_documents RENAME TO sales_documents_legacy;
ALTER TABLE sales_document_lines RENAME TO sales_document_lines_legacy;

CREATE TABLE sales_documents (
    id TEXT NOT NULL,
    company_id TEXT NOT NULL,
    type TEXT NOT NULL CHECK (type IN ('quotation', 'invoice')),
    version INTEGER NOT NULL CHECK (version > 0),
    status TEXT NOT NULL CHECK (status IN ('draft', 'issued', 'accepted', 'void')),
    customer_id TEXT NOT NULL DEFAULT '',
    customer_legal_name TEXT NOT NULL DEFAULT '',
    customer_tax_id TEXT NOT NULL DEFAULT '',
    customer_branch TEXT NOT NULL DEFAULT '',
    customer_address TEXT NOT NULL DEFAULT '',
    customer_email TEXT NOT NULL DEFAULT '',
    customer_phone TEXT NOT NULL DEFAULT '',
    document_date TEXT NOT NULL DEFAULT '',
    due_date TEXT NOT NULL DEFAULT '',
    project_id TEXT NOT NULL DEFAULT '',
    reference TEXT NOT NULL DEFAULT '',
    remarks TEXT NOT NULL DEFAULT '',
    internal_notes TEXT NOT NULL DEFAULT '',
    withholding_rate_bp INTEGER NOT NULL DEFAULT 0,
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
    number TEXT NOT NULL DEFAULT '',
    issuer_legal_name TEXT NOT NULL DEFAULT '',
    issuer_address TEXT NOT NULL DEFAULT '',
    issuer_tax_id TEXT NOT NULL DEFAULT '',
    issuer_branch TEXT NOT NULL DEFAULT '',
    issuer_language TEXT NOT NULL DEFAULT '',
    issuer_include_signature INTEGER NOT NULL DEFAULT 0,
    issuer_include_stamp INTEGER NOT NULL DEFAULT 0,
    issued_by TEXT NOT NULL DEFAULT '',
    issued_at TEXT,
    accepted_by TEXT NOT NULL DEFAULT '',
    accepted_at TEXT,
    voided_by TEXT NOT NULL DEFAULT '',
    voided_at TEXT,
    void_reason TEXT NOT NULL DEFAULT '',
    source_quotation_id TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (company_id, id)
);

CREATE TABLE sales_document_lines (
    company_id TEXT NOT NULL,
    sales_document_id TEXT NOT NULL,
    line_number INTEGER NOT NULL CHECK (line_number > 0),
    description TEXT NOT NULL DEFAULT '',
    quantity TEXT NOT NULL,
    unit TEXT NOT NULL DEFAULT '',
    unit_price_satang INTEGER NOT NULL,
    unit_price_set INTEGER NOT NULL,
    discount_satang INTEGER NOT NULL,
    vat_treatment TEXT NOT NULL DEFAULT '',
    vat_rate_bp INTEGER NOT NULL,
    vat_rate_set INTEGER NOT NULL,
    subtotal_satang INTEGER NOT NULL,
    base_satang INTEGER NOT NULL,
    vat_satang INTEGER NOT NULL,
    gross_satang INTEGER NOT NULL,
    PRIMARY KEY (company_id, sales_document_id, line_number),
    FOREIGN KEY (company_id, sales_document_id) REFERENCES sales_documents(company_id, id) ON DELETE CASCADE
);

INSERT INTO sales_documents SELECT *, '', '', '', '', '', '', 0, 0, '', NULL, '', NULL, '', NULL, '', '' FROM sales_documents_legacy;
INSERT INTO sales_document_lines SELECT * FROM sales_document_lines_legacy;
DROP TABLE sales_document_lines_legacy;
DROP TABLE sales_documents_legacy;

CREATE INDEX sales_documents_list ON sales_documents(company_id, type, document_date DESC, id);
CREATE UNIQUE INDEX sales_documents_company_type_number
ON sales_documents(company_id, type, number) WHERE number <> '';

CREATE TABLE sales_document_relations (
    company_id TEXT NOT NULL,
    source_document_id TEXT NOT NULL,
    target_document_id TEXT NOT NULL,
    relation_type TEXT NOT NULL CHECK (relation_type = 'converted_from'),
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (company_id, source_document_id, relation_type),
    FOREIGN KEY (company_id, source_document_id) REFERENCES sales_documents(company_id, id),
    FOREIGN KEY (company_id, target_document_id) REFERENCES sales_documents(company_id, id),
    CHECK (source_document_id <> target_document_id)
);

INSERT INTO numbering_policies (
    id, company_id, document_type, prefix, period_rule, next_value, format, format_version, version, created_at, updated_at
)
SELECT 'num_' || lower(hex(randomblob(16))), company_id, 'quotation', 'QT', 'monthly', 1,
       'prefix-period-sequence', 1, 1, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
FROM company_profiles;
INSERT INTO numbering_policies (
    id, company_id, document_type, prefix, period_rule, next_value, format, format_version, version, created_at, updated_at
)
SELECT 'num_' || lower(hex(randomblob(16))), company_id, 'invoice', 'INV', 'monthly', 1,
       'prefix-period-sequence', 1, 1, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
FROM company_profiles;
