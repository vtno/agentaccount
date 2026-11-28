package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"agentaccount/accounting"
)

var _ accounting.ExportReader = (*Store)(nil)

type exportBalance struct {
	cash        int64
	withholding int64
}

func (s *Store) ExportTimeZone(ctx context.Context, companyID string) (string, error) {
	var zone string
	err := s.db.QueryRowContext(ctx, `SELECT time_zone FROM company_profiles WHERE company_id = ?`, companyID).Scan(&zone)
	if errors.Is(err, sql.ErrNoRows) {
		return "", accounting.ErrNotFound
	}
	return zone, err
}

func (s *Store) ReadExport(ctx context.Context, companyID string, filter accounting.ExportFilter) (accounting.ExportData, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return accounting.ExportData{}, err
	}
	defer tx.Rollback()
	data := accounting.ExportData{Filter: filter}
	if err := tx.QueryRowContext(ctx, `SELECT legal_name, tax_id FROM company_profiles WHERE company_id = ?`, companyID).Scan(
		&data.Metadata.CompanyLegalName, &data.Metadata.CompanyTaxID); err != nil {
		if err == sql.ErrNoRows {
			return data, accounting.ErrNotFound
		}
		return data, err
	}
	data.Metadata.CompanyID = companyID
	if data.Metadata.SourceRevision, err = exportSourceRevision(ctx, tx, companyID); err != nil {
		return data, err
	}
	if data.Metadata.SourceTimestamp, err = exportSourceTimestamp(ctx, tx, companyID); err != nil {
		return data, err
	}
	balances, err := readExportBalances(ctx, tx, companyID)
	if err != nil {
		return data, err
	}
	if data.Expenses, data.ExpenseLines, data.Tax, err = readExportExpenses(ctx, tx, companyID, filter, balances); err != nil {
		return data, err
	}
	var salesTax []accounting.ExportTax
	if data.Sales, salesTax, err = readExportSales(ctx, tx, companyID, filter, balances); err != nil {
		return data, err
	}
	data.Tax = append(data.Tax, salesTax...)
	documentDates := map[string]string{}
	for _, row := range data.Expenses {
		documentDates["expense/"+row.DocumentID] = row.DocumentDate
	}
	for _, row := range data.Sales {
		documentDates[row.DocumentType+"/"+row.DocumentID] = row.IssueDate
	}
	sort.SliceStable(data.Tax, func(i, j int) bool {
		left, right := data.Tax[i], data.Tax[j]
		leftDate, rightDate := documentDates[left.DocumentType+"/"+left.DocumentID], documentDates[right.DocumentType+"/"+right.DocumentID]
		if leftDate != rightDate {
			return leftDate < rightDate
		}
		if left.DocumentNumber != right.DocumentNumber {
			return left.DocumentNumber < right.DocumentNumber
		}
		if left.DocumentID != right.DocumentID {
			return left.DocumentID < right.DocumentID
		}
		return left.ComponentNumber < right.ComponentNumber
	})
	if data.Payments, err = readExportPayments(ctx, tx, companyID, filter, accounting.MaxExportRows); err != nil {
		return data, err
	}
	if data.Summary, err = accounting.CalculateExportSummary(data); err != nil {
		return data, err
	}
	return data, nil
}

func exportSourceRevision(ctx context.Context, tx *sql.Tx, companyID string) (string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT record_type, record_id, document_number, status, source_revision
		FROM registry_entries WHERE company_id = ? ORDER BY record_type, record_id`, companyID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	hash := sha256.New()
	for rows.Next() {
		var recordType, recordID, number, status string
		var revision uint64
		if err := rows.Scan(&recordType, &recordID, &number, &status, &revision); err != nil {
			return "", err
		}
		encoded, _ := json.Marshal([5]any{recordType, recordID, number, status, revision})
		if _, err := hash.Write(encoded); err != nil {
			return "", err
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func exportSourceTimestamp(ctx context.Context, tx *sql.Tx, companyID string) (time.Time, error) {
	rows, err := tx.QueryContext(ctx, `SELECT value FROM (
		SELECT updated_at AS value FROM company_profiles WHERE company_id = ?
		UNION ALL SELECT updated_at FROM expenses WHERE company_id = ?
		UNION ALL SELECT updated_at FROM sales_documents WHERE company_id = ?
		UNION ALL SELECT created_at FROM payments WHERE company_id = ?
		UNION ALL SELECT reversed_at FROM payment_reversals WHERE company_id = ?
		UNION ALL SELECT created_at FROM expense_purchase_links WHERE company_id = ?
		UNION ALL SELECT created_at FROM sales_document_relations WHERE company_id = ?
	)`, companyID, companyID, companyID, companyID, companyID, companyID, companyID)
	if err != nil {
		return time.Time{}, err
	}
	defer rows.Close()
	var latest time.Time
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return time.Time{}, err
		}
		parsed, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			return time.Time{}, fmt.Errorf("parse export source timestamp: %w", err)
		}
		if parsed.After(latest) {
			latest = parsed
		}
	}
	return latest.UTC(), rows.Err()
}

func readExportBalances(ctx context.Context, tx *sql.Tx, companyID string) (map[string]exportBalance, error) {
	rows, err := tx.QueryContext(ctx, `SELECT document_type, document_id, SUM(cash_satang), SUM(withholding_satang) FROM (
		SELECT a.document_type, a.document_id, a.cash_satang, a.confirmed_withholding_satang AS withholding_satang
		FROM payment_allocations a JOIN payments p ON p.company_id = a.company_id AND p.id = a.payment_id
		WHERE a.company_id = ?
		UNION ALL
		SELECT a.document_type, r.document_id, r.cash_satang, r.confirmed_withholding_satang
		FROM payment_reversal_allocations r
		JOIN payment_allocations a ON a.company_id = r.company_id AND a.id = r.allocation_id
		WHERE r.company_id = ?
	) GROUP BY document_type, document_id`, companyID, companyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]exportBalance{}
	for rows.Next() {
		var documentType, documentID string
		var value exportBalance
		if err := rows.Scan(&documentType, &documentID, &value.cash, &value.withholding); err != nil {
			return nil, err
		}
		result[documentType+"/"+documentID] = value
	}
	return result, rows.Err()
}

func exportExpenseFilterArgs(companyID string, filter accounting.ExportFilter) (string, []any) {
	where := `e.company_id = ? AND e.status = 'approved' AND e.document_date >= ? AND e.document_date <= ?`
	return where, []any{companyID, filter.PeriodStart, filter.PeriodEnd}
}

func applyRowLimit(query string, args []any, rowLimit int) (string, []any) {
	queryArgs := append([]any(nil), args...)
	if rowLimit <= 0 {
		return query, queryArgs
	}
	return query + ` LIMIT ?`, append(queryArgs, rowLimit+1)
}

func readExportExpenseHeaders(ctx context.Context, tx *sql.Tx, companyID string, filter accounting.ExportFilter, balances map[string]exportBalance, rowLimit int) ([]accounting.ExportExpense, map[string][2]int64, error) {
	if !filter.Includes("expense", "approved") {
		return []accounting.ExportExpense{}, map[string][2]int64{}, nil
	}
	where, baseArgs := exportExpenseFilterArgs(companyID, filter)
	query, args := applyRowLimit(`SELECT e.id, e.document_date, e.supplier_tax_id, e.supplier_legal_name, e.project,
		e.supplier_branch, e.taxable_base_satang, e.vat_satang, e.gross_satang, e.supplier_document_number,
		e.reference, e.status, e.remarks, e.internal_notes, e.withholding_rate_bp, e.withholding_satang
		FROM expenses e WHERE `+where+` ORDER BY e.document_date, e.id`, baseArgs, rowLimit)
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	expenses := []accounting.ExportExpense{}
	withholding := map[string][2]int64{}
	for rows.Next() {
		var row accounting.ExportExpense
		var rate, amount int64
		if err := rows.Scan(&row.DocumentID, &row.DocumentDate, &row.SupplierTaxID, &row.SupplierName, &row.Project,
			&row.SupplierBranch, &row.TaxableBaseSatang, &row.VATSatang, &row.GrossSatang, &row.SupplierDocumentNumber,
			&row.InternalReference, &row.Status, &row.Remarks, &row.InternalNotes, &rate, &amount); err != nil {
			return nil, nil, err
		}
		row.DocumentNumber = row.DocumentID
		if !filter.IncludeInternalNotes {
			row.InternalNotes = ""
		}
		balance := balances["expense/"+row.DocumentID]
		row.OutstandingSatang = row.GrossSatang - balance.cash - balance.withholding
		withholding[row.DocumentID] = [2]int64{rate, amount}
		expenses = append(expenses, row)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return expenses, withholding, nil
}

func readExportExpenses(ctx context.Context, tx *sql.Tx, companyID string, filter accounting.ExportFilter, balances map[string]exportBalance) ([]accounting.ExportExpense, []accounting.ExportExpenseLine, []accounting.ExportTax, error) {
	expenses, withholding, err := readExportExpenseHeaders(ctx, tx, companyID, filter, balances, accounting.MaxExportRows)
	if err != nil || len(expenses) == 0 {
		return expenses, []accounting.ExportExpenseLine{}, []accounting.ExportTax{}, err
	}
	where, args := exportExpenseFilterArgs(companyID, filter)
	lineRows, err := tx.QueryContext(ctx, `SELECT l.expense_id, l.line_number, l.description,
		COALESCE(po.number, pl.purchase_order_id, ''), l.category_name, l.account_mapping,
		l.base_satang, l.vat_satang, l.gross_satang, l.vat_treatment, l.vat_rate_bp
		FROM expense_lines l JOIN expenses e ON e.company_id = l.company_id AND e.id = l.expense_id
		LEFT JOIN expense_purchase_links pl ON pl.company_id = l.company_id AND pl.expense_id = l.expense_id
		LEFT JOIN purchase_orders po ON po.company_id = pl.company_id AND po.id = pl.purchase_order_id
		WHERE `+where+` ORDER BY e.document_date, e.id, l.line_number LIMIT ?`, append(args, accounting.MaxExportRows+1)...)
	if err != nil {
		return nil, nil, nil, err
	}
	defer lineRows.Close()
	categories := map[string]map[string]bool{}
	var lines []accounting.ExportExpenseLine
	var taxes []accounting.ExportTax
	expenseByID := map[string]accounting.ExportExpense{}
	for _, expense := range expenses {
		expenseByID[expense.DocumentID] = expense
	}
	for lineRows.Next() {
		var line accounting.ExportExpenseLine
		var treatment string
		var rate int64
		if err := lineRows.Scan(&line.DocumentID, &line.LineNumber, &line.Description, &line.LinkedPONumber, &line.Category,
			&line.AccountMapping, &line.TaxableBaseSatang, &line.VATSatang, &line.GrossSatang, &treatment, &rate); err != nil {
			return nil, nil, nil, err
		}
		expense := expenseByID[line.DocumentID]
		line.DocumentNumber = expense.DocumentNumber
		lines = append(lines, line)
		if categories[line.DocumentID] == nil {
			categories[line.DocumentID] = map[string]bool{}
		}
		categories[line.DocumentID][line.Category] = true
		tax := accounting.ExportTax{
			DocumentID: line.DocumentID, DocumentNumber: line.DocumentNumber, DocumentType: "expense", ComponentNumber: line.LineNumber,
			TaxInvoiceNumber: expense.SupplierDocumentNumber, TaxInvoiceDate: expense.DocumentDate, CounterpartyTaxID: expense.SupplierTaxID,
			CounterpartyBranch: expense.SupplierBranch, TaxTreatment: treatment, TaxableBaseSatang: line.TaxableBaseSatang,
			VATRateBasisPoints: rate, VATSatang: line.VATSatang,
		}
		if line.LineNumber == 1 {
			values := withholding[line.DocumentID]
			tax.WithholdingRateBasisPoints, tax.WithholdingSatang = values[0], values[1]
			if values[0] != 0 {
				tax.WithholdingBaseSatang = expense.TaxableBaseSatang
			}
		}
		taxes = append(taxes, tax)
	}
	if err := lineRows.Err(); err != nil {
		return nil, nil, nil, err
	}
	for i := range expenses {
		if len(categories[expenses[i].DocumentID]) > 1 {
			expenses[i].Category = "Split"
		} else {
			for category := range categories[expenses[i].DocumentID] {
				expenses[i].Category = category
			}
		}
	}
	return expenses, lines, taxes, nil
}

func exportSaleFilterArgs(companyID string, filter accounting.ExportFilter) (string, []any) {
	types := []string{}
	for _, documentType := range []string{"invoice", "credit_note", "debit_note"} {
		if filter.Includes(documentType, "issued") {
			types = append(types, documentType)
		}
	}
	if len(types) == 0 {
		return "1 = 0", nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?, ", len(types)), ", ")
	where := `d.company_id = ? AND d.status = 'issued' AND d.type IN (` + placeholders + `)
		AND (d.type = 'invoice' OR EXISTS (SELECT 1 FROM sales_document_relations r
			WHERE r.company_id = d.company_id AND r.source_document_id = d.id AND r.relation_type = 'adjusts'))
		AND CASE WHEN ? = 'tax_date' AND d.tax_date <> '' THEN d.tax_date ELSE d.document_date END >= ?
		AND CASE WHEN ? = 'tax_date' AND d.tax_date <> '' THEN d.tax_date ELSE d.document_date END <= ?`
	args := []any{companyID}
	for _, documentType := range types {
		args = append(args, documentType)
	}
	args = append(args, filter.DateBasis, filter.PeriodStart, filter.DateBasis, filter.PeriodEnd)
	return where, args
}

func readExportSaleHeaders(ctx context.Context, tx *sql.Tx, companyID string, filter accounting.ExportFilter, balances map[string]exportBalance, rowLimit int) ([]accounting.ExportSale, map[string]int64, error) {
	where, baseArgs := exportSaleFilterArgs(companyID, filter)
	query, args := applyRowLimit(`SELECT d.id, d.number, d.type, d.document_date, d.tax_date,
		d.customer_legal_name, d.customer_tax_id, d.customer_branch, d.project_id, COALESCE(a.source_document_number, ''),
		d.status, d.subtotal_satang, d.discount_satang, d.taxable_base_satang, d.vat_satang, d.gross_satang,
		d.withholding_rate_bp, d.withholding_satang, d.net_satang, COALESCE(a.reason, '')
		FROM sales_documents d LEFT JOIN sales_adjustments a ON a.company_id = d.company_id AND a.adjustment_id = d.id
		WHERE `+where+` ORDER BY d.document_date, d.number, d.id`, baseArgs, rowLimit)
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	sales := []accounting.ExportSale{}
	rates := map[string]int64{}
	for rows.Next() {
		var row accounting.ExportSale
		var withholdingRate int64
		if err := rows.Scan(&row.DocumentID, &row.DocumentNumber, &row.DocumentType, &row.IssueDate, &row.TaxDate,
			&row.Customer, &row.CustomerTaxID, &row.CustomerBranch, &row.Project, &row.SourceDocumentNumber, &row.Status,
			&row.SubtotalSatang, &row.DiscountSatang, &row.TaxableBaseSatang, &row.VATSatang, &row.GrossSatang,
			&withholdingRate, &row.WithholdingSatang, &row.NetDueSatang, &row.AdjustmentReason); err != nil {
			return nil, nil, err
		}
		if row.DocumentType == "debit_note" {
			row.AdjustmentSign = 1
		}
		if row.DocumentType == "credit_note" {
			row.AdjustmentSign = -1
			row.SubtotalSatang, row.DiscountSatang, row.TaxableBaseSatang = -row.SubtotalSatang, -row.DiscountSatang, -row.TaxableBaseSatang
			row.VATSatang, row.GrossSatang, row.WithholdingSatang, row.NetDueSatang = -row.VATSatang, -row.GrossSatang, -row.WithholdingSatang, -row.NetDueSatang
		}
		balance := balances["invoice/"+row.DocumentID]
		row.ReceivedSatang = balance.cash
		row.OutstandingSatang = row.GrossSatang - balance.cash - balance.withholding
		sales = append(sales, row)
		rates[row.DocumentID] = withholdingRate
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return sales, rates, nil
}

func readExportSales(ctx context.Context, tx *sql.Tx, companyID string, filter accounting.ExportFilter, balances map[string]exportBalance) ([]accounting.ExportSale, []accounting.ExportTax, error) {
	sales, rates, err := readExportSaleHeaders(ctx, tx, companyID, filter, balances, accounting.MaxExportRows)
	if err != nil || len(sales) == 0 {
		return sales, []accounting.ExportTax{}, err
	}
	where, args := exportSaleFilterArgs(companyID, filter)
	lineRows, err := tx.QueryContext(ctx, `SELECT d.id, d.number, d.type,
		COALESCE((SELECT ti.number FROM sales_adjustments a
			JOIN sales_documents ti ON ti.company_id = a.company_id AND ti.id = a.source_document_id
				AND ti.type = 'tax_invoice' AND ti.status = 'issued'
			WHERE a.company_id = d.company_id AND a.adjustment_id = d.id AND a.source_document_type = 'tax_invoice'),
		(SELECT ti.number FROM sales_document_relations r
			JOIN sales_documents ti ON ti.company_id = r.company_id AND ti.id = r.source_document_id
				AND ti.type = 'tax_invoice' AND ti.status = 'issued'
			WHERE r.company_id = d.company_id AND r.relation_type = 'references'
				AND r.target_document_id = CASE WHEN d.type = 'invoice' THEN d.id ELSE
					(SELECT a.source_document_id FROM sales_adjustments a
						WHERE a.company_id = d.company_id AND a.adjustment_id = d.id AND a.source_document_type = 'invoice') END
			ORDER BY ti.document_date, ti.number, ti.id LIMIT 1), ''),
		COALESCE((SELECT CASE WHEN ti.tax_date <> '' THEN ti.tax_date ELSE ti.document_date END FROM sales_adjustments a
			JOIN sales_documents ti ON ti.company_id = a.company_id AND ti.id = a.source_document_id
				AND ti.type = 'tax_invoice' AND ti.status = 'issued'
			WHERE a.company_id = d.company_id AND a.adjustment_id = d.id AND a.source_document_type = 'tax_invoice'),
		(SELECT CASE WHEN ti.tax_date <> '' THEN ti.tax_date ELSE ti.document_date END FROM sales_document_relations r
			JOIN sales_documents ti ON ti.company_id = r.company_id AND ti.id = r.source_document_id
				AND ti.type = 'tax_invoice' AND ti.status = 'issued'
			WHERE r.company_id = d.company_id AND r.relation_type = 'references'
				AND r.target_document_id = CASE WHEN d.type = 'invoice' THEN d.id ELSE
					(SELECT a.source_document_id FROM sales_adjustments a
						WHERE a.company_id = d.company_id AND a.adjustment_id = d.id AND a.source_document_type = 'invoice') END
			ORDER BY ti.document_date, ti.number, ti.id LIMIT 1), ''),
		d.customer_tax_id, d.customer_branch, l.line_number, l.vat_treatment, l.vat_rate_bp, l.base_satang, l.vat_satang
		FROM sales_document_lines l JOIN sales_documents d ON d.company_id = l.company_id AND d.id = l.sales_document_id
		WHERE `+where+` ORDER BY d.document_date, d.number, d.id, l.line_number LIMIT ?`, append(args, accounting.MaxExportRows+1)...)
	if err != nil {
		return nil, nil, err
	}
	defer lineRows.Close()
	var taxes []accounting.ExportTax
	saleByID := map[string]accounting.ExportSale{}
	for _, sale := range sales {
		saleByID[sale.DocumentID] = sale
	}
	for lineRows.Next() {
		var tax accounting.ExportTax
		if err := lineRows.Scan(&tax.DocumentID, &tax.DocumentNumber, &tax.DocumentType, &tax.TaxInvoiceNumber, &tax.TaxInvoiceDate,
			&tax.CounterpartyTaxID, &tax.CounterpartyBranch, &tax.ComponentNumber, &tax.TaxTreatment,
			&tax.VATRateBasisPoints, &tax.TaxableBaseSatang, &tax.VATSatang); err != nil {
			return nil, nil, err
		}
		sale := saleByID[tax.DocumentID]
		if sale.AdjustmentSign < 0 {
			tax.TaxableBaseSatang, tax.VATSatang = -tax.TaxableBaseSatang, -tax.VATSatang
		}
		if tax.ComponentNumber == 1 && sale.WithholdingSatang != 0 {
			tax.WithholdingBaseSatang, tax.WithholdingSatang = sale.TaxableBaseSatang, sale.WithholdingSatang
			tax.WithholdingRateBasisPoints = rates[sale.DocumentID]
		}
		taxes = append(taxes, tax)
	}
	return sales, taxes, lineRows.Err()
}

func exportPaymentEligibility(companyID string, filter accounting.ExportFilter, documentIDColumn string) (string, []any) {
	var conditions []string
	var args []any
	if filter.Includes("expense", "approved") {
		conditions = append(conditions, fmt.Sprintf(`(a.document_type = 'expense' AND EXISTS (
			SELECT 1 FROM expenses e WHERE e.company_id = ? AND e.id = %s AND e.status = 'approved'))`, documentIDColumn))
		args = append(args, companyID)
	}
	if filter.Includes("invoice", "issued") {
		conditions = append(conditions, fmt.Sprintf(`(a.document_type = 'invoice' AND EXISTS (
			SELECT 1 FROM sales_documents d WHERE d.company_id = ? AND d.id = %s AND d.type = 'invoice' AND d.status = 'issued'))`, documentIDColumn))
		args = append(args, companyID)
	}
	if len(conditions) == 0 {
		return "1 = 0", nil
	}
	return "(" + strings.Join(conditions, " OR ") + ")", args
}

func readExportPayments(ctx context.Context, tx *sql.Tx, companyID string, filter accounting.ExportFilter, rowLimit int) ([]accounting.ExportPayment, error) {
	eligibility, eligibilityArgs := exportPaymentEligibility(companyID, filter, "a.document_id")
	baseArgs := append([]any{companyID, filter.PeriodStart, filter.PeriodEnd}, eligibilityArgs...)
	paymentQuery, args := applyRowLimit(`SELECT p.id, p.payment_date, p.direction, p.method, a.document_type, a.document_id,
		CASE a.document_type WHEN 'expense' THEN a.document_id ELSE (
			SELECT d.number FROM sales_documents d WHERE d.company_id = a.company_id AND d.id = a.document_id
		) END, a.cash_satang, a.confirmed_withholding_satang, p.reference
		FROM payment_allocations a JOIN payments p ON p.company_id = a.company_id AND p.id = a.payment_id
		WHERE p.company_id = ? AND p.payment_date >= ? AND p.payment_date <= ? AND `+eligibility+`
		ORDER BY p.payment_date, p.id, a.document_id, a.allocation_index`, baseArgs, rowLimit)
	rows, err := tx.QueryContext(ctx, paymentQuery, args...)
	if err != nil {
		return nil, err
	}
	payments := []accounting.ExportPayment{}
	for rows.Next() {
		var row accounting.ExportPayment
		var documentType string
		if err := rows.Scan(&row.PaymentID, &row.PaymentDate, &row.Direction, &row.Method, &documentType, &row.DocumentID,
			&row.DocumentNumber, &row.CashSatang, &row.WithholdingSatang, &row.PaymentReference); err != nil {
			rows.Close()
			return nil, err
		}
		if row.Direction == "" {
			if documentType == "invoice" {
				row.Direction = "incoming"
			} else {
				row.Direction = "outgoing"
			}
		}
		payments = append(payments, row)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	location, err := time.LoadLocation(filter.TimeZone)
	if err != nil {
		return nil, err
	}
	startDate, err := time.Parse("2006-01-02", filter.PeriodStart)
	if err != nil {
		return nil, err
	}
	endDate, err := time.Parse("2006-01-02", filter.PeriodEnd)
	if err != nil {
		return nil, err
	}
	startInstant := time.Date(startDate.Year(), startDate.Month(), startDate.Day(), 0, 0, 0, 0, location).UTC()
	endInstant := time.Date(endDate.Year(), endDate.Month(), endDate.Day(), 0, 0, 0, 0, location).AddDate(0, 0, 1).UTC()
	eligibility, eligibilityArgs = exportPaymentEligibility(companyID, filter, "r.document_id")
	revBaseArgs := append([]any{companyID}, eligibilityArgs...)
	revBaseArgs = append(revBaseArgs, startInstant.Format(time.RFC3339Nano), endInstant.Format(time.RFC3339Nano))
	reversalQuery, revArgs := applyRowLimit(`SELECT r.reversal_id, p.id, v.reversed_at, p.direction, p.method,
		a.document_type, r.document_id, CASE a.document_type WHEN 'expense' THEN r.document_id ELSE (
			SELECT d.number FROM sales_documents d WHERE d.company_id = r.company_id AND d.id = r.document_id
		) END, r.cash_satang, r.confirmed_withholding_satang, p.reference
		FROM payment_reversal_allocations r JOIN payment_reversals v ON v.id = r.reversal_id
		JOIN payments p ON p.company_id = r.company_id AND p.id = r.payment_id
		JOIN payment_allocations a ON a.company_id = r.company_id AND a.id = r.allocation_id
		WHERE r.company_id = ? AND `+eligibility+`
		AND julianday(v.reversed_at) >= julianday(?) AND julianday(v.reversed_at) < julianday(?)
		ORDER BY v.reversed_at, r.reversal_id, r.document_id, r.allocation_index`, revBaseArgs, rowLimit)
	reversals, err := tx.QueryContext(ctx, reversalQuery, revArgs...)
	if err != nil {
		return nil, err
	}
	defer reversals.Close()
	for reversals.Next() {
		var row accounting.ExportPayment
		var reversedAt, documentType string
		if err := reversals.Scan(&row.PaymentID, &row.ReversedPaymentID, &reversedAt, &row.Direction, &row.Method,
			&documentType, &row.DocumentID, &row.DocumentNumber, &row.CashSatang, &row.WithholdingSatang, &row.PaymentReference); err != nil {
			return nil, err
		}
		parsed, err := time.Parse(time.RFC3339Nano, reversedAt)
		if err != nil {
			return nil, err
		}
		row.PaymentDate = parsed.In(location).Format("2006-01-02")
		if row.PaymentDate < filter.PeriodStart || row.PaymentDate > filter.PeriodEnd {
			return nil, fmt.Errorf("reversal %s is outside its SQL period filter", row.PaymentID)
		}
		if row.Direction == "" {
			if documentType == "invoice" {
				row.Direction = "incoming"
			} else {
				row.Direction = "outgoing"
			}
		}
		payments = append(payments, row)
	}
	if err := reversals.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(payments, func(i, j int) bool {
		left, right := payments[i], payments[j]
		if left.PaymentDate != right.PaymentDate {
			return left.PaymentDate < right.PaymentDate
		}
		if left.PaymentID != right.PaymentID {
			return left.PaymentID < right.PaymentID
		}
		return left.DocumentID < right.DocumentID
	})
	if rowLimit > 0 && len(payments) > rowLimit {
		payments = payments[:rowLimit+1]
	}
	return payments, nil
}
