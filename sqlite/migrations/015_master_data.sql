CREATE TABLE items (
    id TEXT NOT NULL UNIQUE,
    company_id TEXT NOT NULL,
    description TEXT NOT NULL,
    unit TEXT NOT NULL,
    default_sell_price_satang INTEGER NOT NULL CHECK (default_sell_price_satang >= 0),
    default_purchase_price_satang INTEGER NOT NULL CHECK (default_purchase_price_satang >= 0),
    default_vat_treatment TEXT NOT NULL CHECK (default_vat_treatment IN ('none', 'excluded', 'included')),
    stock_tracked INTEGER NOT NULL CHECK (stock_tracked IN (0, 1)),
    version INTEGER NOT NULL CHECK (version > 0),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (company_id, id)
);
CREATE INDEX items_company_description ON items(company_id, description, id);

CREATE TABLE projects (
    id TEXT NOT NULL UNIQUE,
    company_id TEXT NOT NULL,
    name TEXT NOT NULL,
    code TEXT NOT NULL,
    active INTEGER NOT NULL CHECK (active IN (0, 1)),
    version INTEGER NOT NULL CHECK (version > 0),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (company_id, id)
);
CREATE INDEX projects_company_name ON projects(company_id, name, code, id);

CREATE TABLE categories (
    id TEXT NOT NULL UNIQUE,
    company_id TEXT NOT NULL,
    name TEXT NOT NULL,
    code TEXT NOT NULL,
    account_mapping TEXT NOT NULL,
    active INTEGER NOT NULL CHECK (active IN (0, 1)),
    mapping_valid_from TEXT NOT NULL,
    mapping_valid_to TEXT NOT NULL,
    version INTEGER NOT NULL CHECK (version > 0),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (company_id, id)
);
CREATE INDEX categories_company_name ON categories(company_id, name, code, id);

CREATE TABLE payment_accounts (
    id TEXT NOT NULL UNIQUE,
    company_id TEXT NOT NULL,
    display_name TEXT NOT NULL,
    method_type TEXT NOT NULL CHECK (method_type IN ('cash', 'bank', 'other')),
    bank_details TEXT NOT NULL,
    version INTEGER NOT NULL CHECK (version > 0),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (company_id, id)
);
CREATE INDEX payment_accounts_company_name ON payment_accounts(company_id, display_name, id);
