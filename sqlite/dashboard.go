package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"

	"agentaccount/accounting"
)

var _ accounting.DashboardReader = (*Store)(nil)

// ReadDashboard reads a consistent, reconciled overview snapshot inside one read-only transaction.
func (s *Store) ReadDashboard(ctx context.Context, companyID string, filter accounting.DashboardFilter, asOfDate string, now time.Time, includeExports bool) (accounting.Dashboard, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return accounting.Dashboard{}, err
	}
	defer tx.Rollback()

	report := accounting.Dashboard{Filter: filter}
	report.Metadata.CompanyID = companyID
	report.Metadata.Currency = "THB"
	report.Metadata.AsOfDate = asOfDate
	if err := tx.QueryRowContext(ctx, `SELECT legal_name, tax_id FROM company_profiles WHERE company_id = ?`, companyID).Scan(
		&report.Metadata.CompanyLegalName, &report.Metadata.CompanyTaxID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return accounting.Dashboard{}, accounting.ErrNotFound
		}
		return accounting.Dashboard{}, err
	}
	if report.Metadata.SourceRevision, err = exportSourceRevision(ctx, tx, companyID); err != nil {
		return accounting.Dashboard{}, err
	}
	if report.Metadata.SourceTimestamp, err = exportSourceTimestamp(ctx, tx, companyID); err != nil {
		return accounting.Dashboard{}, err
	}
	balances, err := readExportBalances(ctx, tx, companyID)
	if err != nil {
		return accounting.Dashboard{}, err
	}

	exportFilter := filter.ExportFilter()
	expenses, expenseWHT, err := readExportExpenseHeaders(ctx, tx, companyID, exportFilter, balances, 0)
	if err != nil {
		return accounting.Dashboard{}, err
	}
	salesRows, _, err := readExportSaleHeaders(ctx, tx, companyID, exportFilter, balances, 0)
	if err != nil {
		return accounting.Dashboard{}, err
	}
	payments, err := readExportPayments(ctx, tx, companyID, exportFilter, 0)
	if err != nil {
		return accounting.Dashboard{}, err
	}

	exportData := accounting.ExportData{
		Filter: exportFilter, Expenses: expenses, Sales: salesRows, Payments: payments,
	}
	if report.ExportSummary, err = accounting.CalculateExportSummary(exportData); err != nil {
		return accounting.Dashboard{}, err
	}
	if report.Measures.IssuedSales, report.Measures.OutstandingReceivables, err = aggregateSalesAndReceivables(salesRows, balances, filter.DateBasis); err != nil {
		return accounting.Dashboard{}, err
	}
	if report.Measures.ApprovedExpenses, report.Measures.OutstandingPayables, err = aggregateExpensesAndPayables(expenses, expenseWHT, balances); err != nil {
		return accounting.Dashboard{}, err
	}
	if report.Measures.CashMovement, err = aggregateCashMovement(payments); err != nil {
		return accounting.Dashboard{}, err
	}
	if report.Measures.OpenPurchaseCommitments, err = readOpenPurchaseCommitments(ctx, tx, companyID, filter); err != nil {
		return accounting.Dashboard{}, err
	}
	if report.Trend, err = buildDashboardTrend(filter, salesRows, expenses, payments); err != nil {
		return accounting.Dashboard{}, err
	}
	if report.Queues, err = readDashboardQueues(ctx, tx, companyID, asOfDate, now, balances, includeExports); err != nil {
		return accounting.Dashboard{}, err
	}
	return report, nil
}

func addDashboardSatang(left, right int64) (int64, error) {
	result := left + right
	if (right > 0 && result < left) || (right < 0 && result > left) {
		return 0, fmt.Errorf("%w: monetary total overflows satang", accounting.ErrDashboardInvalid)
	}
	return result, nil
}

func addToSatang(target *int64, delta int64) error {
	next, err := addDashboardSatang(*target, delta)
	if err != nil {
		return err
	}
	*target = next
	return nil
}

func aggregateSalesAndReceivables(salesRows []accounting.ExportSale, balances map[string]exportBalance, dateBasis string) (accounting.DashboardSalesMeasure, accounting.DashboardBalanceMeasure, error) {
	salesMeasure := accounting.DashboardSalesMeasure{
		DateBasis:      dateBasis,
		DocumentStates: []string{"issued"},
		DocumentTypes:  []string{"invoice", "credit_note", "debit_note"},
		Count:          len(salesRows),
	}
	receivables := accounting.DashboardBalanceMeasure{
		DateBasis:      dateBasis,
		DocumentStates: []string{"issued"},
		DocumentCount:  len(salesRows),
	}
	for _, row := range salesRows {
		switch row.DocumentType {
		case "invoice":
			salesMeasure.InvoiceCount++
		case "credit_note":
			salesMeasure.CreditNoteCount++
		case "debit_note":
			salesMeasure.DebitNoteCount++
		}
		if err := addToSatang(&salesMeasure.TaxableBaseSatang, row.TaxableBaseSatang); err != nil {
			return salesMeasure, receivables, err
		}
		if err := addToSatang(&salesMeasure.VATSatang, row.VATSatang); err != nil {
			return salesMeasure, receivables, err
		}
		if err := addToSatang(&salesMeasure.GrossSatang, row.GrossSatang); err != nil {
			return salesMeasure, receivables, err
		}
		if err := addToSatang(&salesMeasure.ExpectedWithholdingSatang, row.WithholdingSatang); err != nil {
			return salesMeasure, receivables, err
		}

		balance := balances["invoice/"+row.DocumentID]
		cashDue, err := addDashboardSatang(row.GrossSatang, -row.WithholdingSatang)
		if err != nil {
			return salesMeasure, receivables, err
		}
		outstandingCash, err := addDashboardSatang(cashDue, -balance.cash)
		if err != nil {
			return salesMeasure, receivables, err
		}
		outstandingWHT, err := addDashboardSatang(row.WithholdingSatang, -balance.withholding)
		if err != nil {
			return salesMeasure, receivables, err
		}
		if row.DocumentType == "invoice" && row.OutstandingSatang > 0 {
			receivables.OpenDocumentCount++
		}
		for _, pair := range []struct {
			dest *int64
			val  int64
		}{
			{&receivables.GrossSatang, row.GrossSatang},
			{&receivables.CashSettledSatang, balance.cash},
			{&receivables.ExpectedWithholdingSatang, row.WithholdingSatang},
			{&receivables.ConfirmedWithholdingSatang, balance.withholding},
			{&receivables.OutstandingCashSatang, outstandingCash},
			{&receivables.OutstandingWithholdingSatang, outstandingWHT},
			{&receivables.OutstandingTotalSatang, row.OutstandingSatang},
		} {
			if err := addToSatang(pair.dest, pair.val); err != nil {
				return salesMeasure, receivables, err
			}
		}
	}
	return salesMeasure, receivables, nil
}

func aggregateExpensesAndPayables(expenses []accounting.ExportExpense, expenseWHT map[string][2]int64, balances map[string]exportBalance) (accounting.DashboardExpenseMeasure, accounting.DashboardBalanceMeasure, error) {
	expenseMeasure := accounting.DashboardExpenseMeasure{
		DateBasis:      "document_date",
		DocumentStates: []string{"approved"},
		Count:          len(expenses),
	}
	payables := accounting.DashboardBalanceMeasure{
		DateBasis:      "document_date",
		DocumentStates: []string{"approved"},
		DocumentCount:  len(expenses),
	}
	for _, row := range expenses {
		expectedWHT := expenseWHT[row.DocumentID][1]
		if err := addToSatang(&expenseMeasure.TaxableBaseSatang, row.TaxableBaseSatang); err != nil {
			return expenseMeasure, payables, err
		}
		if err := addToSatang(&expenseMeasure.VATSatang, row.VATSatang); err != nil {
			return expenseMeasure, payables, err
		}
		if err := addToSatang(&expenseMeasure.GrossSatang, row.GrossSatang); err != nil {
			return expenseMeasure, payables, err
		}
		if err := addToSatang(&expenseMeasure.ExpectedWithholdingSatang, expectedWHT); err != nil {
			return expenseMeasure, payables, err
		}

		balance := balances["expense/"+row.DocumentID]
		cashDue, err := addDashboardSatang(row.GrossSatang, -expectedWHT)
		if err != nil {
			return expenseMeasure, payables, err
		}
		outstandingCash, err := addDashboardSatang(cashDue, -balance.cash)
		if err != nil {
			return expenseMeasure, payables, err
		}
		outstandingWHT, err := addDashboardSatang(expectedWHT, -balance.withholding)
		if err != nil {
			return expenseMeasure, payables, err
		}
		if row.OutstandingSatang > 0 {
			payables.OpenDocumentCount++
		}
		for _, pair := range []struct {
			dest *int64
			val  int64
		}{
			{&payables.GrossSatang, row.GrossSatang},
			{&payables.CashSettledSatang, balance.cash},
			{&payables.ExpectedWithholdingSatang, expectedWHT},
			{&payables.ConfirmedWithholdingSatang, balance.withholding},
			{&payables.OutstandingCashSatang, outstandingCash},
			{&payables.OutstandingWithholdingSatang, outstandingWHT},
			{&payables.OutstandingTotalSatang, row.OutstandingSatang},
		} {
			if err := addToSatang(pair.dest, pair.val); err != nil {
				return expenseMeasure, payables, err
			}
		}
	}
	return expenseMeasure, payables, nil
}

func aggregateCashMovement(payments []accounting.ExportPayment) (accounting.DashboardCashMeasure, error) {
	cash := accounting.DashboardCashMeasure{
		DateBasis:              "payment_date",
		PaymentAllocationCount: len(payments),
	}
	for _, row := range payments {
		switch row.Direction {
		case "incoming":
			if row.CashSatang != 0 {
				cash.IncomingCount++
				if err := addToSatang(&cash.IncomingCashSatang, row.CashSatang); err != nil {
					return cash, err
				}
			}
			if row.WithholdingSatang != 0 {
				cash.ConfirmedWithholdingCount++
				if err := addToSatang(&cash.IncomingConfirmedWithholdingSatang, row.WithholdingSatang); err != nil {
					return cash, err
				}
			}
		case "outgoing":
			if row.CashSatang != 0 {
				cash.OutgoingCount++
				if err := addToSatang(&cash.OutgoingCashSatang, row.CashSatang); err != nil {
					return cash, err
				}
			}
			if row.WithholdingSatang != 0 {
				cash.ConfirmedWithholdingCount++
				if err := addToSatang(&cash.OutgoingConfirmedWithholdingSatang, row.WithholdingSatang); err != nil {
					return cash, err
				}
			}
		default:
			return cash, fmt.Errorf("%w: payment %s has invalid direction", accounting.ErrDashboardInvalid, row.PaymentID)
		}
	}
	var err error
	cash.NetCashMovementSatang, err = addDashboardSatang(cash.IncomingCashSatang, -cash.OutgoingCashSatang)
	if err != nil {
		return cash, err
	}
	cash.ConfirmedWithholdingSatang, err = addDashboardSatang(cash.IncomingConfirmedWithholdingSatang, cash.OutgoingConfirmedWithholdingSatang)
	if err != nil {
		return cash, err
	}
	return cash, nil
}

func readOpenPurchaseCommitments(ctx context.Context, tx *sql.Tx, companyID string, filter accounting.DashboardFilter) (accounting.DashboardCommitmentMeasure, error) {
	commitments := accounting.DashboardCommitmentMeasure{
		DateBasis:            "document_date",
		DocumentStates:       []string{"issued"},
		ExcludedFromExpenses: true,
	}
	rows, err := tx.QueryContext(ctx, `SELECT p.taxable_base_satang, p.vat_satang, p.gross_satang, p.net_satang,
		EXISTS (
			SELECT 1 FROM expense_purchase_links l
			JOIN expenses e ON e.company_id = l.company_id AND e.id = l.expense_id
			WHERE l.company_id = p.company_id AND l.purchase_order_id = p.id AND e.status = 'approved'
		)
		FROM purchase_orders p
		WHERE p.company_id = ? AND p.status = 'issued' AND p.document_date >= ? AND p.document_date <= ?`,
		companyID, filter.PeriodStart, filter.PeriodEnd)
	if err != nil {
		return commitments, err
	}
	defer rows.Close()
	for rows.Next() {
		var base, vat, gross, net int64
		var hasApprovedBill bool
		if err := rows.Scan(&base, &vat, &gross, &net, &hasApprovedBill); err != nil {
			return commitments, err
		}
		commitments.Count++
		if hasApprovedBill {
			commitments.LinkedBillCount++
		}
		if err := addToSatang(&commitments.TaxableBaseSatang, base); err != nil {
			return commitments, err
		}
		if err := addToSatang(&commitments.VATSatang, vat); err != nil {
			return commitments, err
		}
		if err := addToSatang(&commitments.GrossSatang, gross); err != nil {
			return commitments, err
		}
		if err := addToSatang(&commitments.NetSatang, net); err != nil {
			return commitments, err
		}
	}
	return commitments, rows.Err()
}

func buildDashboardTrend(filter accounting.DashboardFilter, salesRows []accounting.ExportSale, expenses []accounting.ExportExpense, payments []accounting.ExportPayment) (accounting.DashboardTrend, error) {
	granularity, err := accounting.DashboardTrendGranularity(filter.PeriodStart, filter.PeriodEnd)
	if err != nil {
		return accounting.DashboardTrend{}, err
	}
	byKey := map[string]*accounting.DashboardTrendBucket{}
	bucket := func(date string) *accounting.DashboardTrendBucket {
		key := accounting.DashboardTrendBucketKey(date, granularity)
		entry, ok := byKey[key]
		if !ok {
			entry = &accounting.DashboardTrendBucket{Bucket: key}
			byKey[key] = entry
		}
		return entry
	}
	for _, row := range salesRows {
		effectiveDate := row.IssueDate
		if filter.DateBasis == "tax_date" && row.TaxDate != "" {
			effectiveDate = row.TaxDate
		}
		if err := addToSatang(&bucket(effectiveDate).IssuedSalesSatang, row.GrossSatang); err != nil {
			return accounting.DashboardTrend{}, err
		}
	}
	for _, row := range expenses {
		if err := addToSatang(&bucket(row.DocumentDate).ApprovedExpensesSatang, row.GrossSatang); err != nil {
			return accounting.DashboardTrend{}, err
		}
	}
	for _, row := range payments {
		target := &bucket(row.PaymentDate).OutgoingCashSatang
		if row.Direction == "incoming" {
			target = &bucket(row.PaymentDate).IncomingCashSatang
		}
		if err := addToSatang(target, row.CashSatang); err != nil {
			return accounting.DashboardTrend{}, err
		}
	}
	keys := make([]string, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	buckets := make([]accounting.DashboardTrendBucket, 0, len(keys))
	for _, key := range keys {
		entry := *byKey[key]
		entry.NetCashMovementSatang, err = addDashboardSatang(entry.IncomingCashSatang, -entry.OutgoingCashSatang)
		if err != nil {
			return accounting.DashboardTrend{}, err
		}
		buckets = append(buckets, entry)
	}
	return accounting.DashboardTrend{Granularity: granularity, Buckets: buckets}, nil
}

func readDashboardQueues(ctx context.Context, tx *sql.Tx, companyID, asOfDate string, now time.Time, balances map[string]exportBalance, includeExports bool) (accounting.DashboardQueues, error) {
	queues := accounting.DashboardQueues{AsOfDate: asOfDate}
	var err error
	if queues.Drafts, err = readDraftQueue(ctx, tx, companyID); err != nil {
		return queues, err
	}
	if queues.ExpensesAwaitingReview, err = readSubmittedExpenseQueue(ctx, tx, companyID); err != nil {
		return queues, err
	}
	if queues.OverdueInvoices, err = readOverdueInvoiceQueue(ctx, tx, companyID, asOfDate, balances); err != nil {
		return queues, err
	}
	if includeExports {
		exports, err := readRecentExportsQueue(ctx, tx, companyID, now)
		if err != nil {
			return queues, err
		}
		queues.RecentExports = &exports
	}
	return queues, nil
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
	queue.TotalCount = queue.ExpenseCount + queue.PurchaseOrderCount + queue.SalesCount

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
		switch item.RecordType {
		case "expense":
			item.WebURL = "/expenses/" + item.ID
		case "purchase_order":
			item.WebURL = "/purchases/" + item.ID
		default:
			item.WebURL = "/sales/" + item.ID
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
		item.WebURL = "/expenses/" + item.ID
		queue.Items = append(queue.Items, item)
	}
	return queue, rows.Err()
}

func readOverdueInvoiceQueue(ctx context.Context, tx *sql.Tx, companyID, asOfDate string, balances map[string]exportBalance) (accounting.DashboardOverdueQueue, error) {
	queue := accounting.DashboardOverdueQueue{Items: []accounting.DashboardOverdueItem{}}
	asOfParsed, err := time.Parse("2006-01-02", asOfDate)
	if err != nil {
		return queue, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, number, customer_legal_name, document_date, due_date, gross_satang
		FROM sales_documents
		WHERE company_id = ? AND type = 'invoice' AND status = 'issued' AND due_date <> '' AND due_date < ?
		ORDER BY due_date ASC, number ASC, id ASC`, companyID, asOfDate)
	if err != nil {
		return queue, err
	}
	defer rows.Close()
	for rows.Next() {
		var item accounting.DashboardOverdueItem
		if err := rows.Scan(&item.ID, &item.DocumentNumber, &item.CustomerName, &item.DocumentDate, &item.DueDate, &item.GrossSatang); err != nil {
			return queue, err
		}
		balance := balances["invoice/"+item.ID]
		item.OutstandingSatang = item.GrossSatang - balance.cash - balance.withholding
		if item.OutstandingSatang <= 0 {
			continue
		}
		dueParsed, err := time.Parse("2006-01-02", item.DueDate)
		if err != nil {
			return queue, fmt.Errorf("parse overdue invoice %s due date: %w", item.ID, err)
		}
		item.DaysOverdue = int(asOfParsed.Sub(dueParsed) / (24 * time.Hour))
		item.WebURL = "/sales/" + item.ID
		queue.TotalCount++
		if err := addToSatang(&queue.TotalOutstandingSatang, item.OutstandingSatang); err != nil {
			return queue, err
		}
		if len(queue.Items) < 10 {
			queue.Items = append(queue.Items, item)
		}
	}
	return queue, rows.Err()
}

func readRecentExportsQueue(ctx context.Context, tx *sql.Tx, companyID string, now time.Time) (accounting.DashboardExportQueue, error) {
	queue := accounting.DashboardExportQueue{Items: []accounting.DashboardExportItem{}}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM export_jobs WHERE company_id = ?`, companyID).Scan(&queue.TotalCount); err != nil {
		return queue, err
	}
	rows, err := tx.QueryContext(ctx, exportJobSelect+` WHERE company_id = ? ORDER BY created_at DESC, id DESC LIMIT 5`, companyID)
	if err != nil {
		return queue, err
	}
	defer rows.Close()
	nowUTC := now.UTC()
	for rows.Next() {
		job, err := scanExportJob(rows)
		if err != nil {
			return queue, err
		}
		expired := !nowUTC.Before(job.ExpiresAt)
		queue.Items = append(queue.Items, accounting.DashboardExportItem{
			ID:          job.ID,
			Status:      job.Status,
			PeriodStart: job.Filter.PeriodStart,
			PeriodEnd:   job.Filter.PeriodEnd,
			DateBasis:   job.Filter.DateBasis,
			Filename:    job.Filename,
			CreatedAt:   job.CreatedAt,
			ExpiresAt:   job.ExpiresAt,
			Expired:     expired,
			WebURL:      job.WebURL,
			CanDownload: job.Status == accounting.ExportSucceeded && !expired,
		})
	}
	return queue, rows.Err()
}
