package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"time"

	"agentaccount/money"
	"agentaccount/sales"
)

func (s *Store) ReceiptPaymentSnapshots(ctx context.Context, companyID, invoiceID string, allocationIDs []string) ([]sales.PaymentSnapshot, error) {
	return receiptPaymentSnapshots(ctx, s.db, companyID, invoiceID, allocationIDs)
}

func receiptPaymentSnapshots(ctx context.Context, q querier, companyID, invoiceID string, allocationIDs []string) ([]sales.PaymentSnapshot, error) {
	var sourceType, sourceStatus string
	err := q.QueryRowContext(ctx, `SELECT type, status FROM sales_documents WHERE company_id = ? AND id = ?`, companyID, invoiceID).Scan(&sourceType, &sourceStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, sales.NewValidationError(-1, "source_invoice_id", fmt.Errorf("%w: source must be a same-company issued invoice", sales.ErrInvalid))
	}
	if err != nil {
		return nil, err
	}
	if sourceType != string(sales.TypeInvoice) || sourceStatus != string(sales.StatusIssued) {
		return nil, sales.NewValidationError(-1, "source_invoice_id", fmt.Errorf("%w: source must be a same-company issued invoice", sales.ErrInvalid))
	}
	result := make([]sales.PaymentSnapshot, len(allocationIDs))
	for i, allocationID := range allocationIDs {
		var paymentDate string
		var cash, withholding int64
		err := q.QueryRowContext(ctx, `SELECT a.id, p.id, p.payment_date, p.method, p.payment_account_id, p.reference,
			a.cash_satang + COALESCE((SELECT SUM(r.cash_satang) FROM payment_reversal_allocations r
				WHERE r.company_id = a.company_id AND r.payment_id = a.payment_id AND r.allocation_id = a.id), 0),
			a.confirmed_withholding_satang + COALESCE((SELECT SUM(r.confirmed_withholding_satang) FROM payment_reversal_allocations r
				WHERE r.company_id = a.company_id AND r.payment_id = a.payment_id AND r.allocation_id = a.id), 0),
			a.withholding_reference
			FROM payment_allocations a JOIN payments p ON p.company_id = a.company_id AND p.id = a.payment_id
			WHERE a.company_id = ? AND a.id = ? AND a.document_type = 'invoice' AND a.document_id = ?
				AND p.direction = 'incoming' AND p.kind = 'cash_payment'`, companyID, allocationID, invoiceID).Scan(
			&result[i].AllocationID, &result[i].PaymentID, &paymentDate, &result[i].Method, &result[i].PaymentAccountID,
			&result[i].PaymentReference, &cash, &withholding, &result[i].WithholdingReference)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sales.NewValidationError(i, "payment_allocations", fmt.Errorf("%w: allocation must be an actual incoming payment allocation with a remaining amount for the source invoice", sales.ErrInvalid))
		}
		if err != nil {
			return nil, err
		}
		result[i].PaymentDate, err = time.Parse("2006-01-02", paymentDate)
		if err != nil {
			return nil, err
		}
		result[i].Cash, result[i].ConfirmedWithholding = money.THB(cash), money.THB(withholding)
	}
	return result, nil
}

func validateFiscalSaleTx(ctx context.Context, tx *sql.Tx, record sales.Document) error {
	if record.Type != sales.TypeReceipt && record.Type != sales.TypeTaxInvoice {
		return nil
	}
	var sourceType, sourceStatus, sourceNumber string
	var sourceIssuedAt sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT type, status, number, issued_at FROM sales_documents WHERE company_id = ? AND id = ?`,
		record.CompanyID, record.SourceInvoiceID).Scan(&sourceType, &sourceStatus, &sourceNumber, &sourceIssuedAt)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (sourceType != string(sales.TypeInvoice) || sourceStatus != string(sales.StatusIssued) || sourceNumber != record.SourceInvoiceNumber || sourceIssuedAt.String != nullableTimeString(record.SourceInvoiceIssuedAt))) {
		return sales.NewValidationError(-1, "source_invoice_id", fmt.Errorf("%w: source invoice or its frozen identity is invalid", sales.ErrInvalid))
	}
	if err != nil {
		return err
	}
	if record.Type == sales.TypeTaxInvoice {
		return nil
	}
	ids := make([]string, len(record.PaymentSnapshots))
	for i, payment := range record.PaymentSnapshots {
		ids[i] = payment.AllocationID
	}
	current, err := receiptPaymentSnapshots(ctx, tx, record.CompanyID, record.SourceInvoiceID, ids)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(current, record.PaymentSnapshots) {
		return sales.NewValidationError(-1, "payment_allocations", fmt.Errorf("%w: payment allocation snapshot does not match stored payment history", sales.ErrInvalid))
	}
	return nil
}

func insertReceiptAllocations(ctx context.Context, tx *sql.Tx, record sales.Document) error {
	for i, payment := range record.PaymentSnapshots {
		if _, err := tx.ExecContext(ctx, `INSERT INTO sales_receipt_allocations (
			company_id, receipt_id, allocation_index, allocation_id, payment_id, payment_date, method, payment_account_id,
			payment_reference, cash_satang, confirmed_withholding_satang, withholding_reference
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, record.CompanyID, record.ID, i, payment.AllocationID, payment.PaymentID,
			dateString(payment.PaymentDate), payment.Method, payment.PaymentAccountID, payment.PaymentReference,
			payment.Cash.Satang(), payment.ConfirmedWithholding.Satang(), payment.WithholdingReference); err != nil {
			return err
		}
	}
	return nil
}

func readReceiptAllocations(ctx context.Context, q querier, companyID, receiptID string) ([]sales.PaymentSnapshot, error) {
	rows, err := q.QueryContext(ctx, `SELECT allocation_id, payment_id, payment_date, method, payment_account_id, payment_reference,
		cash_satang, confirmed_withholding_satang, withholding_reference FROM sales_receipt_allocations
		WHERE company_id = ? AND receipt_id = ? ORDER BY allocation_index`, companyID, receiptID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []sales.PaymentSnapshot
	for rows.Next() {
		var payment sales.PaymentSnapshot
		var paymentDate string
		var cash, withholding int64
		if err := rows.Scan(&payment.AllocationID, &payment.PaymentID, &paymentDate, &payment.Method, &payment.PaymentAccountID,
			&payment.PaymentReference, &cash, &withholding, &payment.WithholdingReference); err != nil {
			return nil, err
		}
		if payment.PaymentDate, err = time.Parse("2006-01-02", paymentDate); err != nil {
			return nil, err
		}
		payment.Cash, payment.ConfirmedWithholding = money.THB(cash), money.THB(withholding)
		result = append(result, payment)
	}
	return result, rows.Err()
}
