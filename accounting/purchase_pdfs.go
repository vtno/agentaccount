package accounting

import (
	"context"
	"fmt"
	"strings"

	"agentaccount/party"
	"agentaccount/purchase"
)

type PurchasePDFRenderer interface {
	Render(order purchase.Order) ([]byte, error)
}

type PurchasePDF struct {
	Data     []byte
	Filename string
}

type PurchasePDFs struct {
	store    PurchaseStore
	renderer PurchasePDFRenderer
	assets   PDFAssetResolver
}

func NewPurchasePDFs(store PurchaseStore, renderer PurchasePDFRenderer) *PurchasePDFs {
	return &PurchasePDFs{store: store, renderer: renderer}
}

func NewPurchasePDFsWithAssets(store PurchaseStore, renderer PurchasePDFRenderer, assets PDFAssetResolver) *PurchasePDFs {
	return &PurchasePDFs{store: store, renderer: renderer, assets: assets}
}

func (s *PurchasePDFs) Render(ctx context.Context, actor party.Actor, id string) (PurchasePDF, error) {
	if !actor.Authenticated() {
		return PurchasePDF{}, purchase.ErrPermission
	}
	order, err := s.store.Purchase(ctx, actor.CompanyID, id)
	if err != nil {
		return PurchasePDF{}, err
	}
	if s.assets != nil {
		if order.Status == purchase.StatusDraft {
			profile, err := s.store.CompanyProfile(ctx, actor.CompanyID)
			if err != nil {
				return PurchasePDF{}, err
			}
			order.Issuer = purchaseIssuer(profile)
		}
		assets, err := resolvePDFAssets(ctx, actor.CompanyID, order.Issuer.LogoAssetID, order.Issuer.SignatureAssetID, order.Issuer.StampAssetID, s.assets)
		if err != nil {
			return PurchasePDF{}, err
		}
		order.Assets = assets
	}
	data, err := s.renderer.Render(order)
	if err != nil {
		return PurchasePDF{}, fmt.Errorf("render purchase order %s: %w", order.ID, err)
	}
	return PurchasePDF{Data: data, Filename: purchasePDFFilename(order)}, nil
}

func purchasePDFFilename(order purchase.Order) string {
	number := order.Number
	if order.Status == purchase.StatusDraft {
		number = "draft-" + order.ID
	}
	return "purchase-order-" + safePDFName(number) + ".pdf"
}

func safePDFName(number string) string {
	number = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			return r
		}
		return '-'
	}, strings.TrimSpace(number))
	number = strings.Trim(number, ".-")
	if number == "" {
		number = "document"
	}
	if len(number) > 120 {
		number = number[:120]
	}
	return number
}
