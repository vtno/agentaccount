package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"agentaccount/accounting"
	"agentaccount/document"
	"agentaccount/party"
	"agentaccount/payment"
	"agentaccount/sales"
)

func (s *Store) IssueSale(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, number string, issuer sales.IssuerSnapshot, now time.Time, event accounting.AuditEvent, key accounting.Idempotency) (sales.Document, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return sales.Document{}, err
	}
	defer tx.Rollback()
	if replay, ok, err := replaySaleTx(ctx, tx, actor.CompanyID, key); err != nil || ok {
		return replay, err
	}
	before, err := readSale(ctx, tx, actor.CompanyID, id)
	if err != nil {
		return sales.Document{}, err
	}
	if err := validateFiscalSaleTx(ctx, tx, before); err != nil {
		return sales.Document{}, err
	}
	if err := validateAdjustmentSaleTx(ctx, tx, before); err != nil {
		return sales.Document{}, err
	}
	record := before.Clone()
	if strings.TrimSpace(number) == "" {
		number, err = allocateSaleNumberTx(ctx, tx, record)
		if err != nil {
			return sales.Document{}, err
		}
	}
	if record.Type == sales.TypeReceipt {
		target, err := incomingPaymentTarget(ctx, tx, record.CompanyID, record.SourceInvoiceID)
		if err != nil {
			return sales.Document{}, err
		}
		balance, err := payment.Settlement(target)
		if err != nil {
			return sales.Document{}, err
		}
		snapshot := sales.ReceiptBalanceSnapshot{OutstandingCash: balance.OutstandingCash, OutstandingWithholding: balance.OutstandingWithholding}
		err = record.IssueReceipt(actor, expectedVersion, number, issuer, snapshot, now)
	} else {
		err = record.Issue(actor, expectedVersion, number, issuer, now)
	}
	if err != nil {
		return sales.Document{}, err
	}
	event.CompanyID = record.CompanyID
	event.AggregateType = "sales_document"
	event.AggregateID = record.ID
	event.Action = "sales.issue"
	event.ActorUserID, event.AgentID = accounting.ActorContext(actor)
	event.RequestID = key.Key
	event.Before = accounting.MaterialSales(before)
	event.After = accounting.MaterialSales(record)
	event.OccurredAt = record.UpdatedAt
	issued, finished, err := s.updateSaleTx(ctx, tx, record, before.Version, accounting.SalesRegistryFor(record), event, key)
	if err != nil || finished {
		return issued, err
	}
	if err := tx.Commit(); err != nil {
		return sales.Document{}, err
	}
	return issued, nil
}

func (s *Store) updateSaleTx(ctx context.Context, tx *sql.Tx, record sales.Document, expectedVersion uint64, entry accounting.RegistryEntry, event accounting.AuditEvent, key accounting.Idempotency) (sales.Document, bool, error) {
	if err := validateAdjustmentSourceVoidTx(ctx, tx, record); err != nil {
		return sales.Document{}, false, err
	}
	if err := validateSaleReferences(ctx, tx, record); err != nil {
		return sales.Document{}, false, err
	}
	totals, err := record.Totals()
	if err != nil {
		return sales.Document{}, false, err
	}
	var receiptOutstandingCash, receiptOutstandingWithholding any
	if record.ReceiptBalance != nil {
		receiptOutstandingCash = record.ReceiptBalance.OutstandingCash.Satang()
		receiptOutstandingWithholding = record.ReceiptBalance.OutstandingWithholding.Satang()
	}
	result, err := tx.ExecContext(ctx, `UPDATE sales_documents SET version = ?, customer_id = ?, customer_legal_name = ?, customer_tax_id = ?,
		customer_branch = ?, customer_address = ?, customer_email = ?, customer_phone = ?, document_date = ?, due_date = ?, project_id = ?,
		reference = ?, remarks = ?, internal_notes = ?, withholding_rate_bp = ?, subtotal_satang = ?, discount_satang = ?, taxable_base_satang = ?,
		vat_satang = ?, gross_satang = ?, withholding_satang = ?, net_satang = ?, updated_at = ?, status = ?, number = ?,
		issuer_legal_name = ?, issuer_address = ?, issuer_tax_id = ?, issuer_branch = ?, issuer_language = ?, issuer_contact_email = ?, issuer_website = ?, issuer_include_signature = ?, issuer_include_stamp = ?,
		issued_by = ?, issued_at = ?, accepted_by = ?, accepted_at = ?, rejected_by = ?, rejected_at = ?, rejection_reason = ?, voided_by = ?, voided_at = ?, void_reason = ?,
		receipt_outstanding_cash_satang = ?, receipt_outstanding_withholding_satang = ?
		WHERE company_id = ? AND id = ? AND version = ?`, record.Version,
		record.Customer.CustomerID, record.Customer.LegalName, record.Customer.TaxID, record.Customer.Branch, record.Customer.Address,
		record.Customer.Email, record.Customer.Phone, dateString(record.DocumentDate), dateString(record.DueDate), record.ProjectID,
		record.Reference, record.Remarks, record.InternalNotes, record.WithholdingRate.BasisPoints(),
		totals.Subtotal.Satang(), totals.Discount.Satang(), totals.TaxableBase.Satang(), totals.VAT.Satang(), totals.Gross.Satang(),
		totals.Withholding.Satang(), totals.Net.Satang(), timeString(record.UpdatedAt), record.Status, record.Number,
		record.Issuer.LegalName, record.Issuer.Address, record.Issuer.TaxID, record.Issuer.Branch, record.Issuer.Language,
		record.Issuer.ContactEmail, record.Issuer.Website, record.Issuer.IncludeSignature, record.Issuer.IncludeStamp, record.IssuedBy, nullableTimeString(record.IssuedAt),
		record.AcceptedBy, nullableTimeString(record.AcceptedAt), record.RejectedBy, nullableTimeString(record.RejectedAt), record.RejectionReason,
		record.VoidedBy, nullableTimeString(record.VoidedAt), record.VoidReason, receiptOutstandingCash, receiptOutstandingWithholding,
		record.CompanyID, record.ID, expectedVersion)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return sales.Document{}, false, fmt.Errorf("%w: %v", accounting.ErrConflict, err)
		}
		return sales.Document{}, false, err
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		return sales.Document{}, false, fmt.Errorf("%w: update affected %d rows for %s/%s at version %d (rows error %v)", accounting.ErrConflict, affected, record.CompanyID, record.ID, expectedVersion, err)
	}
	if record.Status == sales.StatusDraft {
		if _, err := tx.ExecContext(ctx, `DELETE FROM sales_document_lines WHERE company_id = ? AND sales_document_id = ?`, record.CompanyID, record.ID); err != nil {
			return sales.Document{}, false, err
		}
		if err := insertSaleLines(ctx, tx, record); err != nil {
			return sales.Document{}, false, err
		}
	}
	if err := insertSaleAdjustment(ctx, tx, record); err != nil {
		return sales.Document{}, false, err
	}
	if err := saveDocumentAssetsTx(ctx, tx, record.CompanyID, string(record.Type), record.ID, record.IssuedAt, salesIssuerAssets(record)); err != nil {
		return sales.Document{}, false, err
	}
	if err := registerTx(ctx, tx, entry); err != nil {
		return sales.Document{}, false, err
	}
	if err := auditTx(ctx, tx, event); err != nil {
		return sales.Document{}, false, err
	}
	if key.Key != "" {
		if err := insertSaleIdempotency(ctx, tx, record, key); err != nil {
			if errors.Is(err, accounting.ErrConflict) {
				tx.Rollback()
				replayed, _, replayErr := replaySaleTx(ctx, s.db, record.CompanyID, key)
				return replayed, true, replayErr
			}
			return sales.Document{}, false, err
		}
	}
	return record.Clone(), false, nil
}

func allocateSaleNumberTx(ctx context.Context, tx *sql.Tx, record sales.Document) (string, error) {
	documentType := document.Type(record.Type)
	policy, err := readNumberingPolicy(ctx, tx, record.CompanyID, documentType)
	if err != nil {
		return "", err
	}
	period, err := policy.Period(record.DocumentDate)
	if err != nil {
		return "", err
	}
	for {
		var next uint64
		if err := tx.QueryRowContext(ctx, `INSERT INTO numbering_sequences (company_id, document_type, period, next_value)
			VALUES (?, ?, ?, ?)
			ON CONFLICT(company_id, document_type, period) DO UPDATE SET next_value = next_value + 1
			RETURNING next_value`, record.CompanyID, policy.DocumentType, period, policy.NextValue+1).Scan(&next); err != nil {
			return "", fmt.Errorf("allocate sales document number: %w", err)
		}
		number, err := policy.Number(record.DocumentDate, next-1)
		if err != nil {
			return "", err
		}
		var occupied bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sales_documents WHERE company_id = ? AND type = ? AND number = ?)`,
			record.CompanyID, record.Type, number).Scan(&occupied); err != nil {
			return "", err
		}
		if !occupied {
			return number, nil
		}
	}
}

func insertSaleConversionTx(ctx context.Context, tx *sql.Tx, record sales.Document, event accounting.AuditEvent) error {
	if record.SourceDocumentID != "" {
		if !record.IsAdjustment() {
			return sales.ErrInvalidTransition
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO sales_document_relations
			(company_id, source_document_id, target_document_id, relation_type, created_by, created_at) VALUES (?, ?, ?, 'adjusts', ?, ?)`,
			record.CompanyID, record.ID, record.SourceDocumentID, event.ActorUserID, timeString(record.CreatedAt))
		return err
	}
	if record.SourceInvoiceID != "" {
		if record.Type != sales.TypeReceipt && record.Type != sales.TypeTaxInvoice {
			return sales.ErrInvalidTransition
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO sales_document_relations
			(company_id, source_document_id, target_document_id, relation_type, created_by, created_at) VALUES (?, ?, ?, 'references', ?, ?)`,
			record.CompanyID, record.ID, record.SourceInvoiceID, event.ActorUserID, timeString(record.CreatedAt))
		return err
	}
	if record.SourceQuotationID == "" {
		return nil
	}
	var documentType, status string
	err := tx.QueryRowContext(ctx, `SELECT type, status FROM sales_documents WHERE company_id = ? AND id = ?`,
		record.CompanyID, record.SourceQuotationID).Scan(&documentType, &status)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (record.Type != sales.TypeInvoice || documentType != string(sales.TypeQuotation) || status != string(sales.StatusAccepted))) {
		return sales.ErrInvalidTransition
	}
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO sales_document_relations
		(company_id, source_document_id, target_document_id, relation_type, created_by, created_at) VALUES (?, ?, ?, 'converted_from', ?, ?)`,
		record.CompanyID, record.ID, record.SourceQuotationID, event.ActorUserID, timeString(record.CreatedAt))
	return err
}

func (s *Store) SalesRelations(ctx context.Context, companyID, sourceDocumentID string) ([]accounting.SalesRelation, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT source_document_id, target_document_id, relation_type FROM sales_document_relations
		WHERE company_id = ? AND (source_document_id = ? OR target_document_id = ?) ORDER BY target_document_id, relation_type`, companyID, sourceDocumentID, sourceDocumentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []accounting.SalesRelation
	for rows.Next() {
		var relation accounting.SalesRelation
		var relationType string
		if err := rows.Scan(&relation.SourceDocumentID, &relation.TargetDocumentID, &relationType); err != nil {
			return nil, err
		}
		relation.RelationType = sales.RelationType(relationType)
		result = append(result, relation)
	}
	return result, rows.Err()
}
