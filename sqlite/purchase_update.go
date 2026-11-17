package sqlite

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"agentaccount/accounting"
	"agentaccount/money"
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
	totals, err := record.Totals()
	if err != nil {
		return purchase.Order{}, err
	}
	result, err := tx.ExecContext(ctx, `UPDATE purchase_orders SET version = ?, status = ?,
		supplier_id = ?, supplier_legal_name = ?, supplier_tax_id = ?, supplier_branch = ?, supplier_address = ?, buyer = ?,
		document_date = ?, due_date = ?, credit_days = ?, project = ?, reference = ?, remarks = ?, internal_notes = ?, warehouse = ?,
		withholding_rate_bp = ?, rounding_policy = ?, subtotal_satang = ?, discount_satang = ?, taxable_base_satang = ?,
		vat_satang = ?, gross_satang = ?, withholding_satang = ?, net_satang = ?, updated_at = ?
		WHERE company_id = ? AND id = ? AND version = ?`, record.Version, record.Status,
		record.Supplier.SupplierID, record.Supplier.LegalName, record.Supplier.TaxID, record.Supplier.Branch, record.Supplier.Address, record.Buyer,
		dateString(record.DocumentDate), dateString(record.DueDate), record.CreditDays, record.Project, record.Reference, record.Remarks,
		record.InternalNotes, record.Warehouse, record.WithholdingRate.BasisPoints(), record.RoundingPolicy,
		totals.Subtotal.Satang(), totals.Discount.Satang(), totals.TaxableBase.Satang(), totals.VAT.Satang(), totals.Gross.Satang(),
		totals.Withholding.Satang(), totals.Net.Satang(), timeString(record.UpdatedAt), record.CompanyID, record.ID, expectedVersion)
	if err != nil {
		return purchase.Order{}, err
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		return purchase.Order{}, accounting.ErrConflict
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM purchase_order_lines WHERE company_id = ? AND purchase_order_id = ?`, record.CompanyID, record.ID); err != nil {
		return purchase.Order{}, err
	}
	if err := insertPurchaseLines(ctx, tx, record); err != nil {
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
	var subtotal, discount, base, vat, gross, withholding, net int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(subtotal_satang), 0), COALESCE(SUM(discount_satang), 0),
		COALESCE(SUM(taxable_base_satang), 0), COALESCE(SUM(vat_satang), 0), COALESCE(SUM(gross_satang), 0),
		COALESCE(SUM(withholding_satang), 0), COALESCE(SUM(net_satang), 0)`+where, args...).Scan(
		&page.Totals.Count, &subtotal, &discount, &base, &vat, &gross, &withholding, &net); err != nil {
		return accounting.PurchasePage{}, err
	}
	page.Total = page.Totals.Count
	page.Totals.Totals = purchase.Totals{Subtotal: money.THB(subtotal), Discount: money.THB(discount), TaxableBase: money.THB(base), VAT: money.THB(vat), Gross: money.THB(gross), Withholding: money.THB(withholding), Net: money.THB(net)}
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
