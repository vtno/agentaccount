package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"agentaccount/accounting"
	"agentaccount/document"
	"agentaccount/expense"
	"agentaccount/money"
	"agentaccount/payment"
)

func (s *Store) PaymentTarget(ctx context.Context, companyID, expenseID string) (payment.Target, error) {
	return paymentTarget(ctx, s.db, companyID, expenseID)
}

func paymentTarget(ctx context.Context, q querier, companyID, expenseID string) (payment.Target, error) {
	var target payment.Target
	var status expense.Status
	var gross, withholding int64
	err := q.QueryRowContext(ctx, `SELECT status, gross_satang, withholding_satang FROM expenses WHERE company_id = ? AND id = ?`, companyID, expenseID).
		Scan(&status, &gross, &withholding)
	if errors.Is(err, sql.ErrNoRows) {
		return payment.Target{}, accounting.ErrNotFound
	}
	if err != nil {
		return payment.Target{}, err
	}
	target = payment.Target{
		Document: document.Ref{ID: expenseID, CompanyID: companyID, Type: document.TypeExpense},
		Approved: status == expense.StatusApproved, Gross: money.THB(gross), ExpectedWithholding: money.THB(withholding),
	}
	var cash, confirmed int64
	err = q.QueryRowContext(ctx, `SELECT COALESCE(SUM(cash_satang), 0), COALESCE(SUM(confirmed_withholding_satang), 0) FROM (
		SELECT a.cash_satang, a.confirmed_withholding_satang FROM payment_allocations a
		JOIN payments p ON p.company_id = a.company_id AND p.id = a.payment_id
		WHERE a.company_id = ? AND a.document_type = 'expense' AND a.document_id = ? AND p.direction IN ('outgoing', '')
		UNION ALL
		SELECT r.cash_satang, r.confirmed_withholding_satang FROM payment_reversal_allocations r
		JOIN payments p ON p.company_id = r.company_id AND p.id = r.payment_id
		WHERE r.company_id = ? AND r.document_id = ? AND p.direction IN ('outgoing', '')
	)`, companyID, expenseID, companyID, expenseID).Scan(&cash, &confirmed)
	if err != nil {
		return payment.Target{}, err
	}
	target.PriorCash, target.PriorConfirmedWithholding = money.THB(cash), money.THB(confirmed)
	return target, nil
}

func (s *Store) Payment(ctx context.Context, companyID, id string) (payment.Payment, error) {
	return readPayment(ctx, s.db, companyID, id)
}

func readPayment(ctx context.Context, q querier, companyID, id string) (payment.Payment, error) {
	var record payment.Payment
	var kind, direction, paymentDate, createdAt string
	var cash int64
	err := q.QueryRowContext(ctx, `SELECT id, company_id, kind, direction, payment_date, method, payment_account_id, reference, cash_satang,
		idempotency_key, created_by, created_at FROM payments WHERE company_id = ? AND id = ?`, companyID, id).
		Scan(&record.ID, &record.CompanyID, &kind, &direction, &paymentDate, &record.Method, &record.PaymentAccountID, &record.Reference, &cash,
			&record.IdempotencyKey, &record.CreatedBy, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return payment.Payment{}, accounting.ErrNotFound
	}
	if err != nil {
		return payment.Payment{}, err
	}
	record.Kind, record.Direction, record.Cash = payment.Kind(kind), payment.Direction(direction), money.THB(cash)
	if record.PaymentDate, err = time.Parse("2006-01-02", paymentDate); err != nil {
		return payment.Payment{}, err
	}
	if record.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt); err != nil {
		return payment.Payment{}, err
	}
	rows, err := q.QueryContext(ctx, `SELECT id, document_id, document_type, allocated_at, cash_satang, confirmed_withholding_satang, withholding_reference
		FROM payment_allocations WHERE company_id = ? AND payment_id = ? ORDER BY allocation_index`, companyID, id)
	if err != nil {
		return payment.Payment{}, err
	}
	record.Allocations, err = scanPaymentAllocations(rows, companyID)
	if err != nil {
		return payment.Payment{}, err
	}
	var reversal payment.Reversal
	var reversedAt string
	err = q.QueryRowContext(ctx, `SELECT id, payment_id, company_id, actor_id, reversed_at, reason FROM payment_reversals
		WHERE company_id = ? AND payment_id = ?`, companyID, id).
		Scan(&reversal.ID, &reversal.PaymentID, &reversal.CompanyID, &reversal.ActorID, &reversedAt, &reversal.Reason)
	if err == nil {
		if reversal.ReversedAt, err = time.Parse(time.RFC3339Nano, reversedAt); err != nil {
			return payment.Payment{}, err
		}
		rows, err := q.QueryContext(ctx, `SELECT r.allocation_id, r.document_id, a.document_type, r.allocated_at, r.cash_satang, r.confirmed_withholding_satang, r.withholding_reference
			FROM payment_reversal_allocations r JOIN payment_allocations a ON a.company_id = r.company_id AND a.payment_id = r.payment_id AND a.id = r.allocation_id
			WHERE r.company_id = ? AND r.payment_id = ? ORDER BY r.allocation_index`, companyID, id)
		if err != nil {
			return payment.Payment{}, err
		}
		reversal.Allocations, err = scanPaymentAllocations(rows, companyID)
		if err != nil {
			return payment.Payment{}, err
		}
		record.Reversal = &reversal
	} else if !errors.Is(err, sql.ErrNoRows) {
		return payment.Payment{}, err
	}
	return record, nil
}

func scanPaymentAllocations(rows *sql.Rows, companyID string) ([]payment.Allocation, error) {
	defer rows.Close()
	var result []payment.Allocation
	for rows.Next() {
		var allocation payment.Allocation
		var allocatedAt string
		var cash, withholding int64
		if err := rows.Scan(&allocation.ID, &allocation.Document.ID, &allocation.Document.Type, &allocatedAt, &cash, &withholding, &allocation.WithholdingReference); err != nil {
			return nil, err
		}
		var err error
		if allocation.AllocatedAt, err = time.Parse(time.RFC3339Nano, allocatedAt); err != nil {
			return nil, err
		}
		allocation.Document.CompanyID = companyID
		allocation.Cash, allocation.ConfirmedWithholding = money.THB(cash), money.THB(withholding)
		result = append(result, allocation)
	}
	return result, rows.Err()
}

func (s *Store) PaymentHistory(ctx context.Context, companyID, expenseID string) ([]payment.Payment, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id FROM payments p WHERE p.company_id = ? AND p.direction IN ('outgoing', '') AND EXISTS (
		SELECT 1 FROM payment_allocations a WHERE a.company_id = p.company_id AND a.payment_id = p.id AND a.document_type = 'expense' AND a.document_id = ?
	) ORDER BY p.payment_date, p.id`, companyID, expenseID)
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

func (s *Store) FindIdempotentPayment(ctx context.Context, companyID string, key accounting.Idempotency) (payment.Payment, bool, error) {
	if key.Key == "" {
		return payment.Payment{}, false, nil
	}
	var fingerprint, recordID string
	err := s.db.QueryRowContext(ctx, `SELECT fingerprint, record_id FROM idempotency_keys WHERE company_id = ? AND key = ?`, companyID, key.Key).
		Scan(&fingerprint, &recordID)
	if errors.Is(err, sql.ErrNoRows) {
		return payment.Payment{}, false, nil
	}
	if err != nil {
		return payment.Payment{}, false, err
	}
	if fingerprint != key.Fingerprint {
		return payment.Payment{}, false, accounting.ErrIdempotencyConflict
	}
	record, err := s.Payment(ctx, companyID, recordID)
	return record, err == nil, err
}

func (s *Store) RecordPayment(ctx context.Context, record payment.Payment, targets []payment.Target, entry accounting.RegistryEntry, event accounting.PaymentAuditEvent, key accounting.Idempotency) (payment.Payment, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return payment.Payment{}, err
	}
	defer tx.Rollback()
	if replay, ok, err := replayPaymentTx(ctx, tx, record.CompanyID, key); err != nil || ok {
		return replay, err
	}
	if err := validatePaymentTargetsTx(ctx, tx, record.CompanyID, targets, false); err != nil {
		return payment.Payment{}, err
	}
	if err := validatePaymentAccountTx(ctx, tx, record); err != nil {
		return payment.Payment{}, err
	}
	if record.Reversal != nil {
		return payment.Payment{}, fmt.Errorf("%w: a new payment cannot already be reversed", payment.ErrInvalid)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO payments (id, company_id, revision, status, kind, direction, payment_date, method,
		payment_account_id, reference, cash_satang, idempotency_key, created_by, created_at) VALUES (?, ?, 1, 'recorded', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		record.ID, record.CompanyID, record.Kind, record.Direction, dateString(record.PaymentDate), record.Method, record.PaymentAccountID, record.Reference,
		record.Cash.Satang(), record.IdempotencyKey, record.CreatedBy, timeString(record.CreatedAt)); err != nil {
		return payment.Payment{}, paymentConstraintError(err)
	}
	for i, allocation := range record.Allocations {
		if _, err := tx.ExecContext(ctx, `INSERT INTO payment_allocations (id, company_id, payment_id, document_id, document_type, allocation_index,
			allocated_at, cash_satang, confirmed_withholding_satang, withholding_reference) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			allocation.ID, record.CompanyID, record.ID, allocation.Document.ID, allocation.Document.Type, i, timeString(allocation.AllocatedAt),
			allocation.Cash.Satang(), allocation.ConfirmedWithholding.Satang(), allocation.WithholdingReference); err != nil {
			return payment.Payment{}, paymentConstraintError(err)
		}
	}
	if err := registerTx(ctx, tx, entry); err != nil {
		return payment.Payment{}, err
	}
	if err := paymentAuditTx(ctx, tx, event); err != nil {
		return payment.Payment{}, err
	}
	if err := paymentIdempotencyTx(ctx, tx, record.CompanyID, record.ID, record.CreatedAt, key); err != nil {
		if errors.Is(err, accounting.ErrConflict) && key.Key != "" {
			tx.Rollback()
			replayed, _, replayErr := replayPaymentTx(ctx, s.db, record.CompanyID, key)
			if replayErr == nil {
				return replayed, nil
			}
			return payment.Payment{}, replayErr
		}
		return payment.Payment{}, err
	}
	if err := tx.Commit(); err != nil {
		return payment.Payment{}, err
	}
	return cloneStoredPayment(record), nil
}

func (s *Store) ReversePayment(ctx context.Context, record payment.Payment, targets []payment.Target, entry accounting.RegistryEntry, event accounting.PaymentAuditEvent, key accounting.Idempotency) (payment.Payment, error) {
	if record.Reversal == nil {
		return payment.Payment{}, fmt.Errorf("%w: reversal is required", payment.ErrInvalid)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return payment.Payment{}, err
	}
	defer tx.Rollback()
	if replay, ok, err := replayPaymentTx(ctx, tx, record.CompanyID, key); err != nil || ok {
		return replay, err
	}
	current, err := readPayment(ctx, tx, record.CompanyID, record.ID)
	if err != nil {
		return payment.Payment{}, err
	}
	if current.Reversal != nil {
		return payment.Payment{}, payment.ErrAlreadyReversed
	}
	if err := validatePaymentTargetsTx(ctx, tx, record.CompanyID, targets, true); err != nil {
		return payment.Payment{}, err
	}
	reversal := *record.Reversal
	if err := validateReversalEffectsTx(ctx, tx, current, reversal); err != nil {
		return payment.Payment{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO payment_reversals (id, company_id, payment_id, actor_id, reversed_at, reason)
		VALUES (?, ?, ?, ?, ?, ?)`, reversal.ID, record.CompanyID, record.ID, reversal.ActorID, timeString(reversal.ReversedAt), reversal.Reason); err != nil {
		return payment.Payment{}, paymentConstraintError(err)
	}
	for i, allocation := range reversal.Allocations {
		if _, err := tx.ExecContext(ctx, `INSERT INTO payment_reversal_allocations (company_id, payment_id, reversal_id, allocation_id,
			document_id, allocation_index, allocated_at, cash_satang, confirmed_withholding_satang, withholding_reference)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, record.CompanyID, record.ID, reversal.ID, allocation.ID, allocation.Document.ID,
			i, timeString(allocation.AllocatedAt), allocation.Cash.Satang(), allocation.ConfirmedWithholding.Satang(), allocation.WithholdingReference); err != nil {
			return payment.Payment{}, paymentConstraintError(err)
		}
	}
	result, err := tx.ExecContext(ctx, `UPDATE payments SET revision = 2, status = 'reversed' WHERE company_id = ? AND id = ? AND revision = 1 AND status = 'recorded'`, record.CompanyID, record.ID)
	if err != nil {
		return payment.Payment{}, err
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		return payment.Payment{}, accounting.ErrConflict
	}
	if err := registerTx(ctx, tx, entry); err != nil {
		return payment.Payment{}, err
	}
	if err := paymentAuditTx(ctx, tx, event); err != nil {
		return payment.Payment{}, err
	}
	if err := paymentIdempotencyTx(ctx, tx, record.CompanyID, record.ID, reversal.ReversedAt, key); err != nil {
		return payment.Payment{}, err
	}
	if err := tx.Commit(); err != nil {
		return payment.Payment{}, err
	}
	return cloneStoredPayment(record), nil
}

func validateReversalEffectsTx(ctx context.Context, tx *sql.Tx, current payment.Payment, reversal payment.Reversal) error {
	if len(reversal.Allocations) == 0 {
		return reversalValidationError(-1, "allocations", "at least one reversal allocation is required")
	}
	originals := make(map[string]payment.Allocation, len(current.Allocations))
	for _, allocation := range current.Allocations {
		originals[allocation.ID] = allocation
	}
	for i, effect := range reversal.Allocations {
		original, ok := originals[effect.ID]
		switch {
		case !ok:
			return reversalValidationError(i, "target", "reversal allocation does not reference an original allocation")
		case effect.Document != original.Document:
			return reversalValidationError(i, "target", "reversal allocation document does not match the original allocation")
		case effect.Cash > 0:
			return reversalValidationError(i, "cash", "reversal cash must not be positive")
		case effect.ConfirmedWithholding > 0:
			return reversalValidationError(i, "confirmed_withholding", "reversal withholding must not be positive")
		}
		var previousCash, previousWithholding int64
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(cash_satang), 0), COALESCE(SUM(confirmed_withholding_satang), 0)
			FROM payment_reversal_allocations WHERE company_id = ? AND payment_id = ? AND allocation_id = ?`,
			current.CompanyID, current.ID, effect.ID).Scan(&previousCash, &previousWithholding); err != nil {
			return err
		}
		totalCash, err := money.THB(previousCash).Add(effect.Cash)
		if err != nil {
			return payment.NewValidationError(i, "cash", err)
		}
		if totalCash < -original.Cash {
			return reversalValidationError(i, "cash", "reversed cash %s exceeds original allocation %s", totalCash, original.Cash)
		}
		totalWithholding, err := money.THB(previousWithholding).Add(effect.ConfirmedWithholding)
		if err != nil {
			return payment.NewValidationError(i, "confirmed_withholding", err)
		}
		if totalWithholding < -original.ConfirmedWithholding {
			return reversalValidationError(i, "confirmed_withholding", "reversed withholding %s exceeds original allocation %s", totalWithholding, original.ConfirmedWithholding)
		}
	}
	return nil
}

func reversalValidationError(allocation int, field, format string, args ...any) error {
	return payment.NewValidationError(allocation, field, fmt.Errorf("%w: %s", payment.ErrInvalid, fmt.Sprintf(format, args...)))
}

func validatePaymentTargetsTx(ctx context.Context, tx *sql.Tx, companyID string, targets []payment.Target, historicalInvoice bool) error {
	for _, expected := range targets {
		var current payment.Target
		var err error
		switch expected.Document.Type {
		case document.TypeExpense:
			current, err = paymentTarget(ctx, tx, companyID, expected.Document.ID)
		case document.TypeInvoice:
			if historicalInvoice {
				current, err = incomingPaymentSettlementTarget(ctx, tx, companyID, expected.Document.ID)
			} else {
				current, err = incomingPaymentTarget(ctx, tx, companyID, expected.Document.ID)
			}
		default:
			return payment.NewValidationError(-1, "target.type", fmt.Errorf("%w: unsupported payment target", payment.ErrInvalid))
		}
		if err != nil {
			return err
		}
		if current != expected {
			return accounting.ErrConflict
		}
	}
	return nil
}

func validatePaymentAccountTx(ctx context.Context, tx *sql.Tx, record payment.Payment) error {
	if record.PaymentAccountID == "" {
		return nil
	}
	if record.Direction != payment.DirectionIncoming {
		return payment.NewValidationError(-1, "payment_account_id", fmt.Errorf("%w: payment accounts are supported for incoming payments", payment.ErrInvalid))
	}
	var exists int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM payment_accounts WHERE company_id = ? AND id = ?`, record.CompanyID, record.PaymentAccountID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return payment.NewValidationError(-1, "payment_account_id", fmt.Errorf("%w: payment account must belong to the payment company", payment.ErrInvalid))
	}
	return err
}

func paymentConstraintError(err error) error {
	if strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return accounting.ErrConflict
	}
	return err
}

func paymentAuditTx(ctx context.Context, tx *sql.Tx, event accounting.PaymentAuditEvent) error {
	if err := validateSourceTx(ctx, tx, event.CompanyID, "payment", event.AggregateID); err != nil {
		return err
	}
	beforeJSON, err := json.Marshal(event.Before)
	if err != nil {
		return err
	}
	afterJSON, err := json.Marshal(event.After)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO audit_events (id, company_id, aggregate_type, aggregate_id, action, actor_user_id, agent_id,
		request_id, reason, before_status, before_version, before_document_number, after_status, after_version, after_document_number, occurred_at, before_json, after_json)
		VALUES (?, ?, 'payment', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, event.ID, event.CompanyID, event.AggregateID,
		event.Action, event.ActorUserID, event.AgentID, event.RequestID, event.Reason, event.Before.Status, event.Before.Revision,
		event.Before.Reference, event.After.Status, event.After.Revision, event.After.Reference, timeString(event.OccurredAt), beforeJSON, afterJSON)
	return err
}

func paymentIdempotencyTx(ctx context.Context, tx *sql.Tx, companyID, recordID string, createdAt time.Time, key accounting.Idempotency) error {
	if key.Key == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO idempotency_keys (company_id, key, fingerprint, record_id, created_at) VALUES (?, ?, ?, ?, ?)`,
		companyID, key.Key, key.Fingerprint, recordID, timeString(createdAt))
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return accounting.ErrConflict
	}
	return err
}

func replayPaymentTx(ctx context.Context, q querier, companyID string, key accounting.Idempotency) (payment.Payment, bool, error) {
	if key.Key == "" {
		return payment.Payment{}, false, nil
	}
	var fingerprint, recordID string
	err := q.QueryRowContext(ctx, `SELECT fingerprint, record_id FROM idempotency_keys WHERE company_id = ? AND key = ?`, companyID, key.Key).
		Scan(&fingerprint, &recordID)
	if errors.Is(err, sql.ErrNoRows) {
		return payment.Payment{}, false, nil
	}
	if err != nil {
		return payment.Payment{}, false, err
	}
	if fingerprint != key.Fingerprint {
		return payment.Payment{}, false, accounting.ErrIdempotencyConflict
	}
	record, err := readPayment(ctx, q, companyID, recordID)
	return record, err == nil, err
}

func cloneStoredPayment(record payment.Payment) payment.Payment {
	record.Allocations = append([]payment.Allocation(nil), record.Allocations...)
	if record.Reversal != nil {
		reversal := *record.Reversal
		reversal.Allocations = append([]payment.Allocation(nil), reversal.Allocations...)
		record.Reversal = &reversal
	}
	return record
}

func (s *Store) PaymentAuditEvents(ctx context.Context, companyID, paymentID string) ([]accounting.PaymentAuditEvent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, company_id, aggregate_id, action, actor_user_id, agent_id, request_id, reason,
		before_status, before_version, before_document_number, after_status, after_version, after_document_number, occurred_at, before_json, after_json
		FROM audit_events WHERE company_id = ? AND aggregate_type = 'payment' AND aggregate_id = ? ORDER BY occurred_at, id`, companyID, paymentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []accounting.PaymentAuditEvent
	for rows.Next() {
		var event accounting.PaymentAuditEvent
		var occurredAt, beforeJSON, afterJSON string
		if err := rows.Scan(&event.ID, &event.CompanyID, &event.AggregateID, &event.Action, &event.ActorUserID, &event.AgentID,
			&event.RequestID, &event.Reason, &event.Before.Status, &event.Before.Revision, &event.Before.Reference,
			&event.After.Status, &event.After.Revision, &event.After.Reference, &occurredAt, &beforeJSON, &afterJSON); err != nil {
			return nil, err
		}
		if beforeJSON != "" && beforeJSON != "{}" {
			if err := json.Unmarshal([]byte(beforeJSON), &event.Before); err != nil {
				return nil, err
			}
		}
		if afterJSON != "" && afterJSON != "{}" {
			if err := json.Unmarshal([]byte(afterJSON), &event.After); err != nil {
				return nil, err
			}
		}
		if event.OccurredAt, err = time.Parse(time.RFC3339Nano, occurredAt); err != nil {
			return nil, err
		}
		result = append(result, event)
	}
	return result, rows.Err()
}

const payableBase = `WITH allocation_effects AS (
	SELECT a.company_id, a.document_id, a.cash_satang, a.confirmed_withholding_satang FROM payment_allocations a
	JOIN payments p ON p.company_id = a.company_id AND p.id = a.payment_id
	WHERE a.document_type = 'expense' AND p.direction IN ('outgoing', '')
	UNION ALL
	SELECT r.company_id, r.document_id, r.cash_satang, r.confirmed_withholding_satang FROM payment_reversal_allocations r
	JOIN payments p ON p.company_id = r.company_id AND p.id = r.payment_id
	WHERE p.direction IN ('outgoing', '')
), payable_totals AS (
	SELECT company_id, document_id, SUM(cash_satang) AS cash_paid, SUM(confirmed_withholding_satang) AS confirmed_withholding
	FROM allocation_effects GROUP BY company_id, document_id
), payables AS (
	SELECT e.company_id, e.id AS expense_id, e.supplier_document_number, e.document_date, e.supplier_id, e.supplier_legal_name,
		e.gross_satang AS gross, e.withholding_satang AS expected_withholding,
		COALESCE(t.cash_paid, 0) AS cash_paid, COALESCE(t.confirmed_withholding, 0) AS confirmed_withholding,
		e.gross_satang - e.withholding_satang - COALESCE(t.cash_paid, 0) AS outstanding_cash,
		e.withholding_satang - COALESCE(t.confirmed_withholding, 0) AS outstanding_withholding,
		e.gross_satang - COALESCE(t.cash_paid, 0) - COALESCE(t.confirmed_withholding, 0) AS outstanding_total,
		CASE
			WHEN COALESCE(t.cash_paid, 0) = 0 AND COALESCE(t.confirmed_withholding, 0) = 0 THEN 'unpaid'
			WHEN e.gross_satang - COALESCE(t.cash_paid, 0) - COALESCE(t.confirmed_withholding, 0) = 0 THEN 'settled'
			ELSE 'partially_paid'
		END AS status
	FROM expenses e
	LEFT JOIN payable_totals t ON t.company_id = e.company_id AND t.document_id = e.id
	WHERE e.status = 'approved'
) `

func (s *Store) ListPayables(ctx context.Context, companyID string, filter accounting.PayableFilter) (accounting.PayablePage, error) {
	where, args := payableFilterWhere(companyID, filter)
	page := accounting.PayablePage{Page: filter.Page, PageSize: filter.PageSize}
	if page.Page < 1 {
		page.Page = 1
	}
	if page.PageSize < 1 {
		page.PageSize = 20
	}
	if page.PageSize > 100 {
		page.PageSize = 100
	}
	var gross, expected, cash, confirmed, outstandingCash, outstandingWithholding, outstandingTotal int64
	totalsQuery := payableBase + `SELECT COUNT(*), COALESCE(SUM(gross), 0), COALESCE(SUM(expected_withholding), 0),
		COALESCE(SUM(cash_paid), 0), COALESCE(SUM(confirmed_withholding), 0), COALESCE(SUM(outstanding_cash), 0),
		COALESCE(SUM(outstanding_withholding), 0), COALESCE(SUM(outstanding_total), 0) FROM payables` + where
	if err := s.db.QueryRowContext(ctx, totalsQuery, args...).Scan(&page.Totals.Count, &gross, &expected, &cash, &confirmed,
		&outstandingCash, &outstandingWithholding, &outstandingTotal); err != nil {
		return accounting.PayablePage{}, err
	}
	page.Total = page.Totals.Count
	page.TotalPages = (page.Total + page.PageSize - 1) / page.PageSize
	page.Totals.Gross, page.Totals.ExpectedWithholding = money.THB(gross), money.THB(expected)
	page.Totals.CashPaid, page.Totals.ConfirmedWithholding = money.THB(cash), money.THB(confirmed)
	page.Totals.OutstandingCash, page.Totals.OutstandingWithholding = money.THB(outstandingCash), money.THB(outstandingWithholding)
	page.Totals.OutstandingTotal = money.THB(outstandingTotal)

	orders := map[string]string{
		"document_date_desc":     `document_date DESC, expense_id ASC`,
		"document_date_asc":      `document_date ASC, expense_id ASC`,
		"supplier_asc":           `supplier_legal_name ASC, expense_id ASC`,
		"gross_asc":              `gross ASC, expense_id ASC`,
		"gross_desc":             `gross DESC, expense_id ASC`,
		"outstanding_total_asc":  `outstanding_total ASC, expense_id ASC`,
		"outstanding_total_desc": `outstanding_total DESC, expense_id ASC`,
	}
	order := orders[filter.Sort]
	if order == "" {
		order = orders["document_date_desc"]
	}
	queryArgs := append(append([]any(nil), args...), page.PageSize, (page.Page-1)*page.PageSize)
	rows, err := s.db.QueryContext(ctx, payableBase+`SELECT document_date, expense_id, supplier_document_number, supplier_id, supplier_legal_name, gross,
		expected_withholding, cash_paid, confirmed_withholding FROM payables`+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return accounting.PayablePage{}, err
	}
	defer rows.Close()
	page.Payables = make([]accounting.Payable, 0)
	for rows.Next() {
		var item accounting.Payable
		var documentDate string
		var gross, expected, cash, confirmed int64
		if err := rows.Scan(&documentDate, &item.ExpenseID, &item.DocumentNumber, &item.SupplierID, &item.SupplierName, &gross, &expected, &cash, &confirmed); err != nil {
			return accounting.PayablePage{}, err
		}
		if item.DocumentDate, err = time.Parse("2006-01-02", documentDate); err != nil {
			return accounting.PayablePage{}, err
		}
		item.Gross, item.ExpectedWithholding = money.THB(gross), money.THB(expected)
		item.CashPaid, item.ConfirmedWithholding = money.THB(cash), money.THB(confirmed)
		balance, err := payment.Settlement(payment.Target{
			Document: document.Ref{ID: item.ExpenseID, CompanyID: companyID, Type: document.TypeExpense}, Approved: true,
			Gross: item.Gross, ExpectedWithholding: item.ExpectedWithholding,
			PriorCash: item.CashPaid, PriorConfirmedWithholding: item.ConfirmedWithholding,
		})
		if err != nil {
			return accounting.PayablePage{}, err
		}
		item.OutstandingCash, item.OutstandingWithholding, item.Status = balance.OutstandingCash, balance.OutstandingWithholding, balance.Status
		if item.OutstandingTotal, err = balance.OutstandingCash.Add(balance.OutstandingWithholding); err != nil {
			return accounting.PayablePage{}, err
		}
		page.Payables = append(page.Payables, item)
	}
	return page, rows.Err()
}

func payableFilterWhere(companyID string, filter accounting.PayableFilter) (string, []any) {
	where := ` WHERE company_id = ?`
	args := []any{companyID}
	if filter.From != nil {
		where += ` AND document_date >= ?`
		args = append(args, filter.From.Format("2006-01-02"))
	}
	if filter.To != nil {
		where += ` AND document_date <= ?`
		args = append(args, filter.To.Format("2006-01-02"))
	}
	if party := strings.TrimSpace(filter.Party); party != "" {
		where += ` AND (supplier_id = ? OR supplier_legal_name = ?)`
		args = append(args, party, party)
	}
	if filter.Status != nil {
		where += ` AND status = ?`
		args = append(args, string(*filter.Status))
	}
	if filter.OutstandingOnly {
		where += ` AND status != 'settled'`
	}
	return where, args
}
