package accounting_test

import (
	"context"
	"errors"
	"testing"

	"agentaccount/accounting"
	"agentaccount/party"
	"agentaccount/purchase"
)

type purchasePDFStore struct {
	accounting.PurchaseStore
	order        purchase.Order
	profile      party.CompanyProfile
	calls        int
	gotCompanyID string
	gotID        string
}

func (s *purchasePDFStore) CompanyProfile(_ context.Context, companyID string) (party.CompanyProfile, error) {
	profile := s.profile
	profile.CompanyID = companyID
	return profile, nil
}

func (s *purchasePDFStore) Purchase(_ context.Context, companyID, id string) (purchase.Order, error) {
	s.calls++
	s.gotCompanyID, s.gotID = companyID, id
	if companyID != s.order.CompanyID || id != s.order.ID {
		return purchase.Order{}, accounting.ErrNotFound
	}
	return s.order.Clone(), nil
}

type purchasePDFRenderer struct {
	data  []byte
	err   error
	calls int
	order purchase.Order
}

func (r *purchasePDFRenderer) Render(order purchase.Order) ([]byte, error) {
	r.calls++
	r.order = order
	return r.data, r.err
}

func TestPurchasePDFsRendersOnlyAuthenticatedCompanyOrder(t *testing.T) {
	store := &purchasePDFStore{order: purchase.Order{ID: "po-42", CompanyID: "company-a", Number: "PO/../42", Status: purchase.StatusIssued}}
	renderer := &purchasePDFRenderer{data: []byte("%PDF synthetic")}
	service := accounting.NewPurchasePDFs(store, renderer)
	actor := party.Actor{UserID: "reader", CompanyID: "company-a"}

	result, err := service.Render(context.Background(), actor, "po-42")
	if err != nil {
		t.Fatal(err)
	}
	if string(result.Data) != "%PDF synthetic" || result.Filename != "purchase-order-PO-..-42.pdf" {
		t.Fatalf("unexpected result: %+v", result)
	}
	if store.calls != 1 || renderer.calls != 1 || store.gotCompanyID != "company-a" || store.gotID != "po-42" || renderer.order.ID != "po-42" {
		t.Fatalf("unexpected calls or arguments: store %+v renderer %+v", store, renderer)
	}

	if _, err := service.Render(context.Background(), party.Actor{}, "po-42"); !errors.Is(err, purchase.ErrPermission) {
		t.Fatalf("anonymous render error = %v", err)
	}
	if store.calls != 1 || renderer.calls != 1 {
		t.Fatal("anonymous request reached store or renderer")
	}
	other := party.Actor{UserID: "reader", CompanyID: "company-b"}
	if _, err := service.Render(context.Background(), other, "po-42"); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("cross-company render error = %v", err)
	}
	if renderer.calls != 1 {
		t.Fatal("cross-company miss reached renderer")
	}
}

func TestPurchasePDFsDraftFilenameAndErrors(t *testing.T) {
	store := &purchasePDFStore{order: purchase.Order{ID: "po/draft", CompanyID: "company-a", Status: purchase.StatusDraft}}
	renderer := &purchasePDFRenderer{data: []byte("pdf")}
	service := accounting.NewPurchasePDFs(store, renderer)
	result, err := service.Render(context.Background(), party.Actor{UserID: "reader", CompanyID: "company-a"}, "po/draft")
	if err != nil {
		t.Fatal(err)
	}
	if result.Filename != "purchase-order-draft-po-draft.pdf" {
		t.Fatalf("draft filename = %q", result.Filename)
	}

	renderer.err = errors.New("render failed")
	if _, err := service.Render(context.Background(), party.Actor{UserID: "reader", CompanyID: "company-a"}, "po/draft"); !errors.Is(err, renderer.err) {
		t.Fatalf("renderer error = %v", err)
	}
}
