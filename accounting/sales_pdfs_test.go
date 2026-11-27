package accounting_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"agentaccount/accounting"
	"agentaccount/party"
	"agentaccount/sales"
)

type fakeSalesPDFStore struct {
	records      map[string]sales.Document
	profile      party.CompanyProfile
	profileCalls int
}

func (s *fakeSalesPDFStore) Sale(_ context.Context, companyID, id string) (sales.Document, error) {
	record, ok := s.records[companyID+"/"+id]
	if !ok {
		return sales.Document{}, accounting.ErrNotFound
	}
	return record.Clone(), nil
}

func (s *fakeSalesPDFStore) CompanyProfile(_ context.Context, companyID string) (party.CompanyProfile, error) {
	s.profileCalls++
	profile := s.profile
	profile.CompanyID = companyID
	return profile, nil
}

type fakeSalesPDFRenderer struct {
	document sales.Document
	copy     bool
	data     []byte
	err      error
}

func (r *fakeSalesPDFRenderer) RenderSales(document sales.Document, copy bool) ([]byte, error) {
	r.document = document
	r.copy = copy
	return r.data, r.err
}

func TestSalesPDFsAuthorizationAndFrozenSnapshots(t *testing.T) {
	actor := party.Actor{UserID: "reader", CompanyID: "company-1", Role: party.Role("viewer")}
	draft := sales.Document{ID: "sale-1", CompanyID: actor.CompanyID, Type: sales.TypeInvoice, Status: sales.StatusDraft, Issuer: sales.IssuerSnapshot{LegalName: "Old draft issuer"}}
	issued := sales.Document{ID: "sale-2", CompanyID: actor.CompanyID, Type: sales.TypeReceipt, Number: "REC/2026/1", Status: sales.StatusIssued, Issuer: sales.IssuerSnapshot{LegalName: "Frozen issuer"}}
	store := &fakeSalesPDFStore{
		records: map[string]sales.Document{"company-1/sale-1": draft, "company-1/sale-2": issued},
		profile: party.CompanyProfile{LegalName: "Current profile", OutputLanguage: "th"},
	}
	renderer := &fakeSalesPDFRenderer{data: []byte("%PDF-synthetic")}
	service := accounting.NewSalesPDFs(store, renderer)
	if _, err := service.Render(context.Background(), party.Actor{}, draft.ID, false); !errors.Is(err, sales.ErrPermission) {
		t.Fatalf("anonymous render error = %v", err)
	}
	if _, err := service.Render(context.Background(), party.Actor{UserID: "other", CompanyID: "company-2", Role: party.Role("viewer")}, draft.ID, false); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("cross-company render error = %v", err)
	}
	if store.profileCalls != 0 {
		t.Fatal("authorization or isolation failure read company profile")
	}

	preview, err := service.Render(context.Background(), actor, draft.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if !renderer.copy || renderer.document.Issuer.LegalName != "Current profile" || renderer.document.Issuer.Language != "th" {
		t.Fatalf("draft renderer input = %+v, copy %v", renderer.document, renderer.copy)
	}
	if preview.Filename != "invoice-draft-sale-1-copy.pdf" || string(preview.Data) != "%PDF-synthetic" {
		t.Fatalf("draft PDF = %+v", preview)
	}
	if store.records["company-1/sale-1"].Issuer.LegalName != "Old draft issuer" {
		t.Fatal("draft profile preview mutated stored document")
	}

	result, err := service.Render(context.Background(), actor, issued.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if store.profileCalls != 1 {
		t.Fatalf("profile calls = %d, want only the draft lookup", store.profileCalls)
	}
	if renderer.document.Issuer.LegalName != "Frozen issuer" || renderer.copy {
		t.Fatalf("issued renderer input = %+v, copy %v", renderer.document, renderer.copy)
	}
	if result.Filename != "receipt-REC-2026-1.pdf" {
		t.Fatalf("safe issued filename = %q", result.Filename)
	}
}

func TestSalesPDFsFilenamesAndRendererError(t *testing.T) {
	actor := party.Actor{UserID: "reader", CompanyID: "company-1", Role: party.Role("viewer")}
	types := []struct {
		typeID sales.Type
		prefix string
	}{{sales.TypeQuotation, "quotation"}, {sales.TypeInvoice, "invoice"}, {sales.TypeReceipt, "receipt"}, {sales.TypeTaxInvoice, "tax-invoice"}, {sales.TypeCreditNote, "credit-note"}, {sales.TypeDebitNote, "debit-note"}}
	for _, test := range types {
		t.Run(string(test.typeID), func(t *testing.T) {
			record := sales.Document{ID: "id", CompanyID: actor.CompanyID, Type: test.typeID, Number: " № / " + strings.Repeat("x", 130), Status: sales.StatusIssued}
			store := &fakeSalesPDFStore{records: map[string]sales.Document{"company-1/id": record}}
			result, err := accounting.NewSalesPDFs(store, &fakeSalesPDFRenderer{}).Render(context.Background(), actor, record.ID, false)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(result.Filename, test.prefix+"-") || !strings.HasSuffix(result.Filename, ".pdf") || strings.ContainsAny(result.Filename, "/ №") {
				t.Fatalf("unsafe filename %q", result.Filename)
			}
			copyResult, err := accounting.NewSalesPDFs(store, &fakeSalesPDFRenderer{}).Render(context.Background(), actor, record.ID, true)
			if err != nil || !strings.HasSuffix(copyResult.Filename, "-copy.pdf") {
				t.Fatalf("long copy filename = %q, %v", copyResult.Filename, err)
			}
		})
	}

	record := sales.Document{ID: "id", CompanyID: actor.CompanyID, Type: sales.TypeInvoice, Status: sales.StatusIssued}
	store := &fakeSalesPDFStore{records: map[string]sales.Document{"company-1/id": record}}
	rendererFailure := errors.New("synthetic renderer failure")
	if _, err := accounting.NewSalesPDFs(store, &fakeSalesPDFRenderer{err: rendererFailure}).Render(context.Background(), actor, record.ID, false); !errors.Is(err, rendererFailure) {
		t.Fatalf("renderer error = %v", err)
	}
	record.Type = sales.Type("unknown")
	store.records["company-1/id"] = record
	if _, err := accounting.NewSalesPDFs(store, &fakeSalesPDFRenderer{}).Render(context.Background(), actor, record.ID, false); !errors.Is(err, sales.ErrInvalid) {
		t.Fatalf("unknown type error = %v", err)
	}
}
