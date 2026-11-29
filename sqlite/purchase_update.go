package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"agentaccount/accounting"
	"agentaccount/purchase"
)

func (s *Store) UpdatePurchase(ctx context.Context, record purchase.Order, expectedVersion uint64, entry accounting.RegistryEntry, event accounting.AuditEvent, key accounting.Idempotency) (purchase.Order, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return purchase.Order{}, err
	}
	defer tx.Rollback()
	if replay, ok, err := replayPurchaseTx(ctx, tx, record.CompanyID, key); err != nil || ok {
		return replay, err
	}
	updated, finished, err := s.updatePurchaseTx(ctx, tx, record, expectedVersion, entry, event, key)
	if err != nil || finished {
		return updated, err
	}
	if err := tx.Commit(); err != nil {
		return purchase.Order{}, err
	}
	return updated, nil
}

func (s *Store) updatePurchaseTx(ctx context.Context, tx *sql.Tx, record purchase.Order, expectedVersion uint64, entry accounting.RegistryEntry, event accounting.AuditEvent, key accounting.Idempotency) (purchase.Order, bool, error) {
	totals, err := record.Totals()
	if err != nil {
		return purchase.Order{}, false, err
	}
	result, err := tx.ExecContext(ctx, `UPDATE purchase_orders SET version = ?, status = ?, number = ?,
		issuer_legal_name = ?, issuer_address = ?, issuer_tax_id = ?, issuer_branch = ?, issuer_language = ?, issuer_include_signature = ?, issuer_include_stamp = ?,
		supplier_id = ?, supplier_legal_name = ?, supplier_tax_id = ?, supplier_branch = ?, supplier_address = ?, buyer = ?,
		document_date = ?, due_date = ?, credit_days = ?, project = ?, reference = ?, remarks = ?, internal_notes = ?, warehouse = ?,
		withholding_rate_bp = ?, rounding_policy = ?, subtotal_satang = ?, discount_satang = ?, taxable_base_satang = ?,
		vat_satang = ?, gross_satang = ?, withholding_satang = ?, net_satang = ?, updated_at = ?,
		issued_by = ?, issued_at = ?, closed_by = ?, closed_at = ?, close_reason = ?, voided_by = ?, voided_at = ?, void_reason = ?
		WHERE company_id = ? AND id = ? AND version = ?`, record.Version, record.Status, nullableText(record.Number),
		record.Issuer.LegalName, record.Issuer.Address, record.Issuer.TaxID, record.Issuer.Branch, record.Issuer.Language, record.Issuer.IncludeSignature, record.Issuer.IncludeStamp,
		record.Supplier.SupplierID, record.Supplier.LegalName, record.Supplier.TaxID, record.Supplier.Branch, record.Supplier.Address, record.Buyer,
		dateString(record.DocumentDate), dateString(record.DueDate), record.CreditDays, record.Project, record.Reference, record.Remarks,
		record.InternalNotes, record.Warehouse, record.WithholdingRate.BasisPoints(), record.RoundingPolicy,
		totals.Subtotal.Satang(), totals.Discount.Satang(), totals.TaxableBase.Satang(), totals.VAT.Satang(), totals.Gross.Satang(),
		totals.Withholding.Satang(), totals.Net.Satang(), timeString(record.UpdatedAt),
		record.IssuedBy, nullableTimeString(record.IssuedAt), record.ClosedBy, nullableTimeString(record.ClosedAt), record.CloseReason,
		record.VoidedBy, nullableTimeString(record.VoidedAt), record.VoidReason, record.CompanyID, record.ID, expectedVersion)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return purchase.Order{}, false, accounting.ErrConflict
		}
		return purchase.Order{}, false, err
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		return purchase.Order{}, false, accounting.ErrConflict
	}
	if len(record.Receipts) == 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM purchase_order_lines WHERE company_id = ? AND purchase_order_id = ?`, record.CompanyID, record.ID); err != nil {
			return purchase.Order{}, false, err
		}
		if err := insertPurchaseLines(ctx, tx, record); err != nil {
			return purchase.Order{}, false, err
		}
	}
	if err := saveDocumentAssetsTx(ctx, tx, record.CompanyID, "purchase_order", record.ID, record.IssuedAt, purchaseIssuerAssets(record)); err != nil {
		return purchase.Order{}, false, err
	}
	if err := registerTx(ctx, tx, entry); err != nil {
		return purchase.Order{}, false, err
	}
	if err := auditTx(ctx, tx, event); err != nil {
		return purchase.Order{}, false, err
	}
	if key.Key != "" {
		responseJSON, err := json.Marshal(record)
		if err != nil {
			return purchase.Order{}, false, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO idempotency_keys (company_id, key, fingerprint, record_id, created_at, response_json) VALUES (?, ?, ?, ?, ?, ?)`,
			record.CompanyID, key.Key, key.Fingerprint, record.ID, timeString(record.UpdatedAt), responseJSON); err != nil {
			if strings.Contains(err.Error(), "UNIQUE constraint failed") {
				tx.Rollback()
				replayed, ok, replayErr := replayPurchaseTx(ctx, s.db, record.CompanyID, key)
				if replayErr != nil {
					return purchase.Order{}, true, replayErr
				}
				if !ok {
					return purchase.Order{}, true, accounting.ErrConflict
				}
				return replayed, true, nil
			}
			return purchase.Order{}, false, err
		}
	}
	return record.Clone(), false, nil
}

func (s *Store) ListPurchases(ctx context.Context, companyID string, filter accounting.PurchaseFilter) (accounting.PurchasePage, error) {
	where, args := purchaseFilterWhere(companyID, filter)
	page := accounting.PurchasePage{Page: filter.Page, PageSize: filter.PageSize}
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
		return accounting.PurchasePage{}, err
	}
	page.Totals.Count = page.Total
	totals, err := s.sumPurchaseTotals(ctx, where, args)
	if err != nil {
		return accounting.PurchasePage{}, err
	}
	page.Totals.Totals = totals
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
	maxInt := int(^uint(0) >> 1)
	if page.Page > maxInt/page.PageSize {
		return accounting.PurchasePage{}, purchase.NewValidationError(-1, "page", fmt.Errorf("page is too large"))
	}
	offset := (page.Page - 1) * page.PageSize
	queryArgs := append(append([]any(nil), args...), page.PageSize, offset)
	rows, err := s.db.QueryContext(ctx, `SELECT id`+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return accounting.PurchasePage{}, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return accounting.PurchasePage{}, err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return accounting.PurchasePage{}, err
	}
	page.Orders = make([]purchase.Order, 0, len(ids))
	for _, id := range ids {
		record, err := s.Purchase(ctx, companyID, id)
		if err != nil {
			return accounting.PurchasePage{}, err
		}
		page.Orders = append(page.Orders, record)
	}
	return page, nil
}

func purchaseFilterWhere(companyID string, filter accounting.PurchaseFilter) (string, []any) {
	where := ` FROM purchase_orders WHERE company_id = ?`
	args := []any{companyID}
	if filter.Status != nil {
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
	if query := strings.TrimSpace(filter.Query); query != "" {
		where += ` AND (supplier_legal_name LIKE ? OR number LIKE ? OR id LIKE ? OR project LIKE ? OR reference LIKE ?)`
		value := "%" + query + "%"
		for range 5 {
			args = append(args, value)
		}
	}
	return where, args
}

func (s *Store) sumPurchaseTotals(ctx context.Context, where string, args []any) (purchase.Totals, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id`+where, args...)
	if err != nil {
		return purchase.Totals{}, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return purchase.Totals{}, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return purchase.Totals{}, err
	}
	var companyID any
	if len(args) > 0 {
		companyID = args[0]
	}
	var result purchase.Totals
	for _, id := range ids {
		record, err := s.Purchase(ctx, companyID.(string), id)
		if err != nil {
			return purchase.Totals{}, err
		}
		totals, err := record.Totals()
		if err != nil {
			return purchase.Totals{}, err
		}
		if result.Subtotal, err = result.Subtotal.Add(totals.Subtotal); err != nil {
			return purchase.Totals{}, fmt.Errorf("sum purchase subtotal: %w", err)
		}
		if result.Discount, err = result.Discount.Add(totals.Discount); err != nil {
			return purchase.Totals{}, fmt.Errorf("sum purchase discount: %w", err)
		}
		if result.TaxableBase, err = result.TaxableBase.Add(totals.TaxableBase); err != nil {
			return purchase.Totals{}, fmt.Errorf("sum purchase taxable base: %w", err)
		}
		if result.VAT, err = result.VAT.Add(totals.VAT); err != nil {
			return purchase.Totals{}, fmt.Errorf("sum purchase VAT: %w", err)
		}
		if result.Gross, err = result.Gross.Add(totals.Gross); err != nil {
			return purchase.Totals{}, fmt.Errorf("sum purchase gross: %w", err)
		}
		if result.Withholding, err = result.Withholding.Add(totals.Withholding); err != nil {
			return purchase.Totals{}, fmt.Errorf("sum purchase withholding: %w", err)
		}
		if result.Net, err = result.Net.Add(totals.Net); err != nil {
			return purchase.Totals{}, fmt.Errorf("sum purchase net: %w", err)
		}
	}
	return result, nil
}
