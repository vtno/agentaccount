package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"agentaccount/accounting"
	"agentaccount/document"
	"agentaccount/money"
	"agentaccount/payment"
	"agentaccount/sales"
)

func (s *Store) IncomingPaymentTarget(ctx context.Context, companyID, invoiceID string) (payment.Target, error) {
	return incomingPaymentTarget(ctx, s.db, companyID, invoiceID)
}

func (s *Store) IncomingPaymentSettlementTarget(ctx context.Context, companyID, invoiceID string) (payment.Target, error) {
	return incomingPaymentSettlementTarget(ctx, s.db, companyID, invoiceID)
}

func incomingPaymentTarget(ctx context.Context, q querier, companyID, invoiceID string) (payment.Target, error) {
	return incomingPaymentTargetMode(ctx, q, companyID, invoiceID, false)
}

func incomingPaymentSettlementTarget(ctx context.Context, q querier, companyID, invoiceID string) (payment.Target, error) {
	return incomingPaymentTargetMode(ctx, q, companyID, invoiceID, true)
}

func incomingPaymentTargetMode(ctx context.Context, q querier, companyID, invoiceID string, historical bool) (payment.Target, error) {
	var documentType, status string
	var issuedAt sql.NullString
	var gross, withholding int64
	err := q.QueryRowContext(ctx, `SELECT type, status, issued_at, gross_satang, withholding_satang FROM sales_documents
		WHERE company_id = ? AND id = ?`, companyID, invoiceID).Scan(&documentType, &status, &issuedAt, &gross, &withholding)
	if errors.Is(err, sql.ErrNoRows) {
		return payment.Target{}, accounting.ErrNotFound
	}
	if err != nil {
		return payment.Target{}, err
	}
	issued := documentType == string(sales.TypeInvoice) && status == string(sales.StatusIssued)
	if historical && documentType == string(sales.TypeInvoice) && status == string(sales.StatusVoid) && issuedAt.Valid {
		issued = true
	}
	target := payment.Target{
		Document: document.Ref{ID: invoiceID, CompanyID: companyID, Type: document.Type(documentType)},
		Issued:   issued, Gross: money.THB(gross), ExpectedWithholding: money.THB(withholding),
	}
	var cash, confirmed int64
	err = q.QueryRowContext(ctx, `SELECT COALESCE(SUM(cash_satang), 0), COALESCE(SUM(confirmed_withholding_satang), 0) FROM (
		SELECT a.cash_satang, a.confirmed_withholding_satang FROM payment_allocations a
		JOIN payments p ON p.company_id = a.company_id AND p.id = a.payment_id
		WHERE a.company_id = ? AND a.document_type = 'invoice' AND a.document_id = ? AND p.direction = 'incoming'
		UNION ALL
		SELECT r.cash_satang, r.confirmed_withholding_satang FROM payment_reversal_allocations r
		JOIN payments p ON p.company_id = r.company_id AND p.id = r.payment_id
		WHERE r.company_id = ? AND r.document_id = ? AND p.direction = 'incoming'
	)`, companyID, invoiceID, companyID, invoiceID).Scan(&cash, &confirmed)
	if err != nil {
		return payment.Target{}, err
	}
	target.PriorCash, target.PriorConfirmedWithholding = money.THB(cash), money.THB(confirmed)
	return target, nil
}

func (s *Store) IncomingPaymentHistory(ctx context.Context, companyID, invoiceID string) ([]payment.Payment, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id FROM payments p WHERE p.company_id = ? AND p.direction = 'incoming' AND EXISTS (
		SELECT 1 FROM payment_allocations a WHERE a.company_id = p.company_id AND a.payment_id = p.id
			AND a.document_type = 'invoice' AND a.document_id = ?
	) ORDER BY p.payment_date, p.id`, companyID, invoiceID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	result := make([]payment.Payment, 0, len(ids))
	for _, id := range ids {
		record, err := s.Payment(ctx, companyID, id)
		if err != nil {
			return nil, err
		}
		result = append(result, record)
	}
	return result, nil
}
