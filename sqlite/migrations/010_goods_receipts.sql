CREATE TABLE goods_receipts (
    id TEXT NOT NULL UNIQUE,
    company_id TEXT NOT NULL,
    purchase_order_id TEXT NOT NULL,
    version INTEGER NOT NULL CHECK (version > 0),
    status TEXT NOT NULL CHECK (status IN ('received')),
    supplier_id TEXT NOT NULL,
    supplier_legal_name TEXT NOT NULL,
    supplier_tax_id TEXT NOT NULL,
    supplier_branch TEXT NOT NULL,
    supplier_address TEXT NOT NULL,
    receipt_date TEXT NOT NULL CHECK (receipt_date != ''),
    warehouse TEXT NOT NULL,
    note TEXT NOT NULL,
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (company_id, id),
    UNIQUE (company_id, id, purchase_order_id),
    FOREIGN KEY (company_id, purchase_order_id) REFERENCES purchase_orders(company_id, id)
);
CREATE INDEX goods_receipt_company_order_date ON goods_receipts(company_id, purchase_order_id, created_at, id);

CREATE TABLE goods_receipt_lines (
    company_id TEXT NOT NULL,
    goods_receipt_id TEXT NOT NULL,
    purchase_order_id TEXT NOT NULL,
    line_number INTEGER NOT NULL CHECK (line_number > 0),
    quantity TEXT NOT NULL CHECK (CAST(quantity AS NUMERIC) > 0),
    warehouse TEXT NOT NULL,
    PRIMARY KEY (company_id, goods_receipt_id, line_number),
    FOREIGN KEY (company_id, goods_receipt_id, purchase_order_id)
        REFERENCES goods_receipts(company_id, id, purchase_order_id) ON DELETE CASCADE,
    FOREIGN KEY (company_id, purchase_order_id, line_number)
        REFERENCES purchase_order_lines(company_id, purchase_order_id, line_number)
);
CREATE INDEX goods_receipt_line_order ON goods_receipt_lines(company_id, purchase_order_id, line_number, goods_receipt_id);
