package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"agentaccount/document"
	"agentaccount/purchase"
	"agentaccount/sales"
)

type issuerAssetIDs struct {
	logo      string
	signature string
	stamp     string
}

func purchaseIssuerAssets(record purchase.Order) issuerAssetIDs {
	return issuerAssetIDs{logo: record.Issuer.LogoAssetID, signature: record.Issuer.SignatureAssetID, stamp: record.Issuer.StampAssetID}
}

func salesIssuerAssets(record sales.Document) issuerAssetIDs {
	return issuerAssetIDs{logo: record.Issuer.LogoAssetID, signature: record.Issuer.SignatureAssetID, stamp: record.Issuer.StampAssetID}
}

func saveDocumentAssetsTx(ctx context.Context, tx *sql.Tx, companyID, documentType, documentID string, issuedAt time.Time, ids issuerAssetIDs) error {
	if issuedAt.IsZero() {
		return nil
	}
	assets := []struct {
		kind document.AssetKind
		id   string
	}{{document.AssetLogo, ids.logo}, {document.AssetSignature, ids.signature}, {document.AssetStamp, ids.stamp}}
	for _, asset := range assets {
		if asset.id == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO document_asset_snapshots
			(company_id, document_type, document_id, asset_kind, attachment_id, created_at) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(company_id, document_type, document_id, asset_kind) DO NOTHING`,
			companyID, documentType, documentID, asset.kind, asset.id, timeString(issuedAt)); err != nil {
			return fmt.Errorf("save document asset snapshot: %w", err)
		}
		var stored string
		if err := tx.QueryRowContext(ctx, `SELECT attachment_id FROM document_asset_snapshots
			WHERE company_id = ? AND document_type = ? AND document_id = ? AND asset_kind = ?`,
			companyID, documentType, documentID, asset.kind).Scan(&stored); err != nil {
			return err
		}
		if stored != asset.id {
			return fmt.Errorf("document asset snapshot mismatch for %s", asset.kind)
		}
	}
	return nil
}

func readDocumentAssets(ctx context.Context, q querier, companyID, documentType, documentID string) (issuerAssetIDs, error) {
	rows, err := q.QueryContext(ctx, `SELECT asset_kind, attachment_id FROM document_asset_snapshots
		WHERE company_id = ? AND document_type = ? AND document_id = ?`, companyID, documentType, documentID)
	if err != nil {
		return issuerAssetIDs{}, err
	}
	defer rows.Close()
	var ids issuerAssetIDs
	for rows.Next() {
		var kind document.AssetKind
		var id string
		if err := rows.Scan(&kind, &id); err != nil {
			return issuerAssetIDs{}, err
		}
		switch kind {
		case document.AssetLogo:
			ids.logo = id
		case document.AssetSignature:
			ids.signature = id
		case document.AssetStamp:
			ids.stamp = id
		}
	}
	if err := rows.Close(); err != nil {
		return issuerAssetIDs{}, err
	}
	return ids, nil
}
