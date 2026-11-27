ALTER TABLE sales_documents ADD COLUMN receipt_outstanding_cash_satang INTEGER CHECK (receipt_outstanding_cash_satang >= 0);
ALTER TABLE sales_documents ADD COLUMN receipt_outstanding_withholding_satang INTEGER CHECK (receipt_outstanding_withholding_satang >= 0);

WITH normalized_receipts AS (
    SELECT company_id, id,
        substr(issued_at, 1, 19) || '.' || substr(
            CASE
                WHEN instr(issued_at, '.') = 0 THEN ''
                ELSE substr(issued_at, 21, length(issued_at) - 21)
            END || '000000000', 1, 9
        ) AS issued_at
    FROM sales_documents
    WHERE type = 'receipt' AND issued_at IS NOT NULL
),
normalized_allocations AS (
    SELECT a.company_id, a.document_id, a.cash_satang, a.confirmed_withholding_satang,
        substr(a.allocated_at, 1, 19) || '.' || substr(
            CASE
                WHEN instr(a.allocated_at, '.') = 0 THEN ''
                ELSE substr(a.allocated_at, 21, length(a.allocated_at) - 21)
            END || '000000000', 1, 9
        ) AS allocated_at
    FROM payment_allocations a
    JOIN payments p ON p.company_id = a.company_id AND p.id = a.payment_id
    WHERE a.document_type = 'invoice' AND p.direction = 'incoming'
),
normalized_reversals AS (
    SELECT r.company_id, r.document_id, r.cash_satang, r.confirmed_withholding_satang,
        substr(pr.reversed_at, 1, 19) || '.' || substr(
            CASE
                WHEN instr(pr.reversed_at, '.') = 0 THEN ''
                ELSE substr(pr.reversed_at, 21, length(pr.reversed_at) - 21)
            END || '000000000', 1, 9
        ) AS reversed_at
    FROM payment_reversal_allocations r
    JOIN payment_reversals pr ON pr.company_id = r.company_id AND pr.id = r.reversal_id
    JOIN payments p ON p.company_id = r.company_id AND p.id = r.payment_id
    WHERE p.direction = 'incoming'
)
UPDATE sales_documents AS receipt
SET receipt_outstanding_cash_satang = (
    SELECT invoice.gross_satang - invoice.withholding_satang - COALESCE((
        SELECT SUM(cash_satang) FROM (
            SELECT a.cash_satang FROM normalized_allocations a
            JOIN normalized_receipts cutoff ON cutoff.company_id = receipt.company_id AND cutoff.id = receipt.id
            WHERE a.company_id = invoice.company_id AND a.document_id = invoice.id AND a.allocated_at <= cutoff.issued_at
            UNION ALL
            SELECT r.cash_satang FROM normalized_reversals r
            JOIN normalized_receipts cutoff ON cutoff.company_id = receipt.company_id AND cutoff.id = receipt.id
            WHERE r.company_id = invoice.company_id AND r.document_id = invoice.id AND r.reversed_at <= cutoff.issued_at
        )
    ), 0)
    FROM sales_documents invoice
    WHERE invoice.company_id = receipt.company_id AND invoice.id = receipt.source_invoice_id
),
receipt_outstanding_withholding_satang = (
    SELECT invoice.withholding_satang - COALESCE((
        SELECT SUM(confirmed_withholding_satang) FROM (
            SELECT a.confirmed_withholding_satang FROM normalized_allocations a
            JOIN normalized_receipts cutoff ON cutoff.company_id = receipt.company_id AND cutoff.id = receipt.id
            WHERE a.company_id = invoice.company_id AND a.document_id = invoice.id AND a.allocated_at <= cutoff.issued_at
            UNION ALL
            SELECT r.confirmed_withholding_satang FROM normalized_reversals r
            JOIN normalized_receipts cutoff ON cutoff.company_id = receipt.company_id AND cutoff.id = receipt.id
            WHERE r.company_id = invoice.company_id AND r.document_id = invoice.id AND r.reversed_at <= cutoff.issued_at
        )
    ), 0)
    FROM sales_documents invoice
    WHERE invoice.company_id = receipt.company_id AND invoice.id = receipt.source_invoice_id
)
WHERE receipt.type = 'receipt' AND receipt.issued_at IS NOT NULL;
