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
	"agentaccount/money"
	"agentaccount/sales"
	"agentaccount/tax"
)

var _ accounting.SalesStore = (*Store)(nil)

func (s *Store) CreateSale(ctx context.Context, record sales.Document, entry accounting.RegistryEntry, event accounting.AuditEvent, key accounting.Idempotency) (sales.Document, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return sales.Document{}, err
	}
	defer tx.Rollback()
	if replay, ok, err := replaySaleTx(ctx, tx, record.CompanyID, key); err != nil || ok {
		return replay, err
	}
	if err := insertSale(ctx, tx, record); err != nil {
		return sales.Document{}, err
	}
	if err := insertSaleConversionTx(ctx, tx, record, event); err != nil {
		return sales.Document{}, err
	}
	if err := registerTx(ctx, tx, entry); err != nil {
		return sales.Document{}, err
	}
	if err := auditTx(ctx, tx, event); err != nil {
		return sales.Document{}, err
	}
	if key.Key != "" {
		if err := insertSaleIdempotency(ctx, tx, record, key); err != nil {
			if errors.Is(err, accounting.ErrConflict) {
				tx.Rollback()
				replayed, _, replayErr := replaySaleTx(ctx, s.db, record.CompanyID, key)
				return replayed, replayErr
			}
			return sales.Document{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return sales.Document{}, err
	}
	return record.Clone(), nil
}

func (s *Store) UpdateSale(ctx context.Context, record sales.Document, expectedVersion uint64, entry accounting.RegistryEntry, event accounting.AuditEvent, key accounting.Idempotency) (sales.Document, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return sales.Document{}, err
	}
	defer tx.Rollback()
	if replay, ok, err := replaySaleTx(ctx, tx, record.CompanyID, key); err != nil || ok {
		return replay, err
	}
	updated, finished, err := s.updateSaleTx(ctx, tx, record, expectedVersion, entry, event, key)
	if err != nil || finished {
		return updated, err
	}
	if err := tx.Commit(); err != nil {
		return sales.Document{}, err
	}
	return updated, nil
}

func (s *Store) Sale(ctx context.Context, companyID, id string) (sales.Document, error) {
	return readSale(ctx, s.db, companyID, id)
}

func (s *Store) ListSales(ctx context.Context, companyID string, filter accounting.SalesFilter) (accounting.SalesPage, error) {
	page := accounting.SalesPage{Page: filter.Page, PageSize: filter.PageSize}
	where := ` FROM sales_documents WHERE company_id = ?`
	args := []any{companyID}
	switch {
	case filter.Type != nil:
		where += ` AND type = ?`
		args = append(args, string(*filter.Type))
	case filter.Scope == "recognized":
		where += ` AND type IN ('invoice', 'credit_note', 'debit_note') AND (type = 'invoice' OR EXISTS (
			SELECT 1 FROM sales_document_relations r WHERE r.company_id = sales_documents.company_id AND r.source_document_id = sales_documents.id AND r.relation_type = 'adjusts'))`
	case filter.Scope == "all":
	default:
		where += ` AND type IN ('quotation', 'invoice')`
	}
	if filter.Status != nil {
		where += ` AND status = ?`
		args = append(args, string(*filter.Status))
	}
	if filter.Customer != "" {
		where += ` AND (customer_id = ? OR customer_legal_name = ?)`
		args = append(args, filter.Customer, filter.Customer)
	}
	if filter.Project != "" {
		where += ` AND project_id = ?`
		args = append(args, filter.Project)
	}
	dateColumn := `document_date`
	if filter.DateBasis == "tax_date" {
		dateColumn = `CASE WHEN tax_date <> '' THEN tax_date ELSE document_date END`
	}
	if filter.From != nil {
		where += ` AND ` + dateColumn + ` >= ?`
		args = append(args, dateString(*filter.From))
	}
	if filter.To != nil {
		where += ` AND ` + dateColumn + ` <= ?`
		args = append(args, dateString(*filter.To))
	}
	if filter.Query != "" {
		query := strings.ToLower(filter.Query)
		where += ` AND (instr(lower(id), ?) > 0 OR instr(lower(number), ?) > 0 OR instr(lower(customer_legal_name), ?) > 0 OR instr(lower(reference), ?) > 0 OR instr(lower(project_id), ?) > 0)`
		args = append(args, query, query, query, query, query)
	}
	sumColumn := func(column string) string {
		if filter.Scope == "recognized" {
			return fmt.Sprintf("COALESCE(SUM(CASE WHEN type = 'credit_note' THEN -%s ELSE %s END), 0)", column, column)
		}
		return fmt.Sprintf("COALESCE(SUM(%s), 0)", column)
	}
	var subtotal, discount, base, vat, gross, withholding, net int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), `+sumColumn("subtotal_satang")+`, `+sumColumn("discount_satang")+`, `+sumColumn("taxable_base_satang")+`, `+sumColumn("vat_satang")+`, `+sumColumn("gross_satang")+`, `+sumColumn("withholding_satang")+`, `+sumColumn("net_satang")+where, args...).Scan(
		&page.Total, &subtotal, &discount, &base, &vat, &gross, &withholding, &net)
	if err != nil {
		return page, err
	}
	page.Totals = sales.Totals{Subtotal: money.THB(subtotal), Discount: money.THB(discount), TaxableBase: money.THB(base), VAT: money.THB(vat), Gross: money.THB(gross), Withholding: money.THB(withholding), Net: money.THB(net)}
	page.TotalPages = (page.Total + page.PageSize - 1) / page.PageSize
	orders := map[string]string{
		"document_date_desc": dateColumn + ` DESC, id ASC`, "document_date_asc": dateColumn + ` ASC, id ASC`,
		"customer_asc": `customer_legal_name ASC, id ASC`, "gross_asc": `gross_satang ASC, id ASC`, "gross_desc": `gross_satang DESC, id ASC`,
	}
	queryArgs := append(append([]any(nil), args...), filter.PageSize, (filter.Page-1)*filter.PageSize)
	rows, err := s.db.QueryContext(ctx, `SELECT id`+where+` ORDER BY `+orders[filter.Sort]+` LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return page, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return page, err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return page, err
	}
	page.Documents = make([]sales.Document, 0, len(ids))
	for _, id := range ids {
		record, err := s.Sale(ctx, companyID, id)
		if err != nil {
			return page, err
		}
		page.Documents = append(page.Documents, record)
	}
	return page, nil
}

func (s *Store) IssuedSalesTotal(ctx context.Context, companyID string, from, to *time.Time) (accounting.IssuedSalesReport, error) {
	where := ` FROM sales_documents d WHERE d.company_id = ? AND d.status = 'issued'
		AND d.type IN ('invoice', 'credit_note', 'debit_note')
		AND (d.type = 'invoice' OR EXISTS (SELECT 1 FROM sales_document_relations r
			WHERE r.company_id = d.company_id AND r.source_document_id = d.id AND r.relation_type = 'adjusts'))`
	args := []any{companyID}
	if from != nil {
		where += ` AND d.document_date >= ?`
		args = append(args, dateString(*from))
	}
	if to != nil {
		where += ` AND d.document_date <= ?`
		args = append(args, dateString(*to))
	}
	var report accounting.IssuedSalesReport
	var subtotal, discount, base, vat, gross, withholding, net int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*),
		COALESCE(SUM(CASE d.type WHEN 'credit_note' THEN -d.subtotal_satang ELSE d.subtotal_satang END), 0),
		COALESCE(SUM(CASE d.type WHEN 'credit_note' THEN -d.discount_satang ELSE d.discount_satang END), 0),
		COALESCE(SUM(CASE d.type WHEN 'credit_note' THEN -d.taxable_base_satang ELSE d.taxable_base_satang END), 0),
		COALESCE(SUM(CASE d.type WHEN 'credit_note' THEN -d.vat_satang ELSE d.vat_satang END), 0),
		COALESCE(SUM(CASE d.type WHEN 'credit_note' THEN -d.gross_satang ELSE d.gross_satang END), 0),
		COALESCE(SUM(CASE d.type WHEN 'credit_note' THEN -d.withholding_satang ELSE d.withholding_satang END), 0),
		COALESCE(SUM(CASE d.type WHEN 'credit_note' THEN -d.net_satang ELSE d.net_satang END), 0)`+where, args...).Scan(
		&report.Count, &subtotal, &discount, &base, &vat, &gross, &withholding, &net)
	if err != nil {
		return report, err
	}
	report.Totals = sales.Totals{Subtotal: money.THB(subtotal), Discount: money.THB(discount), TaxableBase: money.THB(base), VAT: money.THB(vat), Gross: money.THB(gross), Withholding: money.THB(withholding), Net: money.THB(net)}
	return report, nil
}

func (s *Store) FindIdempotentSale(ctx context.Context, companyID string, key accounting.Idempotency) (sales.Document, bool, error) {
	if key.Key == "" {
		return sales.Document{}, false, nil
	}
	return replaySaleTx(ctx, s.db, companyID, key)
}

func replaySaleTx(ctx context.Context, q querier, companyID string, key accounting.Idempotency) (sales.Document, bool, error) {
	if key.Key == "" {
		return sales.Document{}, false, nil
	}
	var fingerprint, responseJSON string
	err := q.QueryRowContext(ctx, `SELECT fingerprint, response_json FROM idempotency_keys WHERE company_id = ? AND key = ?`, companyID, key.Key).Scan(&fingerprint, &responseJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return sales.Document{}, false, nil
	}
	if err != nil {
		return sales.Document{}, false, err
	}
	if fingerprint != key.Fingerprint || responseJSON == "" {
		return sales.Document{}, false, accounting.ErrIdempotencyConflict
	}
	var record sales.Document
	if err := json.Unmarshal([]byte(responseJSON), &record); err != nil {
		return sales.Document{}, false, fmt.Errorf("decode idempotent sales result: %w", err)
	}
	return record.Clone(), true, nil
}

func insertSaleIdempotency(ctx context.Context, tx *sql.Tx, record sales.Document, key accounting.Idempotency) error {
	responseJSON, err := json.Marshal(record)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO idempotency_keys (company_id, key, fingerprint, record_id, created_at, response_json) VALUES (?, ?, ?, ?, ?, ?)`,
		record.CompanyID, key.Key, key.Fingerprint, record.ID, timeString(record.UpdatedAt), responseJSON)
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return fmt.Errorf("%w: %v", accounting.ErrConflict, err)
	}
	return err
}

func validateSaleReferences(ctx context.Context, tx *sql.Tx, record sales.Document) error {
	if record.Customer.CustomerID != "" {
		var role string
		err := tx.QueryRowContext(ctx, `SELECT role FROM contacts WHERE company_id = ? AND id = ?`, record.CompanyID, record.Customer.CustomerID).Scan(&role)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && role != "customer" && role != "both") {
			return sales.NewValidationError(-1, "customer_id", fmt.Errorf("%w: customer must be a same-company customer contact", sales.ErrInvalid))
		}
		if err != nil {
			return err
		}
	}
	if record.ProjectID != "" {
		var exists int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM projects WHERE company_id = ? AND id = ?`, record.CompanyID, record.ProjectID).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return sales.NewValidationError(-1, "project_id", fmt.Errorf("%w: project must belong to the same company", sales.ErrInvalid))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func insertSale(ctx context.Context, tx *sql.Tx, record sales.Document) error {
	if err := validateFiscalSaleTx(ctx, tx, record); err != nil {
		return err
	}
	if err := validateAdjustmentSaleTx(ctx, tx, record); err != nil {
		return err
	}
	if err := validateSaleReferences(ctx, tx, record); err != nil {
		return err
	}
	totals, err := record.Totals()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO sales_documents (
		id, company_id, type, version, status, customer_id, customer_legal_name, customer_tax_id, customer_branch, customer_address,
		customer_email, customer_phone, document_date, due_date, project_id, reference, remarks, internal_notes, withholding_rate_bp, rounding_policy,
		subtotal_satang, discount_satang, taxable_base_satang, vat_satang, gross_satang, withholding_satang, net_satang, created_by, created_at, updated_at,
		number, issuer_legal_name, issuer_address, issuer_tax_id, issuer_branch, issuer_language, issuer_contact_email, issuer_website, issuer_include_signature, issuer_include_stamp,
		issued_by, issued_at, accepted_by, accepted_at, rejected_by, rejected_at, rejection_reason, voided_by, voided_at, void_reason, source_quotation_id,
		source_invoice_id, source_invoice_number, source_invoice_issued_at, tax_date, tax_timing_approved_by
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		record.ID, record.CompanyID, record.Type, record.Version, record.Status,
		record.Customer.CustomerID, record.Customer.LegalName, record.Customer.TaxID, record.Customer.Branch, record.Customer.Address,
		record.Customer.Email, record.Customer.Phone, dateString(record.DocumentDate), dateString(record.DueDate), record.ProjectID,
		record.Reference, record.Remarks, record.InternalNotes, record.WithholdingRate.BasisPoints(), record.RoundingPolicy,
		totals.Subtotal.Satang(), totals.Discount.Satang(), totals.TaxableBase.Satang(), totals.VAT.Satang(), totals.Gross.Satang(),
		totals.Withholding.Satang(), totals.Net.Satang(), record.CreatedBy, timeString(record.CreatedAt), timeString(record.UpdatedAt),
		record.Number, record.Issuer.LegalName, record.Issuer.Address, record.Issuer.TaxID, record.Issuer.Branch, record.Issuer.Language,
		record.Issuer.ContactEmail, record.Issuer.Website, record.Issuer.IncludeSignature, record.Issuer.IncludeStamp, record.IssuedBy, nullableTimeString(record.IssuedAt),
		record.AcceptedBy, nullableTimeString(record.AcceptedAt), record.RejectedBy, nullableTimeString(record.RejectedAt), record.RejectionReason,
		record.VoidedBy, nullableTimeString(record.VoidedAt), record.VoidReason, record.SourceQuotationID,
		record.SourceInvoiceID, record.SourceInvoiceNumber, nullableTimeString(record.SourceInvoiceIssuedAt), dateString(record.TaxDate), record.TaxTimingApprovedBy)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return accounting.ErrConflict
		}
		return err
	}
	if err := insertSaleLines(ctx, tx, record); err != nil {
		return err
	}
	if err := insertReceiptAllocations(ctx, tx, record); err != nil {
		return err
	}
	if err := insertSaleAdjustment(ctx, tx, record); err != nil {
		return err
	}
	return saveDocumentAssetsTx(ctx, tx, record.CompanyID, string(record.Type), record.ID, record.IssuedAt, salesIssuerAssets(record))
}

func insertSaleLines(ctx context.Context, tx *sql.Tx, record sales.Document) error {
	lineTotals, err := record.LineTotals()
	if err != nil {
		return err
	}
	for i, line := range record.Lines {
		totals := lineTotals[i]
		if _, err := tx.ExecContext(ctx, `INSERT INTO sales_document_lines (
			company_id, sales_document_id, line_number, description, quantity, unit, unit_price_satang, unit_price_set,
			discount_satang, vat_treatment, vat_rate_bp, vat_rate_set, subtotal_satang, base_satang, vat_satang, gross_satang
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			record.CompanyID, record.ID, line.Number, line.Description, line.Quantity.String(), line.Unit,
			line.UnitPrice.Satang(), line.UnitPriceSet || line.UnitPrice != 0, line.Discount.Satang(), line.VATTreatment,
			line.VATRate.BasisPoints(), line.VATRateSet || line.VATRate != 0,
			totals.Subtotal.Satang(), totals.Base.Satang(), totals.VAT.Satang(), totals.Gross.Satang()); err != nil {
			return err
		}
	}
	return nil
}

func readSale(ctx context.Context, q querier, companyID, id string) (sales.Document, error) {
	row := q.QueryRowContext(ctx, `SELECT id, company_id, type, version, status, customer_id, customer_legal_name, customer_tax_id,
		customer_branch, customer_address, customer_email, customer_phone, document_date, due_date, project_id, reference, remarks,
		internal_notes, withholding_rate_bp, rounding_policy, created_by, created_at, updated_at,
		number, issuer_legal_name, issuer_address, issuer_tax_id, issuer_branch, issuer_language, issuer_contact_email, issuer_website, issuer_include_signature, issuer_include_stamp,
		issued_by, issued_at, accepted_by, accepted_at, rejected_by, rejected_at, rejection_reason, voided_by, voided_at, void_reason, source_quotation_id,
		source_invoice_id, source_invoice_number, source_invoice_issued_at, tax_date, tax_timing_approved_by,
		subtotal_satang, discount_satang, taxable_base_satang, vat_satang, gross_satang, withholding_satang, net_satang,
		receipt_outstanding_cash_satang, receipt_outstanding_withholding_satang FROM sales_documents WHERE company_id = ? AND id = ?`, companyID, id)
	var record sales.Document
	var documentType, status, documentDate, dueDate, taxDate, createdAt, updatedAt string
	var issuedAt, acceptedAt, rejectedAt, voidedAt, sourceInvoiceIssuedAt sql.NullString
	var receiptOutstandingCash, receiptOutstandingWithholding sql.NullInt64
	var withholdingRate int64
	err := row.Scan(&record.ID, &record.CompanyID, &documentType, &record.Version, &status,
		&record.Customer.CustomerID, &record.Customer.LegalName, &record.Customer.TaxID, &record.Customer.Branch, &record.Customer.Address,
		&record.Customer.Email, &record.Customer.Phone, &documentDate, &dueDate, &record.ProjectID, &record.Reference, &record.Remarks,
		&record.InternalNotes, &withholdingRate, &record.RoundingPolicy, &record.CreatedBy, &createdAt, &updatedAt,
		&record.Number, &record.Issuer.LegalName, &record.Issuer.Address, &record.Issuer.TaxID, &record.Issuer.Branch, &record.Issuer.Language,
		&record.Issuer.ContactEmail, &record.Issuer.Website, &record.Issuer.IncludeSignature, &record.Issuer.IncludeStamp, &record.IssuedBy, &issuedAt, &record.AcceptedBy, &acceptedAt,
		&record.RejectedBy, &rejectedAt, &record.RejectionReason, &record.VoidedBy, &voidedAt, &record.VoidReason, &record.SourceQuotationID,
		&record.SourceInvoiceID, &record.SourceInvoiceNumber, &sourceInvoiceIssuedAt, &taxDate, &record.TaxTimingApprovedBy,
		&record.TotalSnapshot.Subtotal, &record.TotalSnapshot.Discount, &record.TotalSnapshot.TaxableBase, &record.TotalSnapshot.VAT,
		&record.TotalSnapshot.Gross, &record.TotalSnapshot.Withholding, &record.TotalSnapshot.Net,
		&receiptOutstandingCash, &receiptOutstandingWithholding)
	if errors.Is(err, sql.ErrNoRows) {
		return sales.Document{}, accounting.ErrNotFound
	}
	if err != nil {
		return sales.Document{}, fmt.Errorf("read sales document: %w", err)
	}
	record.Type, record.Status, record.WithholdingRate = sales.Type(documentType), sales.Status(status), tax.Rate(withholdingRate)
	if receiptOutstandingCash.Valid != receiptOutstandingWithholding.Valid {
		return sales.Document{}, fmt.Errorf("read sales document: incomplete receipt balance snapshot")
	}
	if receiptOutstandingCash.Valid {
		record.ReceiptBalance = &sales.ReceiptBalanceSnapshot{
			OutstandingCash: money.THB(receiptOutstandingCash.Int64), OutstandingWithholding: money.THB(receiptOutstandingWithholding.Int64),
		}
	}
	if record.DocumentDate, err = parseSaleDate(documentDate); err != nil {
		return sales.Document{}, err
	}
	if record.DueDate, err = parseSaleDate(dueDate); err != nil {
		return sales.Document{}, err
	}
	if record.TaxDate, err = parseSaleDate(taxDate); err != nil {
		return sales.Document{}, err
	}
	if record.SourceInvoiceIssuedAt, err = nullableTime(sourceInvoiceIssuedAt); err != nil {
		return sales.Document{}, err
	}
	if record.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt); err != nil {
		return sales.Document{}, err
	}
	if record.UpdatedAt, err = time.Parse(time.RFC3339Nano, updatedAt); err != nil {
		return sales.Document{}, err
	}
	if record.IssuedAt, err = nullableTime(issuedAt); err != nil {
		return sales.Document{}, err
	}
	if record.AcceptedAt, err = nullableTime(acceptedAt); err != nil {
		return sales.Document{}, err
	}
	if record.RejectedAt, err = nullableTime(rejectedAt); err != nil {
		return sales.Document{}, err
	}
	if record.VoidedAt, err = nullableTime(voidedAt); err != nil {
		return sales.Document{}, err
	}
	rows, err := q.QueryContext(ctx, `SELECT line_number, description, quantity, unit, unit_price_satang, unit_price_set,
		discount_satang, vat_treatment, vat_rate_bp, vat_rate_set, subtotal_satang, base_satang, vat_satang, gross_satang FROM sales_document_lines
		WHERE company_id = ? AND sales_document_id = ? ORDER BY line_number`, companyID, id)
	if err != nil {
		return sales.Document{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var line sales.Line
		var lineTotals sales.LineTotals
		var quantity, treatment string
		var unitPrice, discount, vatRate int64
		if err := rows.Scan(&line.Number, &line.Description, &quantity, &line.Unit, &unitPrice, &line.UnitPriceSet,
			&discount, &treatment, &vatRate, &line.VATRateSet, &lineTotals.Subtotal, &lineTotals.Base, &lineTotals.VAT, &lineTotals.Gross); err != nil {
			return sales.Document{}, err
		}
		if line.Quantity, err = money.ParseDecimal(quantity); err != nil {
			return sales.Document{}, err
		}
		line.UnitPrice, line.Discount = money.THB(unitPrice), money.THB(discount)
		lineTotals.Discount = line.Discount
		line.VATTreatment, line.VATRate = tax.VATTreatment(treatment), tax.Rate(vatRate)
		record.Lines = append(record.Lines, line)
		record.LineTotalSnapshots = append(record.LineTotalSnapshots, lineTotals)
	}
	if err := rows.Err(); err != nil {
		return sales.Document{}, err
	}
	if err := rows.Close(); err != nil {
		return sales.Document{}, err
	}
	record.PaymentSnapshots, err = readReceiptAllocations(ctx, q, companyID, id)
	if err != nil {
		return sales.Document{}, err
	}
	if err := readSaleAdjustment(ctx, q, &record); err != nil {
		return sales.Document{}, err
	}
	assets, err := readDocumentAssets(ctx, q, companyID, string(record.Type), id)
	if err != nil {
		return sales.Document{}, err
	}
	record.Issuer.LogoAssetID = assets.logo
	record.Issuer.SignatureAssetID = assets.signature
	record.Issuer.StampAssetID = assets.stamp
	return record, nil
}

func parseSaleDate(value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	return time.Parse("2006-01-02", value)
}
