CREATE TABLE contacts (
    id TEXT NOT NULL UNIQUE,
    company_id TEXT NOT NULL,
    role TEXT NOT NULL CHECK (role IN ('customer', 'supplier', 'both')),
    legal_name TEXT NOT NULL,
    display_name TEXT NOT NULL,
    tax_id TEXT NOT NULL,
    branch TEXT NOT NULL,
    address TEXT NOT NULL,
    email TEXT NOT NULL,
    phone TEXT NOT NULL,
    default_payment_terms TEXT NOT NULL,
    version INTEGER NOT NULL CHECK (version > 0),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (company_id, id)
);

CREATE INDEX contacts_company_name ON contacts(company_id, display_name, legal_name, id);
