package accounting_test

import (
	"context"
	"errors"
	"testing"

	"agentaccount/accounting"
	"agentaccount/party"
	"agentaccount/purchase"
)

type purchaseAuditStore struct {
	accounting.PurchaseStore
	record         purchase.Order
	events         []accounting.AuditEvent
	auditCompanyID string
}

func (s *purchaseAuditStore) Purchase(_ context.Context, companyID, id string) (purchase.Order, error) {
	if companyID != s.record.CompanyID || id != s.record.ID {
		return purchase.Order{}, accounting.ErrNotFound
	}
	return s.record.Clone(), nil
}

func (s *purchaseAuditStore) AuditEvents(_ context.Context, companyID, _ string) ([]accounting.AuditEvent, error) {
	s.auditCompanyID = companyID
	return s.events, nil
}

func TestPurchasesAuditUsesActorCompanyAndRequiresAuthentication(t *testing.T) {
	store := &purchaseAuditStore{
		record: purchase.Order{ID: "po-1", CompanyID: "company-test"},
		events: []accounting.AuditEvent{{ID: "audit-1", CompanyID: "company-test", AggregateID: "po-1"}},
	}
	service := accounting.NewPurchases(store, nil, nil)
	actor := party.Actor{UserID: "reader", CompanyID: "company-test", Role: party.RolePreparer}

	events, err := service.Audit(context.Background(), actor, "po-1")
	if err != nil || len(events) != 1 || events[0].ID != "audit-1" || store.auditCompanyID != actor.CompanyID {
		t.Fatalf("purchase audit = %+v, company %q, err %v", events, store.auditCompanyID, err)
	}
	if _, err := service.Audit(context.Background(), party.Actor{}, "po-1"); !errors.Is(err, purchase.ErrPermission) {
		t.Fatalf("anonymous purchase audit = %v", err)
	}
	if _, err := service.Audit(context.Background(), party.Actor{UserID: "other", CompanyID: "company-other", Role: party.RolePreparer}, "po-1"); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("cross-company purchase audit = %v", err)
	}
}
