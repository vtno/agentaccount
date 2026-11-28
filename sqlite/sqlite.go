package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	"agentaccount/accounting"
	"agentaccount/expense"
	"agentaccount/money"
	"agentaccount/tax"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

type Store struct {
	db *sql.DB
}

var (
	_ accounting.ExpenseStore         = (*Store)(nil)
	_ accounting.PaymentStore         = (*Store)(nil)
	_ accounting.IncomingPaymentStore = (*Store)(nil)
	_ accounting.CompanySettingsStore = (*Store)(nil)
)

func Open(ctx context.Context, path string) (*Store, error) {
	dsn := path
	if path != ":memory:" {
		dsn = "file:" + path + "?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)"
	} else {
		dsn = ":memory:?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open SQLite: %w", err)
	}
	db.SetMaxOpenConns(1)
	store := &Store{db: db}
	if err := store.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return store, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return fmt.Errorf("create migration table: %w", err)
	}
	entries, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		var applied string
		err := s.db.QueryRowContext(ctx, `SELECT version FROM schema_migrations WHERE version = ?`, entry.Name()).Scan(&applied)
		if err == nil {
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		script, err := migrations.ReadFile("migrations/" + entry.Name())
		if err != nil {
			return err
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, string(script)); err == nil {
			_, err = tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES (?, ?)`, entry.Name(), time.Now().UTC().Format(time.RFC3339Nano))
		}
		if err != nil {
			tx.Rollback()
			return fmt.Errorf("apply migration %s: %w", entry.Name(), err)
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Expense(ctx context.Context, companyID, id string) (expense.Expense, error) {
	return readExpense(ctx, s.db, companyID, id)
}

type querier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readExpense(ctx context.Context, q querier, companyID, id string) (expense.Expense, error) {
	row := q.QueryRowContext(ctx, `SELECT id, company_id, version, status,
		supplier_id, supplier_legal_name, supplier_tax_id, supplier_branch, supplier_address,
		document_date, supplier_document_number, project, reference, remarks, internal_notes,
		withholding_rate_bp, rounding_policy, created_by, created_at, updated_at,
		submitted_by, submitted_at, approved_by, approved_at, rejected_by, rejected_at, rejection_reason
		FROM expenses WHERE company_id = ? AND id = ?`, companyID, id)
	var record expense.Expense
	var status, documentDate, createdAt, updatedAt string
	var submittedAt, approvedAt, rejectedAt sql.NullString
	var withholdingRate int64
	err := row.Scan(&record.ID, &record.CompanyID, &record.Version, &status,
		&record.Supplier.SupplierID, &record.Supplier.LegalName, &record.Supplier.TaxID, &record.Supplier.Branch, &record.Supplier.Address,
		&documentDate, &record.SupplierDocumentNumber, &record.Project, &record.Reference, &record.Remarks, &record.InternalNotes,
		&withholdingRate, &record.RoundingPolicy, &record.CreatedBy, &createdAt, &updatedAt,
		&record.SubmittedBy, &submittedAt, &record.ApprovedBy, &approvedAt, &record.RejectedBy, &rejectedAt, &record.RejectionReason)
	if errors.Is(err, sql.ErrNoRows) {
		return expense.Expense{}, accounting.ErrNotFound
	}
	if err != nil {
		return expense.Expense{}, fmt.Errorf("read expense: %w", err)
	}
	record.Status = expense.Status(status)
	record.WithholdingRate = tax.Rate(withholdingRate)
	if documentDate != "" {
		if record.DocumentDate, err = time.Parse("2006-01-02", documentDate); err != nil {
			return expense.Expense{}, err
		}
	}
	if record.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt); err != nil {
		return expense.Expense{}, err
	}
	if record.UpdatedAt, err = time.Parse(time.RFC3339Nano, updatedAt); err != nil {
		return expense.Expense{}, err
	}
	if record.SubmittedAt, err = nullableTime(submittedAt); err != nil {
		return expense.Expense{}, err
	}
	if record.ApprovedAt, err = nullableTime(approvedAt); err != nil {
		return expense.Expense{}, err
	}
	if record.RejectedAt, err = nullableTime(rejectedAt); err != nil {
		return expense.Expense{}, err
	}
	rows, err := q.QueryContext(ctx, `SELECT line_number, description, category_code, category_name, quantity, unit,
		unit_price_satang, unit_price_set, discount_satang, vat_treatment, vat_rate_bp, vat_rate_set FROM expense_lines
		WHERE company_id = ? AND expense_id = ? ORDER BY line_number`, companyID, id)
	if err != nil {
		return expense.Expense{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var line expense.Line
		var quantity, treatment string
		var unitPrice, discount, vatRate int64
		if err := rows.Scan(&line.Number, &line.Description, &line.CategoryCode, &line.CategoryName, &quantity, &line.Unit, &unitPrice, &line.UnitPriceSet, &discount, &treatment, &vatRate, &line.VATRateSet); err != nil {
			return expense.Expense{}, err
		}
		if line.Quantity, err = money.ParseDecimal(quantity); err != nil {
			return expense.Expense{}, err
		}
		line.UnitPrice, line.Discount = money.THB(unitPrice), money.THB(discount)
		line.VATTreatment, line.VATRate = tax.VATTreatment(treatment), tax.Rate(vatRate)
		record.Lines = append(record.Lines, line)
	}
	if err := rows.Err(); err != nil {
		return expense.Expense{}, err
	}
	if err := rows.Close(); err != nil {
		return expense.Expense{}, err
	}
	if err := q.QueryRowContext(ctx, `SELECT COALESCE((SELECT purchase_order_id FROM expense_purchase_links
		WHERE company_id = ? AND expense_id = ?), '')`, companyID, id).Scan(&record.PurchaseOrderID); err != nil {
		return expense.Expense{}, fmt.Errorf("read expense purchase link: %w", err)
	}
	return record, nil
}

func nullableTime(value sql.NullString) (time.Time, error) {
	if !value.Valid || value.String == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339Nano, value.String)
}

func (s *Store) ListExpenses(ctx context.Context, companyID string, filter accounting.ExpenseFilter) (accounting.ExpensePage, error) {
	where, args := expenseFilterWhere(companyID, filter, false)
	page := accounting.ExpensePage{Page: filter.Page, PageSize: filter.PageSize}
	if page.Page < 1 {
		page.Page = 1
	}
	if page.PageSize < 1 {
		page.PageSize = 20
	}
	if page.PageSize > 100 {
		page.PageSize = 100
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*)`+where, args...).Scan(&page.Total); err != nil {
		return accounting.ExpensePage{}, err
	}
	page.TotalPages = (page.Total + page.PageSize - 1) / page.PageSize
	orders := map[string]string{
		"document_date_desc": `document_date DESC, id ASC`,
		"document_date_asc":  `document_date ASC, id ASC`,
		"supplier_asc":       `supplier_legal_name ASC, id ASC`,
		"gross_asc":          `gross_satang ASC, id ASC`,
		"gross_desc":         `gross_satang DESC, id ASC`,
	}
	order := orders[filter.Sort]
	if order == "" {
		order = orders["document_date_desc"]
	}
	queryArgs := append(append([]any(nil), args...), page.PageSize, (page.Page-1)*page.PageSize)
	rows, err := s.db.QueryContext(ctx, `SELECT id`+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return accounting.ExpensePage{}, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return accounting.ExpensePage{}, err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return accounting.ExpensePage{}, err
	}
	page.Expenses = make([]expense.Expense, 0, len(ids))
	for _, id := range ids {
		record, err := s.Expense(ctx, companyID, id)
		if err != nil {
			return accounting.ExpensePage{}, err
		}
		page.Expenses = append(page.Expenses, record)
	}
	return page, nil
}

func (s *Store) ExpensesForPurchase(ctx context.Context, companyID, purchaseOrderID string) ([]accounting.PurchaseExpense, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT e.id, e.supplier_document_number, e.document_date, e.status, e.gross_satang
		FROM expenses e JOIN expense_purchase_links l ON l.company_id = e.company_id AND l.expense_id = e.id
		WHERE e.company_id = ? AND l.purchase_order_id = ? ORDER BY e.document_date ASC, e.id ASC`, companyID, purchaseOrderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []accounting.PurchaseExpense
	for rows.Next() {
		var bill accounting.PurchaseExpense
		var documentDate, status string
		var gross int64
		if err := rows.Scan(&bill.ID, &bill.SupplierDocumentNumber, &documentDate, &status, &gross); err != nil {
			return nil, err
		}
		if documentDate != "" {
			bill.DocumentDate, err = time.Parse("2006-01-02", documentDate)
			if err != nil {
				return nil, err
			}
		}
		bill.Status = expense.Status(status)
		bill.Gross = money.THB(gross)
		result = append(result, bill)
	}
	return result, rows.Err()
}

func (s *Store) ApprovedTotal(ctx context.Context, companyID string, filter accounting.ExpenseFilter) (accounting.ApprovedReport, error) {
	where, args := expenseFilterWhere(companyID, filter, true)
	query := `SELECT COUNT(*), COALESCE(SUM(subtotal_satang), 0), COALESCE(SUM(discount_satang), 0),
		COALESCE(SUM(taxable_base_satang), 0), COALESCE(SUM(vat_satang), 0), COALESCE(SUM(gross_satang), 0),
		COALESCE(SUM(withholding_satang), 0), COALESCE(SUM(net_satang), 0)` + where
	report := accounting.ApprovedReport{From: filter.From, To: filter.To}
	var subtotal, discount, base, vat, gross, withholding, net int64
	if err := s.db.QueryRowContext(ctx, query, args...).Scan(&report.Count, &subtotal, &discount, &base, &vat, &gross, &withholding, &net); err != nil {
		return accounting.ApprovedReport{}, err
	}
	report.Totals = expense.Totals{Subtotal: money.THB(subtotal), Discount: money.THB(discount), TaxableBase: money.THB(base), VAT: money.THB(vat), Gross: money.THB(gross), Withholding: money.THB(withholding), Net: money.THB(net)}
	return report, nil
}

func expenseFilterWhere(companyID string, filter accounting.ExpenseFilter, approvedOnly bool) (string, []any) {
	where := ` FROM expenses WHERE company_id = ?`
	args := []any{companyID}
	if approvedOnly {
		if filter.Status != nil && *filter.Status != expense.StatusApproved {
			where += ` AND 1 = 0`
		} else {
			where += ` AND status = 'approved'`
		}
	} else if filter.Status != nil {
		where += ` AND status = ?`
		args = append(args, string(*filter.Status))
	}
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
	if project := strings.TrimSpace(filter.Project); project != "" {
		where += ` AND project = ?`
		args = append(args, project)
	}
	if search := strings.TrimSpace(filter.Query); search != "" {
		where += ` AND (supplier_legal_name LIKE ? OR supplier_document_number LIKE ? OR id LIKE ? OR project LIKE ? OR reference LIKE ?)`
		value := "%" + search + "%"
		for range 5 {
			args = append(args, value)
		}
	}
	return where, args
}

func (s *Store) AuditEvents(ctx context.Context, companyID, expenseID string) ([]accounting.AuditEvent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, company_id, aggregate_type, aggregate_id, action, actor_user_id, agent_id,
		request_id, reason, before_status, before_version, before_document_number, after_status, after_version,
		after_document_number, occurred_at, before_json, after_json FROM audit_events WHERE company_id = ? AND aggregate_id = ? ORDER BY occurred_at, id`, companyID, expenseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []accounting.AuditEvent
	for rows.Next() {
		var event accounting.AuditEvent
		var beforeStatus, afterStatus, occurredAt, beforeJSON, afterJSON string
		if err := rows.Scan(&event.ID, &event.CompanyID, &event.AggregateType, &event.AggregateID, &event.Action, &event.ActorUserID, &event.AgentID,
			&event.RequestID, &event.Reason, &beforeStatus, &event.Before.Version, &event.Before.DocumentNumber,
			&afterStatus, &event.After.Version, &event.After.DocumentNumber, &occurredAt, &beforeJSON, &afterJSON); err != nil {
			return nil, err
		}
		event.Before.Status, event.After.Status = expense.Status(beforeStatus), expense.Status(afterStatus)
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

func (s *Store) FindIdempotent(ctx context.Context, companyID string, key accounting.Idempotency) (expense.Expense, bool, error) {
	var fingerprint, recordID, responseJSON string
	err := s.db.QueryRowContext(ctx, `SELECT fingerprint, record_id, response_json FROM idempotency_keys WHERE company_id = ? AND key = ?`, companyID, key.Key).Scan(&fingerprint, &recordID, &responseJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return expense.Expense{}, false, nil
	}
	if err != nil {
		return expense.Expense{}, false, err
	}
	if fingerprint != key.Fingerprint {
		return expense.Expense{}, false, accounting.ErrIdempotencyConflict
	}
	if responseJSON == "" {
		return replayLegacyExpense(ctx, s.db, companyID, recordID, key.Key)
	}
	var record expense.Expense
	if err := json.Unmarshal([]byte(responseJSON), &record); err != nil {
		return expense.Expense{}, false, fmt.Errorf("decode idempotent expense result: %w", err)
	}
	return record.Clone(), true, nil
}

func (s *Store) CreateExpense(ctx context.Context, record expense.Expense, entry accounting.RegistryEntry, event accounting.AuditEvent, key accounting.Idempotency) (expense.Expense, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return expense.Expense{}, err
	}
	defer tx.Rollback()
	if replay, ok, err := replayTx(ctx, tx, record.CompanyID, key); err != nil || ok {
		return replay, err
	}
	if err := insertExpense(ctx, tx, record); err != nil {
		return expense.Expense{}, err
	}
	if err := saveExpensePurchaseLinkTx(ctx, tx, record, event); err != nil {
		return expense.Expense{}, err
	}
	if err := registerTx(ctx, tx, entry); err != nil {
		return expense.Expense{}, err
	}
	if err := auditTx(ctx, tx, event); err != nil {
		return expense.Expense{}, err
	}
	if err := idempotencyTx(ctx, tx, record, key); err != nil {
		return expense.Expense{}, err
	}
	if err := tx.Commit(); err != nil {
		return expense.Expense{}, err
	}
	return record.Clone(), nil
}

func (s *Store) UpdateExpense(ctx context.Context, record expense.Expense, expectedVersion uint64, entry accounting.RegistryEntry, event accounting.AuditEvent, key accounting.Idempotency) (expense.Expense, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return expense.Expense{}, err
	}
	defer tx.Rollback()
	if replay, ok, err := replayTx(ctx, tx, record.CompanyID, key); err != nil || ok {
		return replay, err
	}
	totals, err := record.Totals()
	if err != nil {
		return expense.Expense{}, err
	}
	result, err := tx.ExecContext(ctx, `UPDATE expenses SET version = ?, status = ?, supplier_id = ?, supplier_legal_name = ?,
		supplier_tax_id = ?, supplier_branch = ?, supplier_address = ?, document_date = ?, supplier_document_number = ?,
		project = ?, reference = ?, remarks = ?, internal_notes = ?, withholding_rate_bp = ?, rounding_policy = ?,
		subtotal_satang = ?, discount_satang = ?, taxable_base_satang = ?, vat_satang = ?, gross_satang = ?, withholding_satang = ?, net_satang = ?,
		updated_at = ?, submitted_by = ?, submitted_at = ?, approved_by = ?, approved_at = ?, rejected_by = ?, rejected_at = ?, rejection_reason = ?
		WHERE company_id = ? AND id = ? AND version = ?`, record.Version, record.Status, record.Supplier.SupplierID, record.Supplier.LegalName,
		record.Supplier.TaxID, record.Supplier.Branch, record.Supplier.Address, dateString(record.DocumentDate), record.SupplierDocumentNumber,
		record.Project, record.Reference, record.Remarks, record.InternalNotes, record.WithholdingRate.BasisPoints(), record.RoundingPolicy,
		totals.Subtotal.Satang(), totals.Discount.Satang(), totals.TaxableBase.Satang(), totals.VAT.Satang(), totals.Gross.Satang(), totals.Withholding.Satang(), totals.Net.Satang(),
		timeString(record.UpdatedAt), record.SubmittedBy, nullableTimeString(record.SubmittedAt), record.ApprovedBy, nullableTimeString(record.ApprovedAt),
		record.RejectedBy, nullableTimeString(record.RejectedAt), record.RejectionReason, record.CompanyID, record.ID, expectedVersion)
	if err != nil {
		return expense.Expense{}, err
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		return expense.Expense{}, accounting.ErrConflict
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM expense_lines WHERE company_id = ? AND expense_id = ?`, record.CompanyID, record.ID); err != nil {
		return expense.Expense{}, err
	}
	if err := insertLines(ctx, tx, record); err != nil {
		return expense.Expense{}, err
	}
	if err := saveExpensePurchaseLinkTx(ctx, tx, record, event); err != nil {
		return expense.Expense{}, err
	}
	if err := registerTx(ctx, tx, entry); err != nil {
		return expense.Expense{}, err
	}
	if err := auditTx(ctx, tx, event); err != nil {
		return expense.Expense{}, err
	}
	if err := idempotencyTx(ctx, tx, record, key); err != nil {
		return expense.Expense{}, err
	}
	if err := tx.Commit(); err != nil {
		return expense.Expense{}, err
	}
	return record.Clone(), nil
}

func saveExpensePurchaseLinkTx(ctx context.Context, tx *sql.Tx, record expense.Expense, event accounting.AuditEvent) error {
	if record.PurchaseOrderID == "" {
		_, err := tx.ExecContext(ctx, `DELETE FROM expense_purchase_links WHERE company_id = ? AND expense_id = ?`, record.CompanyID, record.ID)
		return err
	}
	invalid := func(message string) error {
		return expense.NewValidationError(-1, "purchase_order_id", fmt.Errorf("%w: %s", expense.ErrInvalid, message))
	}
	var companyID, status, supplierID string
	err := tx.QueryRowContext(ctx, `SELECT company_id, status, supplier_id FROM purchase_orders WHERE company_id = ? AND id = ?`,
		record.CompanyID, record.PurchaseOrderID).Scan(&companyID, &status, &supplierID)
	if errors.Is(err, sql.ErrNoRows) {
		return invalid("purchase order must be issued or closed")
	}
	if err != nil {
		return err
	}
	if companyID != record.CompanyID || (status != "issued" && status != "closed") {
		return invalid("purchase order must be issued or closed")
	}
	if strings.TrimSpace(record.Supplier.SupplierID) != strings.TrimSpace(supplierID) {
		return invalid("supplier does not match purchase order")
	}
	createdBy, createdAt := event.ActorUserID, event.OccurredAt
	if createdBy == "" {
		createdBy = record.CreatedBy
	}
	if createdAt.IsZero() {
		createdAt = record.UpdatedAt
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO expense_purchase_links
		(company_id, expense_id, purchase_order_id, relation_type, created_by, created_at) VALUES (?, ?, ?, 'fulfills', ?, ?)
		ON CONFLICT(company_id, expense_id) DO UPDATE SET purchase_order_id = excluded.purchase_order_id,
		created_by = CASE WHEN expense_purchase_links.purchase_order_id = excluded.purchase_order_id
			THEN expense_purchase_links.created_by ELSE excluded.created_by END,
		created_at = CASE WHEN expense_purchase_links.purchase_order_id = excluded.purchase_order_id
			THEN expense_purchase_links.created_at ELSE excluded.created_at END`,
		record.CompanyID, record.ID, record.PurchaseOrderID, createdBy, timeString(createdAt))
	return err
}

func insertExpense(ctx context.Context, tx *sql.Tx, record expense.Expense) error {
	totals, err := record.Totals()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO expenses (id, company_id, version, status, supplier_id, supplier_legal_name,
		supplier_tax_id, supplier_branch, supplier_address, document_date, supplier_document_number, project, reference, remarks,
		internal_notes, withholding_rate_bp, rounding_policy, subtotal_satang, discount_satang, taxable_base_satang, vat_satang,
		gross_satang, withholding_satang, net_satang, created_by, created_at, updated_at, submitted_by, submitted_at,
		approved_by, approved_at, rejected_by, rejected_at, rejection_reason) VALUES
		(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		record.ID, record.CompanyID, record.Version, record.Status, record.Supplier.SupplierID, record.Supplier.LegalName,
		record.Supplier.TaxID, record.Supplier.Branch, record.Supplier.Address, dateString(record.DocumentDate), record.SupplierDocumentNumber,
		record.Project, record.Reference, record.Remarks, record.InternalNotes, record.WithholdingRate.BasisPoints(), record.RoundingPolicy,
		totals.Subtotal.Satang(), totals.Discount.Satang(), totals.TaxableBase.Satang(), totals.VAT.Satang(), totals.Gross.Satang(),
		totals.Withholding.Satang(), totals.Net.Satang(), record.CreatedBy, timeString(record.CreatedAt), timeString(record.UpdatedAt),
		record.SubmittedBy, nullableTimeString(record.SubmittedAt), record.ApprovedBy, nullableTimeString(record.ApprovedAt),
		record.RejectedBy, nullableTimeString(record.RejectedAt), record.RejectionReason)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return accounting.ErrConflict
		}
		return err
	}
	return insertLines(ctx, tx, record)
}

func insertLines(ctx context.Context, tx *sql.Tx, record expense.Expense) error {
	lineTotals, err := record.LineTotals()
	if err != nil {
		return err
	}
	for i, line := range record.Lines {
		totals := lineTotals[i]
		accountMapping := ""
		if record.Status == expense.StatusApproved {
			err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT account_mapping FROM categories
				WHERE company_id = ? AND code = ? AND name = ?
				AND (mapping_valid_from = '' OR mapping_valid_from <= ?)
				AND (mapping_valid_to = '' OR mapping_valid_to >= ?)
				ORDER BY id LIMIT 1), '')`, record.CompanyID, line.CategoryCode, line.CategoryName,
				dateString(record.DocumentDate), dateString(record.DocumentDate)).Scan(&accountMapping)
			if err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO expense_lines (company_id, expense_id, line_number, description, category_code,
			category_name, quantity, unit, unit_price_satang, unit_price_set, discount_satang, vat_treatment, vat_rate_bp, vat_rate_set, subtotal_satang,
			base_satang, vat_satang, gross_satang, account_mapping) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			record.CompanyID, record.ID, line.Number, line.Description, line.CategoryCode, line.CategoryName, line.Quantity.String(),
			line.Unit, line.UnitPrice.Satang(), line.UnitPriceSet || line.UnitPrice != 0, line.Discount.Satang(), line.VATTreatment, line.VATRate.BasisPoints(), line.VATRateSet || line.VATRate != 0,
			totals.Subtotal.Satang(), totals.Base.Satang(), totals.VAT.Satang(), totals.Gross.Satang(), accountMapping); err != nil {
			return err
		}
	}
	return nil
}

func registerTx(ctx context.Context, tx *sql.Tx, entry accounting.RegistryEntry) error {
	if err := validateSourceTx(ctx, tx, entry.CompanyID, entry.RecordType, entry.RecordID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO registry_entries (id, company_id, record_type, record_id, document_number, status, occurred_on, source_revision)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(company_id, record_type, record_id) DO UPDATE SET
		document_number = excluded.document_number, status = excluded.status, occurred_on = excluded.occurred_on, source_revision = excluded.source_revision`,
		entry.ID, entry.CompanyID, entry.RecordType, entry.RecordID, entry.DocumentNumber, entry.Status, dateString(entry.OccurredOn), entry.SourceRevision)
	return err
}

func validateSourceTx(ctx context.Context, tx *sql.Tx, companyID, recordType, recordID string) error {
	var query string
	switch recordType {
	case "expense":
		query = `SELECT 1 FROM expenses WHERE company_id = ? AND id = ?`
	case "payment":
		query = `SELECT 1 FROM payments WHERE company_id = ? AND id = ?`
	case "purchase_order":
		query = `SELECT 1 FROM purchase_orders WHERE company_id = ? AND id = ?`
	case "sales_document":
		query = `SELECT 1 FROM sales_documents WHERE company_id = ? AND id = ?`
	case "goods_receipt":
		query = `SELECT 1 FROM goods_receipts WHERE company_id = ? AND id = ?`
	case "company_profile":
		query = `SELECT 1 FROM company_profiles WHERE company_id = ? AND company_id = ?`
	case "numbering_policy":
		query = `SELECT 1 FROM numbering_policies WHERE company_id = ? AND document_type = ?`
	case "export_job":
		query = `SELECT 1 FROM export_jobs WHERE company_id = ? AND id = ?`
	default:
		return fmt.Errorf("unsupported registered record type %q", recordType)
	}
	var exists int
	if err := tx.QueryRowContext(ctx, query, companyID, recordID).Scan(&exists); err != nil {
		return fmt.Errorf("registered source does not match company: %w", err)
	}
	return nil
}

func auditTx(ctx context.Context, tx *sql.Tx, event accounting.AuditEvent) error {
	if err := validateSourceTx(ctx, tx, event.CompanyID, event.AggregateType, event.AggregateID); err != nil {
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
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, event.ID, event.CompanyID, event.AggregateType, event.AggregateID,
		event.Action, event.ActorUserID, event.AgentID, event.RequestID, event.Reason, event.Before.Status, event.Before.Version,
		event.Before.DocumentNumber, event.After.Status, event.After.Version, event.After.DocumentNumber, timeString(event.OccurredAt), beforeJSON, afterJSON)
	return err
}

func idempotencyTx(ctx context.Context, tx *sql.Tx, record expense.Expense, key accounting.Idempotency) error {
	if key.Key == "" {
		return nil
	}
	responseJSON, err := json.Marshal(record)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO idempotency_keys (company_id, key, fingerprint, record_id, created_at, response_json) VALUES (?, ?, ?, ?, ?, ?)`,
		record.CompanyID, key.Key, key.Fingerprint, record.ID, timeString(record.UpdatedAt), responseJSON)
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return accounting.ErrConflict
	}
	return err
}

func replayTx(ctx context.Context, tx *sql.Tx, companyID string, key accounting.Idempotency) (expense.Expense, bool, error) {
	if key.Key == "" {
		return expense.Expense{}, false, nil
	}
	var fingerprint, recordID, responseJSON string
	err := tx.QueryRowContext(ctx, `SELECT fingerprint, record_id, response_json FROM idempotency_keys WHERE company_id = ? AND key = ?`, companyID, key.Key).Scan(&fingerprint, &recordID, &responseJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return expense.Expense{}, false, nil
	}
	if err != nil {
		return expense.Expense{}, false, err
	}
	if fingerprint != key.Fingerprint {
		return expense.Expense{}, false, accounting.ErrIdempotencyConflict
	}
	if responseJSON == "" {
		return replayLegacyExpense(ctx, tx, companyID, recordID, key.Key)
	}
	var record expense.Expense
	if err := json.Unmarshal([]byte(responseJSON), &record); err != nil {
		return expense.Expense{}, false, fmt.Errorf("decode idempotent expense result: %w", err)
	}
	return record.Clone(), true, nil
}

func replayLegacyExpense(ctx context.Context, q querier, companyID, recordID, requestID string) (expense.Expense, bool, error) {
	var originalVersion uint64
	err := q.QueryRowContext(ctx, `SELECT after_version FROM audit_events
		WHERE company_id = ? AND aggregate_type = 'expense' AND aggregate_id = ? AND request_id = ?`,
		companyID, recordID, requestID).Scan(&originalVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return expense.Expense{}, false, accounting.ErrIdempotencyConflict
	}
	if err != nil {
		return expense.Expense{}, false, err
	}
	record, err := readExpense(ctx, q, companyID, recordID)
	if errors.Is(err, accounting.ErrNotFound) {
		return expense.Expense{}, false, accounting.ErrIdempotencyConflict
	}
	if err != nil {
		return expense.Expense{}, false, err
	}
	if record.Version != originalVersion {
		return expense.Expense{}, false, accounting.ErrIdempotencyConflict
	}
	return record, true, nil
}

func dateString(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Format("2006-01-02")
}
func timeString(value time.Time) string { return value.UTC().Format(time.RFC3339Nano) }
func nullableTimeString(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return timeString(value)
}
