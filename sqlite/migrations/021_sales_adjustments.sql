DROP TRIGGER payment_allocation_issued_target;
DROP TRIGGER payment_allocation_cash_bound;
DROP TRIGGER payment_allocation_withholding_bound;

ALTER TABLE sales_receipt_allocations RENAME TO sales_receipt_allocations_legacy;
ALTER TABLE sales_document_relations RENAME TO sales_document_relations_legacy;
ALTER TABLE sales_document_lines RENAME TO sales_document_lines_legacy;
ALTER TABLE sales_documents RENAME TO sales_documents_legacy;

CREATE TABLE sales_documents (
    id TEXT NOT NULL,
    company_id TEXT NOT NULL,
    type TEXT NOT NULL CHECK (type IN ('quotation', 'invoice', 'tax_invoice', 'receipt', 'credit_note', 'debit_note')),
    version INTEGER NOT NULL CHECK (version > 0),
    status TEXT NOT NULL CHECK (status IN ('draft', 'sent', 'issued', 'accepted', 'rejected', 'void')),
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
    issuer_contact_email TEXT NOT NULL DEFAULT '',
    issuer_website TEXT NOT NULL DEFAULT '',
    issuer_include_signature INTEGER NOT NULL DEFAULT 0,
    issuer_include_stamp INTEGER NOT NULL DEFAULT 0,
    issued_by TEXT NOT NULL DEFAULT '',
    issued_at TEXT,
    accepted_by TEXT NOT NULL DEFAULT '',
    accepted_at TEXT,
    rejected_by TEXT NOT NULL DEFAULT '',
    rejected_at TEXT,
    rejection_reason TEXT NOT NULL DEFAULT '',
    voided_by TEXT NOT NULL DEFAULT '',
    voided_at TEXT,
    void_reason TEXT NOT NULL DEFAULT '',
    source_quotation_id TEXT NOT NULL DEFAULT '',
    source_invoice_id TEXT NOT NULL DEFAULT '',
    source_invoice_number TEXT NOT NULL DEFAULT '',
    source_invoice_issued_at TEXT,
    tax_date TEXT NOT NULL DEFAULT '',
    tax_timing_approved_by TEXT NOT NULL DEFAULT '',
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

INSERT INTO sales_documents SELECT * FROM sales_documents_legacy;
INSERT INTO sales_document_lines SELECT * FROM sales_document_lines_legacy;

CREATE TABLE sales_document_relations (
    company_id TEXT NOT NULL,
    source_document_id TEXT NOT NULL,
    target_document_id TEXT NOT NULL,
    relation_type TEXT NOT NULL CHECK (relation_type IN ('converted_from', 'references', 'adjusts')),
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (company_id, source_document_id, relation_type),
    FOREIGN KEY (company_id, source_document_id) REFERENCES sales_documents(company_id, id),
    FOREIGN KEY (company_id, target_document_id) REFERENCES sales_documents(company_id, id),
    CHECK (source_document_id <> target_document_id)
);
INSERT INTO sales_document_relations SELECT * FROM sales_document_relations_legacy;

CREATE TABLE sales_receipt_allocations (
    company_id TEXT NOT NULL,
    receipt_id TEXT NOT NULL,
    allocation_index INTEGER NOT NULL CHECK (allocation_index >= 0),
    allocation_id TEXT NOT NULL,
    payment_id TEXT NOT NULL,
    payment_date TEXT NOT NULL,
    method TEXT NOT NULL,
    payment_account_id TEXT NOT NULL DEFAULT '',
    payment_reference TEXT NOT NULL,
    cash_satang INTEGER NOT NULL CHECK (cash_satang > 0),
    confirmed_withholding_satang INTEGER NOT NULL CHECK (confirmed_withholding_satang >= 0),
    withholding_reference TEXT NOT NULL,
    PRIMARY KEY (company_id, receipt_id, allocation_index),
    UNIQUE (company_id, receipt_id, allocation_id),
    FOREIGN KEY (company_id, receipt_id) REFERENCES sales_documents(company_id, id),
    FOREIGN KEY (company_id, payment_id, allocation_id) REFERENCES payment_allocations(company_id, payment_id, id)
);
INSERT INTO sales_receipt_allocations SELECT * FROM sales_receipt_allocations_legacy;

DROP TABLE sales_receipt_allocations_legacy;
DROP TABLE sales_document_relations_legacy;
DROP TABLE sales_document_lines_legacy;
DROP TABLE sales_documents_legacy;

CREATE INDEX sales_documents_list ON sales_documents(company_id, type, document_date DESC, id);
CREATE UNIQUE INDEX sales_documents_company_type_number
ON sales_documents(company_id, type, number) WHERE number <> '';

CREATE TABLE sales_adjustments (
    company_id TEXT NOT NULL,
    adjustment_id TEXT NOT NULL,
    source_document_id TEXT NOT NULL,
    source_document_type TEXT NOT NULL CHECK (source_document_type IN ('invoice', 'tax_invoice')),
    source_document_number TEXT NOT NULL,
    source_document_issued_at TEXT NOT NULL,
    reason TEXT NOT NULL,
    original_subtotal_satang INTEGER NOT NULL,
    original_discount_satang INTEGER NOT NULL,
    original_taxable_base_satang INTEGER NOT NULL,
    original_vat_satang INTEGER NOT NULL,
    original_gross_satang INTEGER NOT NULL,
    original_withholding_satang INTEGER NOT NULL,
    original_net_satang INTEGER NOT NULL,
    revised_subtotal_satang INTEGER NOT NULL,
    revised_discount_satang INTEGER NOT NULL,
    revised_taxable_base_satang INTEGER NOT NULL,
    revised_vat_satang INTEGER NOT NULL,
    revised_gross_satang INTEGER NOT NULL,
    revised_withholding_satang INTEGER NOT NULL,
    revised_net_satang INTEGER NOT NULL,
    PRIMARY KEY (company_id, adjustment_id),
    FOREIGN KEY (company_id, adjustment_id) REFERENCES sales_documents(company_id, id) ON DELETE CASCADE,
    FOREIGN KEY (company_id, source_document_id) REFERENCES sales_documents(company_id, id)
);
CREATE INDEX sales_adjustments_source ON sales_adjustments(company_id, source_document_id, adjustment_id);

CREATE TABLE sales_adjustment_lines (
    company_id TEXT NOT NULL,
    adjustment_id TEXT NOT NULL,
    line_number INTEGER NOT NULL CHECK (line_number > 0),
    source_document_id TEXT NOT NULL,
    source_line_number INTEGER,
    original_description TEXT NOT NULL DEFAULT '',
    original_quantity TEXT NOT NULL DEFAULT '0',
    original_unit TEXT NOT NULL DEFAULT '',
    original_unit_price_satang INTEGER NOT NULL DEFAULT 0,
    original_unit_price_set INTEGER NOT NULL DEFAULT 0,
    original_line_discount_satang INTEGER NOT NULL DEFAULT 0,
    original_vat_treatment TEXT NOT NULL DEFAULT '',
    original_vat_rate_bp INTEGER NOT NULL DEFAULT 0,
    original_vat_rate_set INTEGER NOT NULL DEFAULT 0,
    original_subtotal_satang INTEGER NOT NULL,
    original_discount_satang INTEGER NOT NULL,
    original_base_satang INTEGER NOT NULL,
    original_vat_satang INTEGER NOT NULL,
    original_gross_satang INTEGER NOT NULL,
    revised_subtotal_satang INTEGER NOT NULL,
    revised_discount_satang INTEGER NOT NULL,
    revised_base_satang INTEGER NOT NULL,
    revised_vat_satang INTEGER NOT NULL,
    revised_gross_satang INTEGER NOT NULL,
    PRIMARY KEY (company_id, adjustment_id, line_number),
    FOREIGN KEY (company_id, adjustment_id, line_number) REFERENCES sales_document_lines(company_id, sales_document_id, line_number) ON DELETE CASCADE,
    FOREIGN KEY (company_id, source_document_id, source_line_number) REFERENCES sales_document_lines(company_id, sales_document_id, line_number)
);

CREATE TRIGGER payment_allocation_issued_target
BEFORE INSERT ON payment_allocations
WHEN NEW.document_type = 'invoice'
    AND (SELECT type || ':' || status FROM sales_documents WHERE company_id = NEW.company_id AND id = NEW.document_id) != 'invoice:issued'
BEGIN
    SELECT RAISE(ABORT, 'payment target must be an issued invoice');
END;

CREATE TRIGGER payment_allocation_cash_bound
BEFORE INSERT ON payment_allocations
WHEN NEW.cash_satang + (
    SELECT COALESCE(SUM(cash_satang), 0) FROM (
        SELECT a.cash_satang FROM payment_allocations a
        JOIN payments p ON p.company_id = a.company_id AND p.id = a.payment_id
        WHERE a.company_id = NEW.company_id AND a.document_id = NEW.document_id AND a.document_type = NEW.document_type
            AND p.direction = (SELECT direction FROM payments WHERE company_id = NEW.company_id AND id = NEW.payment_id)
        UNION ALL
        SELECT r.cash_satang FROM payment_reversal_allocations r
        JOIN payments p ON p.company_id = r.company_id AND p.id = r.payment_id
        WHERE r.company_id = NEW.company_id AND r.document_id = NEW.document_id
            AND p.direction = (SELECT direction FROM payments WHERE company_id = NEW.company_id AND id = NEW.payment_id)
    )
) > CASE NEW.document_type
    WHEN 'expense' THEN (SELECT gross_satang - withholding_satang FROM expenses WHERE company_id = NEW.company_id AND id = NEW.document_id)
    ELSE (SELECT gross_satang - withholding_satang FROM sales_documents WHERE company_id = NEW.company_id AND id = NEW.document_id)
END
BEGIN
    SELECT RAISE(ABORT, 'payment cash exceeds document settlement bound');
END;

CREATE TRIGGER payment_allocation_withholding_bound
BEFORE INSERT ON payment_allocations
WHEN NEW.confirmed_withholding_satang + (
    SELECT COALESCE(SUM(confirmed_withholding_satang), 0) FROM (
        SELECT a.confirmed_withholding_satang FROM payment_allocations a
        JOIN payments p ON p.company_id = a.company_id AND p.id = a.payment_id
        WHERE a.company_id = NEW.company_id AND a.document_id = NEW.document_id AND a.document_type = NEW.document_type
            AND p.direction = (SELECT direction FROM payments WHERE company_id = NEW.company_id AND id = NEW.payment_id)
        UNION ALL
        SELECT r.confirmed_withholding_satang FROM payment_reversal_allocations r
        JOIN payments p ON p.company_id = r.company_id AND p.id = r.payment_id
        WHERE r.company_id = NEW.company_id AND r.document_id = NEW.document_id
            AND p.direction = (SELECT direction FROM payments WHERE company_id = NEW.company_id AND id = NEW.payment_id)
    )
) > CASE NEW.document_type
    WHEN 'expense' THEN (SELECT withholding_satang FROM expenses WHERE company_id = NEW.company_id AND id = NEW.document_id)
    ELSE (SELECT withholding_satang FROM sales_documents WHERE company_id = NEW.company_id AND id = NEW.document_id)
END
BEGIN
    SELECT RAISE(ABORT, 'confirmed withholding exceeds document settlement bound');
END;

INSERT INTO numbering_policies (
    id, company_id, document_type, prefix, period_rule, next_value, format, format_version, version, created_at, updated_at
)
SELECT 'num_' || lower(hex(randomblob(16))), company_id, 'credit_note', 'CN', 'monthly', 1,
       'prefix-period-sequence', 1, 1, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
FROM company_profiles;
INSERT INTO numbering_policies (
    id, company_id, document_type, prefix, period_rule, next_value, format, format_version, version, created_at, updated_at
)
SELECT 'num_' || lower(hex(randomblob(16))), company_id, 'debit_note', 'DN', 'monthly', 1,
       'prefix-period-sequence', 1, 1, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
FROM company_profiles;
