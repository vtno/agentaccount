ALTER TABLE expense_lines ADD COLUMN unit_price_set INTEGER NOT NULL DEFAULT 0;
ALTER TABLE expense_lines ADD COLUMN vat_rate_set INTEGER NOT NULL DEFAULT 0;

UPDATE expense_lines SET unit_price_set = 1
WHERE unit_price_satang != 0 OR EXISTS (
    SELECT 1 FROM expenses
    WHERE expenses.company_id = expense_lines.company_id
      AND expenses.id = expense_lines.expense_id
      AND expenses.status IN ('submitted', 'approved')
);

UPDATE expense_lines SET vat_rate_set = 1
WHERE vat_rate_bp != 0 OR EXISTS (
    SELECT 1 FROM expenses
    WHERE expenses.company_id = expense_lines.company_id
      AND expenses.id = expense_lines.expense_id
      AND expenses.status IN ('submitted', 'approved')
);
