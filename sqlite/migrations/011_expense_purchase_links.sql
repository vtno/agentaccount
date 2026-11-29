CREATE TABLE expense_purchase_links (
    company_id TEXT NOT NULL,
    expense_id TEXT NOT NULL,
    purchase_order_id TEXT NOT NULL,
    relation_type TEXT NOT NULL CHECK (relation_type = 'fulfills'),
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (company_id, expense_id),
    FOREIGN KEY (company_id, expense_id) REFERENCES expenses(company_id, id) ON DELETE CASCADE,
    FOREIGN KEY (company_id, purchase_order_id) REFERENCES purchase_orders(company_id, id)
);

CREATE INDEX expense_purchase_links_order ON expense_purchase_links(company_id, purchase_order_id);
