CREATE TABLE company_profiles (
    company_id TEXT PRIMARY KEY,
    legal_name TEXT NOT NULL,
    address TEXT NOT NULL,
    tax_id TEXT NOT NULL,
    branch TEXT NOT NULL,
    output_language TEXT NOT NULL,
    include_signature INTEGER NOT NULL DEFAULT 0,
    include_stamp INTEGER NOT NULL DEFAULT 0
);

INSERT INTO company_profiles (
    company_id, legal_name, address, tax_id, branch, output_language, include_signature, include_stamp
) VALUES (
    'company-demo-th', 'Demo Company Co., Ltd.', '123 Fictional Road, Bangkok',
    '0105550000000', '00000', 'en', 1, 1
);

CREATE TABLE numbering_policies (
    company_id TEXT NOT NULL,
    document_type TEXT NOT NULL,
    prefix TEXT NOT NULL,
    period_rule TEXT NOT NULL CHECK (period_rule IN ('monthly', 'yearly')),
    next_value INTEGER NOT NULL CHECK (next_value > 0),
    format TEXT NOT NULL,
    version INTEGER NOT NULL CHECK (version > 0),
    PRIMARY KEY (company_id, document_type),
    FOREIGN KEY (company_id) REFERENCES company_profiles(company_id)
);

INSERT INTO numbering_policies (
    company_id, document_type, prefix, period_rule, next_value, format, version
) VALUES (
    'company-demo-th', 'purchase_order', 'PO', 'monthly', 1, 'prefix-period-sequence', 1
);
