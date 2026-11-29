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
	"agentaccount/money"
	"agentaccount/purchase"
	"agentaccount/tax"
)

var _ accounting.PurchaseStore = (*Store)(nil)

func (s *Store) CreatePurchase(ctx context.Context, record purchase.Order, entry accounting.RegistryEntry, event accounting.AuditEvent, key accounting.Idempotency) (purchase.Order, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return purchase.Order{}, err
	}
	defer tx.Rollback()
	if replay, ok, err := replayPurchaseTx(ctx, tx, record.CompanyID, key); err != nil || ok {
		return replay, err
	}
	if err := insertPurchase(ctx, tx, record); err != nil {
		return purchase.Order{}, err
	}
	if err := registerTx(ctx, tx, entry); err != nil {
		return purchase.Order{}, err
	}
	if err := auditTx(ctx, tx, event); err != nil {
		return purchase.Order{}, err
	}
	if key.Key != "" {
		responseJSON, err := json.Marshal(record)
		if err != nil {
			return purchase.Order{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO idempotency_keys (company_id, key, fingerprint, record_id, created_at, response_json) VALUES (?, ?, ?, ?, ?, ?)`,
			record.CompanyID, key.Key, key.Fingerprint, record.ID, timeString(record.UpdatedAt), responseJSON); err != nil {
			if strings.Contains(err.Error(), "UNIQUE constraint failed") {
				tx.Rollback()
				replayed, _, replayErr := replayPurchaseTx(ctx, s.db, record.CompanyID, key)
				if replayErr == nil {
					return replayed, nil
				}
				return purchase.Order{}, replayErr
			}
			return purchase.Order{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return purchase.Order{}, err
	}
	return record.Clone(), nil
}

func (s *Store) Purchase(ctx context.Context, companyID, id string) (purchase.Order, error) {
	return readPurchase(ctx, s.db, companyID, id)
}

func (s *Store) FindIdempotentPurchase(ctx context.Context, companyID string, key accounting.Idempotency) (purchase.Order, bool, error) {
	if key.Key == "" {
		return purchase.Order{}, false, nil
	}
	return replayPurchaseTx(ctx, s.db, companyID, key)
}

func replayPurchaseTx(ctx context.Context, q querier, companyID string, key accounting.Idempotency) (purchase.Order, bool, error) {
	if key.Key == "" {
		return purchase.Order{}, false, nil
	}
	var fingerprint, recordID, responseJSON string
	err := q.QueryRowContext(ctx, `SELECT fingerprint, record_id, response_json FROM idempotency_keys WHERE company_id = ? AND key = ?`, companyID, key.Key).Scan(&fingerprint, &recordID, &responseJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return purchase.Order{}, false, nil
	}
	if err != nil {
		return purchase.Order{}, false, err
	}
	if fingerprint != key.Fingerprint {
		return purchase.Order{}, false, accounting.ErrIdempotencyConflict
	}
	if responseJSON != "" {
		var record purchase.Order
		if err := json.Unmarshal([]byte(responseJSON), &record); err != nil {
			return purchase.Order{}, false, fmt.Errorf("decode idempotent purchase result: %w", err)
		}
		return record.Clone(), true, nil
	}
	return purchase.Order{}, false, accounting.ErrIdempotencyConflict
}

func insertPurchase(ctx context.Context, tx *sql.Tx, record purchase.Order) error {
	totals, err := record.Totals()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO purchase_orders (
		id, company_id, number, version, status, issuer_legal_name, issuer_address, issuer_tax_id, issuer_branch, issuer_language,
		issuer_include_signature, issuer_include_stamp, supplier_id, supplier_legal_name, supplier_tax_id, supplier_branch, supplier_address,
		buyer, document_date, due_date, credit_days, project, reference, remarks, internal_notes, warehouse, withholding_rate_bp, rounding_policy,
		subtotal_satang, discount_satang, taxable_base_satang, vat_satang, gross_satang, withholding_satang, net_satang,
		created_by, created_at, updated_at, issued_by, issued_at, closed_by, closed_at, close_reason, voided_by, voided_at, void_reason
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		record.ID, record.CompanyID, nullableText(record.Number), record.Version, record.Status,
		record.Issuer.LegalName, record.Issuer.Address, record.Issuer.TaxID, record.Issuer.Branch, record.Issuer.Language,
		record.Issuer.IncludeSignature, record.Issuer.IncludeStamp,
		record.Supplier.SupplierID, record.Supplier.LegalName, record.Supplier.TaxID, record.Supplier.Branch, record.Supplier.Address,
		record.Buyer, dateString(record.DocumentDate), dateString(record.DueDate), record.CreditDays, record.Project, record.Reference,
		record.Remarks, record.InternalNotes, record.Warehouse, record.WithholdingRate.BasisPoints(), record.RoundingPolicy,
		totals.Subtotal.Satang(), totals.Discount.Satang(), totals.TaxableBase.Satang(), totals.VAT.Satang(), totals.Gross.Satang(), totals.Withholding.Satang(), totals.Net.Satang(),
		record.CreatedBy, timeString(record.CreatedAt), timeString(record.UpdatedAt), record.IssuedBy, nullableTimeString(record.IssuedAt),
		record.ClosedBy, nullableTimeString(record.ClosedAt), record.CloseReason, record.VoidedBy, nullableTimeString(record.VoidedAt), record.VoidReason)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return accounting.ErrConflict
		}
		return err
	}
	if err := insertPurchaseLines(ctx, tx, record); err != nil {
		return err
	}
	return saveDocumentAssetsTx(ctx, tx, record.CompanyID, string(document.TypePurchaseOrder), record.ID, record.IssuedAt, purchaseIssuerAssets(record))
}

func insertPurchaseLines(ctx context.Context, tx *sql.Tx, record purchase.Order) error {
	lineTotals, err := record.LineTotals()
	if err != nil {
		return err
	}
	for i, line := range record.Lines {
		totals := lineTotals[i]
		if _, err := tx.ExecContext(ctx, `INSERT INTO purchase_order_lines (
			company_id, purchase_order_id, line_number, description, category_code, category_name, quantity, unit,
			unit_price_satang, unit_price_set, discount_satang, vat_treatment, vat_rate_bp, vat_rate_set,
			subtotal_satang, base_satang, vat_satang, gross_satang
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			record.CompanyID, record.ID, line.Number, line.Description, line.CategoryCode, line.CategoryName,
			line.Quantity.String(), line.Unit, line.UnitPrice.Satang(), line.UnitPriceSet || line.UnitPrice != 0,
			line.Discount.Satang(), line.VATTreatment, line.VATRate.BasisPoints(), line.VATRateSet || line.VATRate != 0,
			totals.Subtotal.Satang(), totals.Base.Satang(), totals.VAT.Satang(), totals.Gross.Satang()); err != nil {
			return err
		}
	}
	return nil
}

func readPurchase(ctx context.Context, q querier, companyID, id string) (purchase.Order, error) {
	row := q.QueryRowContext(ctx, `SELECT id, company_id, number, version, status, issuer_legal_name, issuer_address, issuer_tax_id, issuer_branch,
		issuer_language, issuer_include_signature, issuer_include_stamp, supplier_id, supplier_legal_name, supplier_tax_id, supplier_branch,
		supplier_address, buyer, document_date, due_date, credit_days, project, reference, remarks, internal_notes, warehouse,
		withholding_rate_bp, rounding_policy, subtotal_satang, discount_satang, taxable_base_satang, vat_satang, gross_satang,
		withholding_satang, net_satang, created_by, created_at, updated_at, issued_by, issued_at, closed_by, closed_at, close_reason,
		voided_by, voided_at, void_reason FROM purchase_orders WHERE company_id = ? AND id = ?`, companyID, id)
	var record purchase.Order
	var status, documentDate, dueDate, createdAt, updatedAt string
	var number, issuedAt, closedAt, voidedAt sql.NullString
	var withholdingRate int64
	var subtotal, discount, base, vat, gross, withholding, net int64
	err := row.Scan(&record.ID, &record.CompanyID, &number, &record.Version, &status,
		&record.Issuer.LegalName, &record.Issuer.Address, &record.Issuer.TaxID, &record.Issuer.Branch, &record.Issuer.Language,
		&record.Issuer.IncludeSignature, &record.Issuer.IncludeStamp,
		&record.Supplier.SupplierID, &record.Supplier.LegalName, &record.Supplier.TaxID, &record.Supplier.Branch, &record.Supplier.Address,
		&record.Buyer, &documentDate, &dueDate, &record.CreditDays, &record.Project, &record.Reference, &record.Remarks, &record.InternalNotes,
		&record.Warehouse, &withholdingRate, &record.RoundingPolicy, &subtotal, &discount, &base, &vat, &gross, &withholding, &net,
		&record.CreatedBy, &createdAt, &updatedAt, &record.IssuedBy, &issuedAt, &record.ClosedBy, &closedAt, &record.CloseReason,
		&record.VoidedBy, &voidedAt, &record.VoidReason)
	if errors.Is(err, sql.ErrNoRows) {
		return purchase.Order{}, accounting.ErrNotFound
	}
	if err != nil {
		return purchase.Order{}, fmt.Errorf("read purchase order: %w", err)
	}
	record.Number, record.Status = number.String, purchase.Status(status)
	record.WithholdingRate = tax.Rate(withholdingRate)
	record.TotalSnapshot = purchase.Totals{Subtotal: money.THB(subtotal), Discount: money.THB(discount), TaxableBase: money.THB(base), VAT: money.THB(vat), Gross: money.THB(gross), Withholding: money.THB(withholding), Net: money.THB(net)}
	if record.DocumentDate, err = parsePurchaseDate(documentDate); err != nil {
		return purchase.Order{}, err
	}
	if record.DueDate, err = parsePurchaseDate(dueDate); err != nil {
		return purchase.Order{}, err
	}
	if record.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt); err != nil {
		return purchase.Order{}, err
	}
	if record.UpdatedAt, err = time.Parse(time.RFC3339Nano, updatedAt); err != nil {
		return purchase.Order{}, err
	}
	if record.IssuedAt, err = nullableTime(issuedAt); err != nil {
		return purchase.Order{}, err
	}
	if record.ClosedAt, err = nullableTime(closedAt); err != nil {
		return purchase.Order{}, err
	}
	if record.VoidedAt, err = nullableTime(voidedAt); err != nil {
		return purchase.Order{}, err
	}
	rows, err := q.QueryContext(ctx, `SELECT line_number, description, category_code, category_name, quantity, unit,
		unit_price_satang, unit_price_set, discount_satang, vat_treatment, vat_rate_bp, vat_rate_set,
		subtotal_satang, base_satang, vat_satang, gross_satang FROM purchase_order_lines
		WHERE company_id = ? AND purchase_order_id = ? ORDER BY line_number`, companyID, id)
	if err != nil {
		return purchase.Order{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var line purchase.Line
		var quantity, treatment string
		var unitPrice, discount, vatRate, subtotal, base, vat, gross int64
		if err := rows.Scan(&line.Number, &line.Description, &line.CategoryCode, &line.CategoryName, &quantity, &line.Unit,
			&unitPrice, &line.UnitPriceSet, &discount, &treatment, &vatRate, &line.VATRateSet, &subtotal, &base, &vat, &gross); err != nil {
			return purchase.Order{}, err
		}
		if line.Quantity, err = money.ParseDecimal(quantity); err != nil {
			return purchase.Order{}, err
		}
		line.UnitPrice, line.Discount = money.THB(unitPrice), money.THB(discount)
		line.VATTreatment, line.VATRate = tax.VATTreatment(treatment), tax.Rate(vatRate)
		record.Lines = append(record.Lines, line)
		record.LineTotalSnapshots = append(record.LineTotalSnapshots, purchase.LineTotals{Subtotal: money.THB(subtotal), Base: money.THB(base), VAT: money.THB(vat), Gross: money.THB(gross)})
	}
	if err := rows.Err(); err != nil {
		return purchase.Order{}, err
	}
	if err := rows.Close(); err != nil {
		return purchase.Order{}, err
	}
	record.Receipts, err = readGoodsReceipts(ctx, q, companyID, id)
	if err != nil {
		return purchase.Order{}, err
	}
	assets, err := readDocumentAssets(ctx, q, companyID, string(document.TypePurchaseOrder), id)
	if err != nil {
		return purchase.Order{}, err
	}
	record.Issuer.LogoAssetID = assets.logo
	record.Issuer.SignatureAssetID = assets.signature
	record.Issuer.StampAssetID = assets.stamp
	return record, nil
}

func parsePurchaseDate(value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	return time.Parse("2006-01-02", value)
}

func nullableText(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}
