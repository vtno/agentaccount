ALTER TABLE sales_documents ADD COLUMN receipt_outstanding_cash_satang INTEGER CHECK (receipt_outstanding_cash_satang >= 0);
ALTER TABLE sales_documents ADD COLUMN receipt_outstanding_withholding_satang INTEGER CHECK (receipt_outstanding_withholding_satang >= 0);

UPDATE sales_documents AS receipt
SET receipt_outstanding_cash_satang = (
    SELECT invoice.gross_satang - invoice.withholding_satang - COALESCE((
        SELECT SUM(cash_satang) FROM (
            SELECT a.cash_satang FROM payment_allocations a
            JOIN payments p ON p.company_id = a.company_id AND p.id = a.payment_id
            WHERE a.company_id = invoice.company_id AND a.document_type = 'invoice' AND a.document_id = invoice.id AND p.direction = 'incoming'
                AND a.allocated_at <= receipt.issued_at
            UNION ALL
            SELECT r.cash_satang FROM payment_reversal_allocations r
            JOIN payment_reversals pr ON pr.company_id = r.company_id AND pr.id = r.reversal_id
            JOIN payments p ON p.company_id = r.company_id AND p.id = r.payment_id
            WHERE r.company_id = invoice.company_id AND r.document_id = invoice.id AND p.direction = 'incoming'
                AND pr.reversed_at <= receipt.issued_at
        )
    ), 0)
    FROM sales_documents invoice
    WHERE invoice.company_id = receipt.company_id AND invoice.id = receipt.source_invoice_id
),
receipt_outstanding_withholding_satang = (
    SELECT invoice.withholding_satang - COALESCE((
        SELECT SUM(confirmed_withholding_satang) FROM (
            SELECT a.confirmed_withholding_satang FROM payment_allocations a
            JOIN payments p ON p.company_id = a.company_id AND p.id = a.payment_id
            WHERE a.company_id = invoice.company_id AND a.document_type = 'invoice' AND a.document_id = invoice.id AND p.direction = 'incoming'
                AND a.allocated_at <= receipt.issued_at
            UNION ALL
            SELECT r.confirmed_withholding_satang FROM payment_reversal_allocations r
            JOIN payment_reversals pr ON pr.company_id = r.company_id AND pr.id = r.reversal_id
            JOIN payments p ON p.company_id = r.company_id AND p.id = r.payment_id
            WHERE r.company_id = invoice.company_id AND r.document_id = invoice.id AND p.direction = 'incoming'
                AND pr.reversed_at <= receipt.issued_at
        )
    ), 0)
    FROM sales_documents invoice
    WHERE invoice.company_id = receipt.company_id AND invoice.id = receipt.source_invoice_id
)
WHERE receipt.type = 'receipt' AND receipt.issued_at IS NOT NULL;
