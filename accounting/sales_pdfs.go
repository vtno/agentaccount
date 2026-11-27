package accounting

import (
	"context"
	"fmt"
	"strings"

	"agentaccount/party"
	"agentaccount/sales"
)

type SalesPDFRenderer interface {
	RenderSales(document sales.Document, copy bool) ([]byte, error)
}

type SalesPDF struct {
	Data     []byte
	Filename string
}

type SalesPDFStore interface {
	Sale(ctx context.Context, companyID, id string) (sales.Document, error)
	CompanyProfile(ctx context.Context, companyID string) (party.CompanyProfile, error)
}

type SalesPDFs struct {
	store    SalesPDFStore
	renderer SalesPDFRenderer
	assets   PDFAssetResolver
}

func NewSalesPDFs(store SalesPDFStore, renderer SalesPDFRenderer) *SalesPDFs {
	return &SalesPDFs{store: store, renderer: renderer}
}

func NewSalesPDFsWithAssets(store SalesPDFStore, renderer SalesPDFRenderer, assets PDFAssetResolver) *SalesPDFs {
	return &SalesPDFs{store: store, renderer: renderer, assets: assets}
}

func (s *SalesPDFs) Render(ctx context.Context, actor party.Actor, id string, copy bool) (SalesPDF, error) {
	if !actor.Authenticated() {
		return SalesPDF{}, sales.ErrPermission
	}
	document, err := s.store.Sale(ctx, actor.CompanyID, id)
	if err != nil {
		return SalesPDF{}, err
	}
	document = document.Clone()
	if document.Status == sales.StatusDraft {
		profile, err := s.store.CompanyProfile(ctx, actor.CompanyID)
		if err != nil {
			return SalesPDF{}, err
		}
		document.Issuer = salesIssuer(profile)
	}
	if s.assets != nil {
		assets, err := resolvePDFAssets(ctx, actor.CompanyID, document.Issuer.LogoAssetID, document.Issuer.SignatureAssetID, document.Issuer.StampAssetID, s.assets)
		if err != nil {
			return SalesPDF{}, err
		}
		document.Assets = assets
	}
	data, err := s.renderer.RenderSales(document, copy)
	if err != nil {
		return SalesPDF{}, fmt.Errorf("render sales document %s: %w", document.ID, err)
	}
	filename, err := salesPDFFilename(document, copy)
	if err != nil {
		return SalesPDF{}, err
	}
	return SalesPDF{Data: data, Filename: filename}, nil
}

func salesPDFFilename(document sales.Document, copy bool) (string, error) {
	var prefix string
	switch document.Type {
	case sales.TypeQuotation:
		prefix = "quotation"
	case sales.TypeInvoice:
		prefix = "invoice"
	case sales.TypeReceipt:
		prefix = "receipt"
	case sales.TypeTaxInvoice:
		prefix = "tax-invoice"
	case sales.TypeCreditNote:
		prefix = "credit-note"
	case sales.TypeDebitNote:
		prefix = "debit-note"
	default:
		return "", sales.NewValidationError(-1, "type", fmt.Errorf("%w: unsupported PDF document type", sales.ErrInvalid))
	}
	number := strings.TrimSpace(document.Number)
	if document.Status == sales.StatusDraft || number == "" {
		number = "draft-" + document.ID
	}
	number = safePDFName(number)
	if copy {
		number += "-copy"
	}
	return prefix + "-" + number + ".pdf", nil
}
