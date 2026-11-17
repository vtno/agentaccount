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
	"agentaccount/party"
	"agentaccount/purchase"
)

func (s *Store) ReceivePurchase(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, input purchase.ReceiptInput, now time.Time, event accounting.AuditEvent, key accounting.Idempotency) (accounting.ReceiveResult, error) {
	if !actor.CanPrepare() {
		return accounting.ReceiveResult{}, purchase.ErrPermission
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return accounting.ReceiveResult{}, err
	}
	defer tx.Rollback()
	before, err := readPurchase(ctx, tx, actor.CompanyID, id)
	if err != nil {
		return accounting.ReceiveResult{}, err
	}
	if replay, ok, err := replayReceiptTx(ctx, tx, before.CompanyID, key); err != nil || ok {
		return replay, err
	}
	record := before.Clone()
	receipt, err := record.Receive(actor, expectedVersion, input, now)
	if err != nil {
		return accounting.ReceiveResult{}, err
	}
	event.CompanyID = record.CompanyID
	event.AggregateType = "purchase_order"
	event.AggregateID = record.ID
	event.Action = "purchase.receive"
	event.ActorUserID, event.AgentID = accounting.ActorContext(actor)
	event.RequestID = key.Key
	event.Before = accounting.MaterialPurchase(before)
	event.After = accounting.MaterialPurchase(record)
	event.OccurredAt = record.UpdatedAt
	updated, finished, err := s.updatePurchaseTx(ctx, tx, record, before.Version, accounting.PurchaseRegistryFor(record), event, accounting.Idempotency{})
	if err != nil || finished {
		return accounting.ReceiveResult{}, err
	}
	if err := insertGoodsReceipt(ctx, tx, receipt); err != nil {
		return accounting.ReceiveResult{}, err
	}
	if err := registerTx(ctx, tx, accounting.GoodsReceiptRegistryFor(receipt)); err != nil {
		return accounting.ReceiveResult{}, err
	}
	result := accounting.ReceiveResult{Receipt: receipt, Order: updated}
	if key.Key != "" {
		responseJSON, err := json.Marshal(result)
		if err != nil {
			return accounting.ReceiveResult{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO idempotency_keys (company_id, key, fingerprint, record_id, created_at, response_json) VALUES (?, ?, ?, ?, ?, ?)`,
			record.CompanyID, key.Key, key.Fingerprint, receipt.ID, timeString(record.UpdatedAt), responseJSON); err != nil {
			if strings.Contains(err.Error(), "UNIQUE constraint failed") {
				tx.Rollback()
				replayed, ok, replayErr := replayReceiptTx(ctx, s.db, record.CompanyID, key)
				if replayErr != nil {
					return accounting.ReceiveResult{}, replayErr
				}
				if !ok {
					return accounting.ReceiveResult{}, accounting.ErrConflict
				}
				return replayed, nil
			}
			return accounting.ReceiveResult{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return accounting.ReceiveResult{}, err
	}
	return result, nil
}

func replayReceiptTx(ctx context.Context, q querier, companyID string, key accounting.Idempotency) (accounting.ReceiveResult, bool, error) {
	if key.Key == "" {
		return accounting.ReceiveResult{}, false, nil
	}
	var fingerprint, responseJSON string
	err := q.QueryRowContext(ctx, `SELECT fingerprint, response_json FROM idempotency_keys WHERE company_id = ? AND key = ?`, companyID, key.Key).Scan(&fingerprint, &responseJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return accounting.ReceiveResult{}, false, nil
	}
	if err != nil {
		return accounting.ReceiveResult{}, false, err
	}
	if fingerprint != key.Fingerprint {
		return accounting.ReceiveResult{}, false, accounting.ErrIdempotencyConflict
	}
	if responseJSON == "" {
		return accounting.ReceiveResult{}, false, accounting.ErrIdempotencyConflict
	}
	var result accounting.ReceiveResult
	if err := json.Unmarshal([]byte(responseJSON), &result); err != nil {
		return accounting.ReceiveResult{}, false, fmt.Errorf("decode idempotent goods receipt result: %w", err)
	}
	return result, true, nil
}

func insertGoodsReceipt(ctx context.Context, tx *sql.Tx, receipt purchase.GoodsReceipt) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO goods_receipts (
		id, company_id, purchase_order_id, version, status, supplier_id, supplier_legal_name, supplier_tax_id, supplier_branch, supplier_address,
		receipt_date, warehouse, note, created_by, created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		receipt.ID, receipt.CompanyID, receipt.PurchaseOrderID, receipt.Version, receipt.Status,
		receipt.Supplier.SupplierID, receipt.Supplier.LegalName, receipt.Supplier.TaxID, receipt.Supplier.Branch, receipt.Supplier.Address,
		dateString(receipt.ReceiptDate), receipt.Warehouse, receipt.Note, receipt.CreatedBy, timeString(receipt.CreatedAt), timeString(receipt.UpdatedAt))
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return accounting.ErrConflict
		}
		return err
	}
	for _, line := range receipt.Lines {
		if _, err := tx.ExecContext(ctx, `INSERT INTO goods_receipt_lines (
			company_id, goods_receipt_id, purchase_order_id, line_number, quantity, warehouse
		) VALUES (?, ?, ?, ?, ?, ?)`, receipt.CompanyID, receipt.ID, receipt.PurchaseOrderID, line.LineNumber, line.Quantity.String(), line.Warehouse); err != nil {
			return err
		}
	}
	return nil
}

func readGoodsReceipts(ctx context.Context, q querier, companyID, orderID string) ([]purchase.GoodsReceipt, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, company_id, purchase_order_id, version, status,
		supplier_id, supplier_legal_name, supplier_tax_id, supplier_branch, supplier_address,
		receipt_date, warehouse, note, created_by, created_at, updated_at
		FROM goods_receipts WHERE company_id = ? AND purchase_order_id = ? ORDER BY rowid`, companyID, orderID)
	if err != nil {
		return nil, err
	}
	var receipts []purchase.GoodsReceipt
	for rows.Next() {
		var receipt purchase.GoodsReceipt
		var status, receiptDate, createdAt, updatedAt string
		if err := rows.Scan(&receipt.ID, &receipt.CompanyID, &receipt.PurchaseOrderID, &receipt.Version, &status,
			&receipt.Supplier.SupplierID, &receipt.Supplier.LegalName, &receipt.Supplier.TaxID, &receipt.Supplier.Branch, &receipt.Supplier.Address,
			&receiptDate, &receipt.Warehouse, &receipt.Note, &receipt.CreatedBy, &createdAt, &updatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		receipt.Status = purchase.ReceiptStatus(status)
		if receipt.ReceiptDate, err = parsePurchaseDate(receiptDate); err != nil {
			rows.Close()
			return nil, err
		}
		if receipt.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt); err != nil {
			rows.Close()
			return nil, err
		}
		if receipt.UpdatedAt, err = time.Parse(time.RFC3339Nano, updatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		receipts = append(receipts, receipt)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := range receipts {
		receipts[i].Lines, err = readGoodsReceiptLines(ctx, q, companyID, receipts[i].ID)
		if err != nil {
			return nil, err
		}
	}
	return receipts, nil
}

func readGoodsReceiptLines(ctx context.Context, q querier, companyID, receiptID string) ([]purchase.GoodsReceiptLine, error) {
	rows, err := q.QueryContext(ctx, `SELECT line_number, quantity, warehouse FROM goods_receipt_lines
		WHERE company_id = ? AND goods_receipt_id = ? ORDER BY rowid`, companyID, receiptID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var lines []purchase.GoodsReceiptLine
	for rows.Next() {
		var line purchase.GoodsReceiptLine
		var quantity string
		if err := rows.Scan(&line.LineNumber, &quantity, &line.Warehouse); err != nil {
			return nil, err
		}
		if line.Quantity, err = money.ParseDecimal(quantity); err != nil {
			return nil, fmt.Errorf("read goods receipt %s line %d quantity: %w", receiptID, line.LineNumber, err)
		}
		lines = append(lines, line)
	}
	return lines, rows.Err()
}
