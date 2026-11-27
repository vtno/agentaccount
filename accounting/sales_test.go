package accounting_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/sales"
	"agentaccount/tax"
)

type fakeSalesStore struct {
	records         map[string]sales.Document
	replays         map[string]sales.Document
	profile         party.CompanyProfile
	profileCalls    int
	receiptPayments []sales.PaymentSnapshot
	issuedSales     accounting.IssuedSalesReport
	events          []accounting.AuditEvent
}

func (s *fakeSalesStore) Sale(_ context.Context, companyID, id string) (sales.Document, error) {
	record, ok := s.records[companyID+"/"+id]
	if !ok {
		return sales.Document{}, accounting.ErrNotFound
	}
	return record.Clone(), nil
}

func (s *fakeSalesStore) ListSales(_ context.Context, companyID string, filter accounting.SalesFilter) (accounting.SalesPage, error) {
	page := accounting.SalesPage{Page: filter.Page, PageSize: filter.PageSize}
	for _, record := range s.records {
		if record.CompanyID == companyID && (filter.Type == nil || record.Type == *filter.Type) && (filter.Status == nil || record.Status == *filter.Status) {
			page.Documents = append(page.Documents, record.Clone())
		}
	}
	page.Total = len(page.Documents)
	return page, nil
}

func (s *fakeSalesStore) IssuedSalesTotal(_ context.Context, _ string, _, _ *time.Time) (accounting.IssuedSalesReport, error) {
	return s.issuedSales, nil
}

func (s *fakeSalesStore) AuditEvents(_ context.Context, _, _ string) ([]accounting.AuditEvent, error) {
	return nil, nil
}

func (s *fakeSalesStore) CompanyProfile(_ context.Context, companyID string) (party.CompanyProfile, error) {
	s.profileCalls++
	profile := s.profile
	profile.CompanyID = companyID
	return profile, nil
}

func (s *fakeSalesStore) SalesRelations(_ context.Context, _, _ string) ([]accounting.SalesRelation, error) {
	return nil, nil
}

func (s *fakeSalesStore) ReceiptPaymentSnapshots(_ context.Context, _, _ string, _ []string) ([]sales.PaymentSnapshot, error) {
	return append([]sales.PaymentSnapshot(nil), s.receiptPayments...), nil
}

func (s *fakeSalesStore) IssueSale(_ context.Context, _ party.Actor, _ string, _ uint64, _ string, _ sales.IssuerSnapshot, _ time.Time, _ accounting.AuditEvent, _ accounting.Idempotency) (sales.Document, error) {
	return sales.Document{}, nil
}

func (s *fakeSalesStore) FindIdempotentSale(_ context.Context, companyID string, key accounting.Idempotency) (sales.Document, bool, error) {
	record, ok := s.replays[companyID+"/"+key.Key]
	return record.Clone(), ok, nil
}

func (s *fakeSalesStore) CreateSale(_ context.Context, record sales.Document, _ accounting.RegistryEntry, event accounting.AuditEvent, key accounting.Idempotency) (sales.Document, error) {
	s.records[record.CompanyID+"/"+record.ID] = record.Clone()
	s.events = append(s.events, event)
	if key.Key != "" {
		s.replays[record.CompanyID+"/"+key.Key] = record.Clone()
	}
	return record.Clone(), nil
}

func (s *fakeSalesStore) UpdateSale(_ context.Context, record sales.Document, expectedVersion uint64, _ accounting.RegistryEntry, _ accounting.AuditEvent, key accounting.Idempotency) (sales.Document, error) {
	identity := record.CompanyID + "/" + record.ID
	if s.records[identity].Version != expectedVersion {
		return sales.Document{}, accounting.ErrConflict
	}
	s.records[identity] = record.Clone()
	if key.Key != "" {
		s.replays[record.CompanyID+"/"+key.Key] = record.Clone()
	}
	return record.Clone(), nil
}

func TestSalesDraftUseCaseAuthorizationAndIdempotency(t *testing.T) {
	store := &fakeSalesStore{records: map[string]sales.Document{}, replays: map[string]sales.Document{}}
	service := accounting.NewSales(store, fixedClock{time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC)}, &sequenceIDs{})
	actor := party.Actor{UserID: "preparer", CompanyID: "company-1", Role: party.RolePreparer}
	input := sales.Draft{Type: sales.TypeQuotation, Customer: sales.Customer{CustomerID: "customer-1"}}
	created, err := service.Create(context.Background(), actor, input, "create-key")
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := service.Create(context.Background(), actor, input, "create-key")
	if err != nil || replayed.ID != created.ID {
		t.Fatalf("idempotent create = %+v, %v", replayed, err)
	}
	if _, err := service.Create(context.Background(), party.Actor{UserID: "reader", CompanyID: "company-1", Role: party.RoleApprover}, input, ""); !errors.Is(err, sales.ErrPermission) {
		t.Fatalf("approver create = %v", err)
	}
	if _, err := service.Get(context.Background(), party.Actor{}, created.ID); !errors.Is(err, sales.ErrPermission) {
		t.Fatalf("anonymous get = %v", err)
	}
	if _, err := service.Get(context.Background(), party.Actor{UserID: "reader", CompanyID: "company-2"}, created.ID); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("cross-company get = %v", err)
	}
	updated, err := service.Update(context.Background(), actor, created.ID, 1, sales.Draft{Reference: "updated"}, "update-key")
	if err != nil || updated.Version != 2 || updated.Type != sales.TypeQuotation {
		t.Fatalf("update = %+v, %v", updated, err)
	}
	replayed, err = service.Update(context.Background(), actor, created.ID, 1, sales.Draft{Reference: "updated"}, "update-key")
	if err != nil || replayed.Version != 2 {
		t.Fatalf("idempotent update = %+v, %v", replayed, err)
	}
	invoice := sales.TypeInvoice
	documents, err := service.List(context.Background(), actor, accounting.SalesFilter{Type: &invoice})
	if err != nil || len(documents.Documents) != 0 {
		t.Fatalf("invoice list = %+v, %v", documents, err)
	}
}

func TestSalesIssueReadinessUsesCompanyProfile(t *testing.T) {
	store := &fakeSalesStore{profile: party.CompanyProfile{LegalName: "Incomplete issuer"}}
	service := accounting.NewSales(store, nil, nil)
	actor := party.Actor{UserID: "preparer", CompanyID: "company-1", Role: party.RolePreparer}
	quantity, err := money.ParseDecimal("1")
	if err != nil {
		t.Fatal(err)
	}
	record := sales.Document{
		ID: "quote-1", CompanyID: actor.CompanyID, Type: sales.TypeQuotation, Version: 1, Status: sales.StatusDraft,
		Customer: sales.Customer{CustomerID: "customer-1", LegalName: "Customer"}, DocumentDate: time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC),
		Lines: []sales.Line{{Number: 1, Description: "Service", Quantity: quantity, Unit: "job", UnitPrice: money.THB(10000), UnitPriceSet: true, VATTreatment: tax.VATExcluded, VATRate: 700, VATRateSet: true}},
	}
	ready, err := service.CanIssue(context.Background(), actor, record)
	if err != nil || ready {
		t.Fatalf("incomplete profile readiness = %v, %v", ready, err)
	}
	store.profile = party.CompanyProfile{LegalName: "Issuer", Address: "Address", TaxID: "0105550000000", Branch: "00000", OutputLanguage: "en"}
	ready, err = service.CanIssue(context.Background(), actor, record)
	if err != nil || !ready {
		t.Fatalf("complete profile readiness = %v, %v", ready, err)
	}
}

func TestReceiptPaymentOptionsUseRemainingCash(t *testing.T) {
	store := &fakeSalesStore{receiptPayments: []sales.PaymentSnapshot{
		{AllocationID: "remaining", Cash: money.THB(2500)},
		{AllocationID: "reversed", Cash: 0},
	}}
	service := accounting.NewSales(store, nil, nil)
	actor := party.Actor{UserID: "preparer", CompanyID: "company-1", Role: party.RolePreparer}
	payments, err := service.ReceiptPaymentOptions(context.Background(), actor, "invoice-1", []string{"remaining", "reversed"})
	if err != nil || len(payments) != 1 || payments[0].AllocationID != "remaining" || payments[0].Cash != money.THB(2500) {
		t.Fatalf("receipt payment options = %+v, %v", payments, err)
	}
	actor.Role = party.RoleApprover
	if _, err := service.ReceiptPaymentOptions(context.Background(), actor, "invoice-1", nil); !errors.Is(err, sales.ErrPermission) {
		t.Fatalf("approver receipt payment options = %v", err)
	}
}

func TestSalesAdjustmentUseCaseAuditReplayAndIssuedTotalAuthorization(t *testing.T) {
	ctx := context.Background()
	owner := party.Actor{UserID: "owner", CompanyID: "company-1", Role: party.RoleOwner}
	preparer := party.Actor{UserID: "preparer", CompanyID: "company-1", Role: party.RolePreparer}
	quantity, err := money.ParseDecimal("1")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC)
	source, err := sales.New("invoice-1", owner, sales.Draft{
		Type: sales.TypeInvoice, DocumentDate: now, Customer: sales.Customer{CustomerID: "customer-1", LegalName: "Customer"},
		Lines: []sales.Line{{Number: 1, Description: "Service", Quantity: quantity, Unit: "job", UnitPrice: money.THB(10000), UnitPriceSet: true, VATTreatment: tax.VATExcluded, VATRate: 700, VATRateSet: true}},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := source.Issue(owner, 1, "INV-1", sales.IssuerSnapshot{LegalName: "Issuer", Address: "Address", TaxID: "0105550000000", Branch: "00000", Language: "en"}, now); err != nil {
		t.Fatal(err)
	}
	store := &fakeSalesStore{records: map[string]sales.Document{"company-1/invoice-1": source}, replays: map[string]sales.Document{}, issuedSales: accounting.IssuedSalesReport{Count: 3}}
	service := accounting.NewSales(store, fixedClock{now}, &sequenceIDs{})
	input := sales.AdjustmentDraft{
		Type: sales.TypeCreditNote, SourceDocumentID: source.ID, DocumentDate: now, Reason: "Service returned",
		Lines: []sales.AdjustmentLineDraft{{SourceLineNumber: 1, Line: sales.Line{
			Number: 1, Description: "Returned service", Quantity: quantity, Unit: "job", UnitPrice: money.THB(2000), UnitPriceSet: true,
			VATTreatment: tax.VATExcluded, VATRate: 700, VATRateSet: true,
		}}},
	}
	created, err := service.CreateAdjustment(ctx, preparer, input, "adjustment-create")
	if err != nil || created.SourceDocumentID != source.ID || created.AdjustmentRevisedTotals.Gross != money.THB(8560) {
		t.Fatalf("created adjustment = %+v, %v", created, err)
	}
	replayed, err := service.CreateAdjustment(ctx, preparer, input, "adjustment-create")
	if err != nil || replayed.ID != created.ID || len(store.events) != 1 {
		t.Fatalf("adjustment replay = %+v, %v, events=%d", replayed, err, len(store.events))
	}
	event := store.events[0]
	if event.Action != "sales.create_adjustment" || event.Reason != "Service returned" || event.After.SourceDocumentNumber != "INV-1" ||
		event.After.AdjustmentSign != -1 || event.After.Totals.Gross != "21.40" || event.After.AdjustmentOriginalTotals.Gross != "107.00" ||
		event.After.AdjustmentRevisedTotals.Gross != "85.60" || event.After.AdjustmentSignedTotals.Gross != "-21.40" || len(event.After.AdjustmentLines) != 1 {
		t.Fatalf("adjustment audit = %+v", event)
	}
	approver := party.Actor{UserID: "approver", CompanyID: "company-1", Role: party.RoleApprover}
	if _, err := service.CreateAdjustment(ctx, approver, input, "adjustment-denied"); !errors.Is(err, sales.ErrPermission) {
		t.Fatalf("approver adjustment = %v", err)
	}
	report, err := service.IssuedTotal(ctx, preparer, nil, nil)
	if err != nil || report.Count != 3 {
		t.Fatalf("issued sales total = %+v, %v", report, err)
	}
	if _, err := service.IssuedTotal(ctx, party.Actor{}, nil, nil); !errors.Is(err, sales.ErrPermission) {
		t.Fatalf("anonymous issued sales total = %v", err)
	}
	from, to := now, now.Add(-time.Hour)
	if _, err := service.IssuedTotal(ctx, preparer, &from, &to); !errors.Is(err, sales.ErrInvalid) {
		t.Fatalf("reversed issued sales period = %v", err)
	}
}
