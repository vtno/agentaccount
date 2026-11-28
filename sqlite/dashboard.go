package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"agentaccount/accounting"
)

var _ accounting.DashboardReader = (*Store)(nil)

func readDashboardMetadata(ctx context.Context, tx *sql.Tx, companyID, asOfDate string) (accounting.DashboardMetadata, error) {
	metadata := accounting.DashboardMetadata{
		CompanyID: companyID,
		Currency:  "THB",
		AsOfDate:  asOfDate,
	}
	if err := tx.QueryRowContext(ctx, `SELECT legal_name, tax_id FROM company_profiles WHERE company_id = ?`, companyID).Scan(
		&metadata.CompanyLegalName, &metadata.CompanyTaxID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return accounting.DashboardMetadata{}, accounting.ErrNotFound
		}
		return accounting.DashboardMetadata{}, err
	}
	var err error
	if metadata.SourceRevision, err = exportSourceRevision(ctx, tx, companyID); err != nil {
		return accounting.DashboardMetadata{}, err
	}
	if metadata.SourceTimestamp, err = exportSourceTimestamp(ctx, tx, companyID); err != nil {
		return accounting.DashboardMetadata{}, err
	}
	return metadata, nil
}

// ReadDashboardSnapshot reads raw period rows and operational queue inputs inside one read-only transaction.
func (s *Store) ReadDashboardSnapshot(ctx context.Context, companyID string, filter accounting.DashboardFilter, asOfDate string, includeExports bool) (accounting.DashboardSnapshot, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return accounting.DashboardSnapshot{}, err
	}
	defer tx.Rollback()

	metadata, err := readDashboardMetadata(ctx, tx, companyID, asOfDate)
	if err != nil {
		return accounting.DashboardSnapshot{}, err
	}
	balances, err := readExportBalances(ctx, tx, companyID)
	if err != nil {
		return accounting.DashboardSnapshot{}, err
	}

	exportFilter := filter.ExportFilter()
	expenses, expenseWHT, err := readExportExpenseHeaders(ctx, tx, companyID, exportFilter, balances, 0)
	if err != nil {
		return accounting.DashboardSnapshot{}, err
	}
	expenseRows := make([]accounting.DashboardExpenseRow, len(expenses))
	for i, exp := range expenses {
		bal := balances["expense/"+exp.DocumentID]
		expenseRows[i] = accounting.DashboardExpenseRow{
			Expense:                    exp,
			ExpectedWithholdingSatang:  expenseWHT[exp.DocumentID][1],
			CashSettledSatang:          bal.cash,
			ConfirmedWithholdingSatang: bal.withholding,
		}
	}

	salesList, _, err := readExportSaleHeaders(ctx, tx, companyID, exportFilter, balances, 0)
	if err != nil {
		return accounting.DashboardSnapshot{}, err
	}
	saleRows := make([]accounting.DashboardSaleRow, len(salesList))
	for i, sale := range salesList {
		bal := balances["invoice/"+sale.DocumentID]
		saleRows[i] = accounting.DashboardSaleRow{
			Sale:                       sale,
			CashSettledSatang:          bal.cash,
			ConfirmedWithholdingSatang: bal.withholding,
		}
	}

	payments, err := readExportPayments(ctx, tx, companyID, exportFilter, 0)
	if err != nil {
		return accounting.DashboardSnapshot{}, err
	}
	openPurchases, err := readOpenPurchaseRows(ctx, tx, companyID, filter)
	if err != nil {
		return accounting.DashboardSnapshot{}, err
	}
	drafts, err := readDraftQueue(ctx, tx, companyID)
	if err != nil {
		return accounting.DashboardSnapshot{}, err
	}
	reviewQueue, err := readSubmittedExpenseQueue(ctx, tx, companyID)
	if err != nil {
		return accounting.DashboardSnapshot{}, err
	}
	overdueCandidates, err := readOverdueInvoiceCandidates(ctx, tx, companyID, asOfDate, balances)
	if err != nil {
		return accounting.DashboardSnapshot{}, err
	}
	var recentExports *accounting.DashboardExportSnapshot
	if includeExports {
		expSnap, err := readRecentExportSnapshot(ctx, tx, companyID)
		if err != nil {
			return accounting.DashboardSnapshot{}, err
		}
		recentExports = &expSnap
	}

	return accounting.DashboardSnapshot{
		Metadata:               metadata,
		Expenses:               expenseRows,
		Sales:                  saleRows,
		Payments:               payments,
		OpenPurchases:          openPurchases,
		Drafts:                 drafts,
		ExpensesAwaitingReview: reviewQueue,
		OverdueCandidates:      overdueCandidates,
		RecentExports:          recentExports,
	}, nil
}

// ReadPaymentActivity reads period payment and reversal allocations inside one read-only transaction.
func (s *Store) ReadPaymentActivity(ctx context.Context, companyID string, filter accounting.PaymentActivityFilter) (accounting.DashboardMetadata, []accounting.ExportPayment, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return accounting.DashboardMetadata{}, nil, err
	}
	defer tx.Rollback()

	metadata, err := readDashboardMetadata(ctx, tx, companyID, "")
	if err != nil {
		return accounting.DashboardMetadata{}, nil, err
	}
	all, err := readExportPayments(ctx, tx, companyID, filter.ExportFilter(), 0)
	if err != nil {
		return accounting.DashboardMetadata{}, nil, err
	}
	items := make([]accounting.ExportPayment, 0, len(all))
	for _, row := range all {
		if filter.Direction != "" && row.Direction != filter.Direction {
			continue
		}
		items = append(items, row)
	}
	return metadata, items, nil
}

func readOpenPurchaseRows(ctx context.Context, tx *sql.Tx, companyID string, filter accounting.DashboardFilter) ([]accounting.DashboardOpenPurchaseRow, error) {
	rows, err := tx.QueryContext(ctx, `SELECT p.taxable_base_satang, p.vat_satang, p.gross_satang, p.net_satang,
		EXISTS (
			SELECT 1 FROM expense_purchase_links l
			JOIN expenses e ON e.company_id = l.company_id AND e.id = l.expense_id
			WHERE l.company_id = p.company_id AND l.purchase_order_id = p.id AND e.status = 'approved'
		)
		FROM purchase_orders p
		WHERE p.company_id = ? AND p.status = 'issued' AND p.document_date >= ? AND p.document_date <= ?
		ORDER BY p.document_date, p.number, p.id`,
		companyID, filter.PeriodStart, filter.PeriodEnd)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []accounting.DashboardOpenPurchaseRow{}
	for rows.Next() {
		var row accounting.DashboardOpenPurchaseRow
		if err := rows.Scan(&row.TaxableBaseSatang, &row.VATSatang, &row.GrossSatang, &row.NetSatang, &row.HasApprovedBill); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func readDraftQueue(ctx context.Context, tx *sql.Tx, companyID string) (accounting.DashboardDraftQueue, error) {
	queue := accounting.DashboardDraftQueue{Items: []accounting.DashboardQueueItem{}}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM expenses WHERE company_id = ? AND status = 'draft'`, companyID).Scan(&queue.ExpenseCount); err != nil {
		return queue, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM purchase_orders WHERE company_id = ? AND status = 'draft'`, companyID).Scan(&queue.PurchaseOrderCount); err != nil {
		return queue, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM sales_documents WHERE company_id = ? AND status = 'draft'`, companyID).Scan(&queue.SalesCount); err != nil {
		return queue, err
	}

	rows, err := tx.QueryContext(ctx, `SELECT record_type, id, document_number, counterparty_name, document_date, status, gross_satang
		FROM (
			SELECT 'expense' AS record_type, id, supplier_document_number AS document_number, supplier_legal_name AS counterparty_name,
				document_date, status, gross_satang, updated_at
			FROM expenses WHERE company_id = ? AND status = 'draft'
			UNION ALL
			SELECT 'purchase_order' AS record_type, id, COALESCE(number, '') AS document_number, supplier_legal_name AS counterparty_name,
				document_date, status, gross_satang, updated_at
			FROM purchase_orders WHERE company_id = ? AND status = 'draft'
			UNION ALL
			SELECT type AS record_type, id, number AS document_number, customer_legal_name AS counterparty_name,
				document_date, status, gross_satang, updated_at
			FROM sales_documents WHERE company_id = ? AND status = 'draft'
		)
		ORDER BY updated_at DESC, id DESC LIMIT 10`, companyID, companyID, companyID)
	if err != nil {
		return queue, err
	}
	defer rows.Close()
	for rows.Next() {
		var item accounting.DashboardQueueItem
		if err := rows.Scan(&item.RecordType, &item.ID, &item.DocumentNumber, &item.CounterpartyName, &item.DocumentDate, &item.Status, &item.GrossSatang); err != nil {
			return queue, err
		}
		queue.Items = append(queue.Items, item)
	}
	return queue, rows.Err()
}

func readSubmittedExpenseQueue(ctx context.Context, tx *sql.Tx, companyID string) (accounting.DashboardExpenseQueue, error) {
	queue := accounting.DashboardExpenseQueue{Items: []accounting.DashboardExpenseQueueItem{}}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(gross_satang), 0)
		FROM expenses WHERE company_id = ? AND status = 'submitted'`, companyID).Scan(&queue.TotalCount, &queue.TotalGrossSatang); err != nil {
		return queue, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, supplier_document_number, supplier_legal_name, document_date, gross_satang
		FROM expenses WHERE company_id = ? AND status = 'submitted'
		ORDER BY document_date ASC, id ASC LIMIT 10`, companyID)
	if err != nil {
		return queue, err
	}
	defer rows.Close()
	for rows.Next() {
		var item accounting.DashboardExpenseQueueItem
		if err := rows.Scan(&item.ID, &item.SupplierDocumentNumber, &item.SupplierName, &item.DocumentDate, &item.GrossSatang); err != nil {
			return queue, err
		}
		queue.Items = append(queue.Items, item)
	}
	return queue, rows.Err()
}

func readOverdueInvoiceCandidates(ctx context.Context, tx *sql.Tx, companyID, asOfDate string, balances map[string]exportBalance) ([]accounting.DashboardOverdueCandidate, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, number, customer_legal_name, document_date, due_date, gross_satang
		FROM sales_documents
		WHERE company_id = ? AND type = 'invoice' AND status = 'issued' AND due_date <> '' AND due_date < ?
		ORDER BY due_date ASC, number ASC, id ASC`, companyID, asOfDate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	candidates := []accounting.DashboardOverdueCandidate{}
	for rows.Next() {
		var item accounting.DashboardOverdueCandidate
		if err := rows.Scan(&item.ID, &item.DocumentNumber, &item.CustomerName, &item.DocumentDate, &item.DueDate, &item.GrossSatang); err != nil {
			return nil, err
		}
		balance := balances["invoice/"+item.ID]
		item.CashSettledSatang = balance.cash
		item.ConfirmedWithholdingSatang = balance.withholding
		candidates = append(candidates, item)
	}
	return candidates, rows.Err()
}

func readRecentExportSnapshot(ctx context.Context, tx *sql.Tx, companyID string) (accounting.DashboardExportSnapshot, error) {
	snapshot := accounting.DashboardExportSnapshot{Jobs: []accounting.ExportJob{}}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM export_jobs WHERE company_id = ?`, companyID).Scan(&snapshot.TotalCount); err != nil {
		return snapshot, err
	}
	rows, err := tx.QueryContext(ctx, exportJobSelect+` WHERE company_id = ? ORDER BY created_at DESC, id DESC LIMIT 5`, companyID)
	if err != nil {
		return snapshot, err
	}
	defer rows.Close()
	for rows.Next() {
		job, err := scanExportJob(rows)
		if err != nil {
			return snapshot, err
		}
		snapshot.Jobs = append(snapshot.Jobs, job)
	}
	return snapshot, rows.Err()
}
