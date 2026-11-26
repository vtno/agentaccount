package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"agentaccount/accounting"
	"agentaccount/money"
	"agentaccount/sales"
	"agentaccount/tax"
)

func validateAdjustmentSaleTx(ctx context.Context, tx *sql.Tx, record sales.Document) error {
	if !record.IsAdjustment() {
		return nil
	}
	source, err := readSale(ctx, tx, record.CompanyID, record.SourceDocumentID)
	if errors.Is(err, accounting.ErrNotFound) {
		return sales.NewValidationError(-1, "source_document_id", fmt.Errorf("%w: source must be a same-company issued invoice or tax invoice", sales.ErrInvalid))
	}
	if err != nil {
		return err
	}
	if err := record.ValidateAdjustmentSource(source); err != nil {
		return err
	}
	if source.Type != sales.TypeTaxInvoice {
		return nil
	}
	var rootType, rootStatus string
	err = tx.QueryRowContext(ctx, `SELECT root.type, root.status FROM sales_document_relations r
		JOIN sales_documents root ON root.company_id = r.company_id AND root.id = r.target_document_id
		WHERE r.company_id = ? AND r.source_document_id = ? AND r.relation_type = 'references' AND root.id = ?`,
		record.CompanyID, source.ID, source.SourceInvoiceID).Scan(&rootType, &rootStatus)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (rootType != string(sales.TypeInvoice) || rootStatus != string(sales.StatusIssued))) {
		return sales.NewValidationError(-1, "source_document_id", fmt.Errorf("%w: tax invoice source must reference an issued root invoice", sales.ErrInvalid))
	}
	return err
}

func validateAdjustmentSourceVoidTx(ctx context.Context, tx *sql.Tx, record sales.Document) error {
	if record.Status != sales.StatusVoid || record.Type != sales.TypeInvoice && record.Type != sales.TypeTaxInvoice {
		return nil
	}
	var active bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM sales_document_relations adjusts
		JOIN sales_documents adjustment ON adjustment.company_id = adjusts.company_id AND adjustment.id = adjusts.source_document_id
		WHERE adjusts.company_id = ? AND adjusts.relation_type = 'adjusts'
			AND adjustment.type IN ('credit_note', 'debit_note') AND adjustment.status = 'issued'
			AND (adjusts.target_document_id = ? OR EXISTS (
				SELECT 1 FROM sales_document_relations fiscal
				JOIN sales_documents source ON source.company_id = fiscal.company_id AND source.id = fiscal.source_document_id
				WHERE fiscal.company_id = adjusts.company_id AND fiscal.source_document_id = adjusts.target_document_id
					AND fiscal.target_document_id = ? AND fiscal.relation_type = 'references' AND source.type = 'tax_invoice'
			))
	)`, record.CompanyID, record.ID, record.ID).Scan(&active); err != nil {
		return err
	}
	if active {
		return fmt.Errorf("%w: void issued adjustments before their source", sales.ErrInvalidTransition)
	}
	return nil
}

func insertSaleAdjustment(ctx context.Context, tx *sql.Tx, record sales.Document) error {
	if !record.IsAdjustment() {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO sales_adjustments (
		company_id, adjustment_id, source_document_id, source_document_type, source_document_number, source_document_issued_at, reason,
		original_subtotal_satang, original_discount_satang, original_taxable_base_satang, original_vat_satang, original_gross_satang,
		original_withholding_satang, original_net_satang, revised_subtotal_satang, revised_discount_satang, revised_taxable_base_satang,
		revised_vat_satang, revised_gross_satang, revised_withholding_satang, revised_net_satang
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(company_id, adjustment_id) DO UPDATE SET
		source_document_id = excluded.source_document_id, source_document_type = excluded.source_document_type,
		source_document_number = excluded.source_document_number, source_document_issued_at = excluded.source_document_issued_at,
		reason = excluded.reason, original_subtotal_satang = excluded.original_subtotal_satang,
		original_discount_satang = excluded.original_discount_satang, original_taxable_base_satang = excluded.original_taxable_base_satang,
		original_vat_satang = excluded.original_vat_satang, original_gross_satang = excluded.original_gross_satang,
		original_withholding_satang = excluded.original_withholding_satang, original_net_satang = excluded.original_net_satang,
		revised_subtotal_satang = excluded.revised_subtotal_satang, revised_discount_satang = excluded.revised_discount_satang,
		revised_taxable_base_satang = excluded.revised_taxable_base_satang, revised_vat_satang = excluded.revised_vat_satang,
		revised_gross_satang = excluded.revised_gross_satang, revised_withholding_satang = excluded.revised_withholding_satang,
		revised_net_satang = excluded.revised_net_satang`,
		record.CompanyID, record.ID, record.SourceDocumentID, record.SourceDocumentType, record.SourceDocumentNumber,
		timeString(record.SourceDocumentIssuedAt), record.AdjustmentReason,
		record.AdjustmentOriginalTotals.Subtotal.Satang(), record.AdjustmentOriginalTotals.Discount.Satang(),
		record.AdjustmentOriginalTotals.TaxableBase.Satang(), record.AdjustmentOriginalTotals.VAT.Satang(),
		record.AdjustmentOriginalTotals.Gross.Satang(), record.AdjustmentOriginalTotals.Withholding.Satang(), record.AdjustmentOriginalTotals.Net.Satang(),
		record.AdjustmentRevisedTotals.Subtotal.Satang(), record.AdjustmentRevisedTotals.Discount.Satang(),
		record.AdjustmentRevisedTotals.TaxableBase.Satang(), record.AdjustmentRevisedTotals.VAT.Satang(),
		record.AdjustmentRevisedTotals.Gross.Satang(), record.AdjustmentRevisedTotals.Withholding.Satang(), record.AdjustmentRevisedTotals.Net.Satang())
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sales_adjustment_lines WHERE company_id = ? AND adjustment_id = ?`, record.CompanyID, record.ID); err != nil {
		return err
	}
	for _, line := range record.AdjustmentLines {
		var sourceLineNumber any
		if line.SourceLineNumber > 0 {
			sourceLineNumber = line.SourceLineNumber
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO sales_adjustment_lines (
			company_id, adjustment_id, line_number, source_document_id, source_line_number,
			original_description, original_quantity, original_unit, original_unit_price_satang, original_unit_price_set,
			original_line_discount_satang, original_vat_treatment, original_vat_rate_bp, original_vat_rate_set,
			original_subtotal_satang, original_discount_satang, original_base_satang, original_vat_satang, original_gross_satang,
			revised_subtotal_satang, revised_discount_satang, revised_base_satang, revised_vat_satang, revised_gross_satang
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			record.CompanyID, record.ID, line.LineNumber, record.SourceDocumentID, sourceLineNumber,
			line.OriginalLine.Description, line.OriginalLine.Quantity.String(), line.OriginalLine.Unit,
			line.OriginalLine.UnitPrice.Satang(), line.OriginalLine.UnitPriceSet, line.OriginalLine.Discount.Satang(),
			line.OriginalLine.VATTreatment, line.OriginalLine.VATRate.BasisPoints(), line.OriginalLine.VATRateSet,
			line.OriginalTotals.Subtotal.Satang(), line.OriginalTotals.Discount.Satang(), line.OriginalTotals.Base.Satang(),
			line.OriginalTotals.VAT.Satang(), line.OriginalTotals.Gross.Satang(), line.RevisedTotals.Subtotal.Satang(),
			line.RevisedTotals.Discount.Satang(), line.RevisedTotals.Base.Satang(), line.RevisedTotals.VAT.Satang(), line.RevisedTotals.Gross.Satang()); err != nil {
			return err
		}
	}
	return nil
}

func readSaleAdjustment(ctx context.Context, q querier, record *sales.Document) error {
	if !record.IsAdjustment() {
		return nil
	}
	var sourceDocumentType, sourceIssuedAt string
	err := q.QueryRowContext(ctx, `SELECT source_document_id, source_document_type, source_document_number, source_document_issued_at, reason,
		original_subtotal_satang, original_discount_satang, original_taxable_base_satang, original_vat_satang, original_gross_satang,
		original_withholding_satang, original_net_satang, revised_subtotal_satang, revised_discount_satang, revised_taxable_base_satang,
		revised_vat_satang, revised_gross_satang, revised_withholding_satang, revised_net_satang
		FROM sales_adjustments WHERE company_id = ? AND adjustment_id = ?`, record.CompanyID, record.ID).Scan(
		&record.SourceDocumentID, &sourceDocumentType, &record.SourceDocumentNumber, &sourceIssuedAt, &record.AdjustmentReason,
		&record.AdjustmentOriginalTotals.Subtotal, &record.AdjustmentOriginalTotals.Discount, &record.AdjustmentOriginalTotals.TaxableBase,
		&record.AdjustmentOriginalTotals.VAT, &record.AdjustmentOriginalTotals.Gross, &record.AdjustmentOriginalTotals.Withholding,
		&record.AdjustmentOriginalTotals.Net, &record.AdjustmentRevisedTotals.Subtotal, &record.AdjustmentRevisedTotals.Discount,
		&record.AdjustmentRevisedTotals.TaxableBase, &record.AdjustmentRevisedTotals.VAT, &record.AdjustmentRevisedTotals.Gross,
		&record.AdjustmentRevisedTotals.Withholding, &record.AdjustmentRevisedTotals.Net)
	if err != nil {
		return fmt.Errorf("read sales adjustment: %w", err)
	}
	record.SourceDocumentType = sales.Type(sourceDocumentType)
	if record.SourceDocumentIssuedAt, err = time.Parse(time.RFC3339Nano, sourceIssuedAt); err != nil {
		return err
	}
	rows, err := q.QueryContext(ctx, `SELECT line_number, source_line_number, original_description, original_quantity, original_unit,
		original_unit_price_satang, original_unit_price_set, original_line_discount_satang, original_vat_treatment,
		original_vat_rate_bp, original_vat_rate_set, original_subtotal_satang, original_discount_satang, original_base_satang,
		original_vat_satang, original_gross_satang, revised_subtotal_satang, revised_discount_satang, revised_base_satang,
		revised_vat_satang, revised_gross_satang FROM sales_adjustment_lines
		WHERE company_id = ? AND adjustment_id = ? ORDER BY line_number`, record.CompanyID, record.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var line sales.AdjustmentLine
		var sourceLineNumber sql.NullInt64
		var quantity, treatment string
		var unitPrice, discount, vatRate int64
		if err := rows.Scan(&line.LineNumber, &sourceLineNumber, &line.OriginalLine.Description, &quantity, &line.OriginalLine.Unit,
			&unitPrice, &line.OriginalLine.UnitPriceSet, &discount, &treatment, &vatRate, &line.OriginalLine.VATRateSet,
			&line.OriginalTotals.Subtotal, &line.OriginalTotals.Discount, &line.OriginalTotals.Base, &line.OriginalTotals.VAT,
			&line.OriginalTotals.Gross, &line.RevisedTotals.Subtotal, &line.RevisedTotals.Discount, &line.RevisedTotals.Base,
			&line.RevisedTotals.VAT, &line.RevisedTotals.Gross); err != nil {
			return err
		}
		if sourceLineNumber.Valid {
			line.SourceLineNumber = int(sourceLineNumber.Int64)
			line.OriginalLine.Number = line.SourceLineNumber
		}
		if line.OriginalLine.Quantity, err = money.ParseDecimal(quantity); err != nil {
			return err
		}
		line.OriginalLine.UnitPrice, line.OriginalLine.Discount = money.THB(unitPrice), money.THB(discount)
		line.OriginalLine.VATTreatment, line.OriginalLine.VATRate = tax.VATTreatment(treatment), tax.Rate(vatRate)
		record.AdjustmentLines = append(record.AdjustmentLines, line)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return rows.Close()
}
