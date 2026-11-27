package accounting_test

import (
	"context"
	"errors"
	"testing"

	"agentaccount/accounting"
	"agentaccount/document"
	"agentaccount/party"
	"agentaccount/purchase"
	"agentaccount/sales"
)

type pdfAssetResolverFake struct {
	ids    []string
	images map[string]document.AssetImage
	err    error
}

func (s *pdfAssetResolverFake) ResolveCompanyAsset(_ context.Context, _ string, id string) (document.AssetImage, error) {
	s.ids = append(s.ids, id)
	if s.err != nil {
		return document.AssetImage{}, s.err
	}
	return s.images[id], nil
}

func TestPurchasePDFAssetsUseSnapshotsAndCurrentDraftProfile(t *testing.T) {
	actor := party.Actor{UserID: "reader", CompanyID: "company-a"}
	issued := purchase.Order{ID: "issued", CompanyID: actor.CompanyID, Status: purchase.StatusIssued, Issuer: purchase.IssuerSnapshot{LogoAssetID: "logo-frozen"}}
	draft := purchase.Order{ID: "draft", CompanyID: actor.CompanyID, Status: purchase.StatusDraft}
	store := &purchasePDFStore{}
	store.order = issued
	resolver := &pdfAssetResolverFake{images: map[string]document.AssetImage{
		"logo-frozen":  {MediaType: "image/png", Data: []byte("frozen")},
		"logo-current": {MediaType: "image/png", Data: []byte("current")},
	}}
	renderer := &purchasePDFRenderer{data: []byte("pdf")}
	service := accounting.NewPurchasePDFsWithAssets(store, renderer, resolver)
	if _, err := service.Render(context.Background(), actor, issued.ID); err != nil {
		t.Fatal(err)
	}
	if len(resolver.ids) != 1 || resolver.ids[0] != "logo-frozen" || string(renderer.order.Assets.Logo.Data) != "frozen" {
		t.Fatalf("issued assets = %+v, calls = %v", renderer.order.Assets, resolver.ids)
	}
	store.order = draft
	store.profile = party.CompanyProfile{CompanyID: actor.CompanyID, LogoAssetID: "logo-current"}
	resolver.ids = nil
	if _, err := service.Render(context.Background(), actor, draft.ID); err != nil {
		t.Fatal(err)
	}
	if len(resolver.ids) != 1 || resolver.ids[0] != "logo-current" || renderer.order.Issuer.LogoAssetID != "logo-current" {
		t.Fatalf("draft assets = %+v, calls = %v", renderer.order, resolver.ids)
	}
	resolver.err = errors.New("missing asset")
	if _, err := service.Render(context.Background(), actor, draft.ID); !errors.Is(err, resolver.err) {
		t.Fatalf("resolver error = %v", err)
	}
}

func TestSalesPDFAssetsNeverUseCurrentAssetsForIssuedRecords(t *testing.T) {
	actor := party.Actor{UserID: "reader", CompanyID: "company-a"}
	issued := sales.Document{ID: "issued", CompanyID: actor.CompanyID, Type: sales.TypeInvoice, Status: sales.StatusIssued, Issuer: sales.IssuerSnapshot{LogoAssetID: "logo-frozen"}}
	store := &fakeSalesPDFStore{records: map[string]sales.Document{"company-a/issued": issued}, profile: party.CompanyProfile{LogoAssetID: "logo-current"}}
	resolver := &pdfAssetResolverFake{images: map[string]document.AssetImage{"logo-frozen": {MediaType: "image/png", Data: []byte("frozen")}}}
	renderer := &fakeSalesPDFRenderer{}
	if _, err := accounting.NewSalesPDFsWithAssets(store, renderer, resolver).Render(context.Background(), actor, issued.ID, false); err != nil {
		t.Fatal(err)
	}
	if store.profileCalls != 0 || len(resolver.ids) != 1 || resolver.ids[0] != "logo-frozen" || string(renderer.document.Assets.Logo.Data) != "frozen" {
		t.Fatalf("profile calls = %d, asset calls = %v", store.profileCalls, resolver.ids)
	}
	legacy := issued.Clone()
	legacy.Issuer.LogoAssetID = ""
	store.records["company-a/issued"] = legacy
	resolver.ids = nil
	if _, err := accounting.NewSalesPDFsWithAssets(store, renderer, resolver).Render(context.Background(), actor, legacy.ID, false); err != nil {
		t.Fatal(err)
	}
	if len(resolver.ids) != 0 {
		t.Fatalf("legacy record resolved current assets: %v", resolver.ids)
	}
}
