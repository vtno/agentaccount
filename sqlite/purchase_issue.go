package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"agentaccount/accounting"
	"agentaccount/party"
	"agentaccount/purchase"
)

func (s *Store) IssuePurchase(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, number string, issuer purchase.IssuerSnapshot, now time.Time, event accounting.AuditEvent, key accounting.Idempotency) (purchase.Order, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return purchase.Order{}, err
	}
	defer tx.Rollback()
	if replay, ok, err := replayPurchaseTx(ctx, tx, actor.CompanyID, key); err != nil || ok {
		return replay, err
	}
	before, err := readPurchase(ctx, tx, actor.CompanyID, id)
	if err != nil {
		return purchase.Order{}, err
	}
	record := before.Clone()
	if strings.TrimSpace(number) == "" {
		number, err = allocatePurchaseNumberTx(ctx, tx, record)
		if err != nil {
			return purchase.Order{}, err
		}
	}
	if err := record.Issue(actor, expectedVersion, number, issuer, now); err != nil {
		return purchase.Order{}, err
	}
	event.CompanyID = record.CompanyID
	event.AggregateType = "purchase_order"
	event.AggregateID = record.ID
	event.Action = "purchase.issue"
	event.ActorUserID, event.AgentID = accounting.ActorContext(actor)
	event.RequestID = key.Key
	event.Before = accounting.MaterialPurchase(before)
	event.After = accounting.MaterialPurchase(record)
	event.OccurredAt = record.UpdatedAt
	issued, finished, err := s.updatePurchaseTx(ctx, tx, record, before.Version, accounting.PurchaseRegistryFor(record), event, key)
	if err != nil || finished {
		return issued, err
	}
	if err := tx.Commit(); err != nil {
		return purchase.Order{}, err
	}
	return issued, nil
}

func allocatePurchaseNumberTx(ctx context.Context, tx *sql.Tx, record purchase.Order) (string, error) {
	period := record.DocumentDate.Format("200601")
	for {
		var next uint64
		if err := tx.QueryRowContext(ctx, `INSERT INTO numbering_sequences (company_id, document_type, period, next_value)
			VALUES (?, 'purchase_order', ?, 2)
			ON CONFLICT(company_id, document_type, period) DO UPDATE SET next_value = next_value + 1
			RETURNING next_value`, record.CompanyID, period).Scan(&next); err != nil {
			return "", fmt.Errorf("allocate purchase order number: %w", err)
		}
		number := fmt.Sprintf("PO-%s-%04d", period, next-1)
		var occupied bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM purchase_orders WHERE company_id = ? AND number = ?)`, record.CompanyID, number).Scan(&occupied); err != nil {
			return "", err
		}
		if !occupied {
			return number, nil
		}
	}
}
