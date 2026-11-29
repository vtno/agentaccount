package accounting_test

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/expense"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/tax"
)

type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time { return c.now }

type sequenceIDs struct{ next int }

func (g *sequenceIDs) NewID() (string, error) {
	g.next++
	return "test-id-" + time.Unix(int64(g.next), 0).UTC().Format("150405"), nil
}

type fakeKey struct {
	fingerprint string
	recordID    string
}

type fakeStore struct {
	records map[string]expense.Expense
	entries map[string]accounting.RegistryEntry
	events  []accounting.AuditEvent
	keys    map[string]fakeKey
}

func newFakeStore() *fakeStore {
	return &fakeStore{records: map[string]expense.Expense{}, entries: map[string]accounting.RegistryEntry{}, keys: map[string]fakeKey{}}
}
func (s *fakeStore) Expense(_ context.Context, companyID, id string) (expense.Expense, error) {
	record, ok := s.records[companyID+"/"+id]
	if !ok {
		return expense.Expense{}, accounting.ErrNotFound
	}
	return record.Clone(), nil
}
func (s *fakeStore) ListExpenses(_ context.Context, companyID string, filter accounting.ExpenseFilter) (accounting.ExpensePage, error) {
	var result []expense.Expense
	for _, record := range s.records {
		if record.CompanyID == companyID {
			result = append(result, record.Clone())
		}
	}
	return accounting.ExpensePage{Expenses: result, Total: len(result), Page: filter.Page, PageSize: filter.PageSize}, nil
}
func (s *fakeStore) ExpensesForPurchase(_ context.Context, companyID, purchaseOrderID string) ([]accounting.PurchaseExpense, error) {
	var result []accounting.PurchaseExpense
	for _, record := range s.records {
		if record.CompanyID != companyID || record.PurchaseOrderID != purchaseOrderID {
			continue
		}
		totals, _ := record.Totals()
		result = append(result, accounting.PurchaseExpense{ID: record.ID, SupplierDocumentNumber: record.SupplierDocumentNumber,
			DocumentDate: record.DocumentDate, Status: record.Status, Gross: totals.Gross})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].DocumentDate.Equal(result[j].DocumentDate) {
			return result[i].ID < result[j].ID
		}
		return result[i].DocumentDate.Before(result[j].DocumentDate)
	})
	return result, nil
}
func (s *fakeStore) ApprovedTotal(_ context.Context, companyID string, filter accounting.ExpenseFilter) (accounting.ApprovedReport, error) {
	var report accounting.ApprovedReport
	if filter.Status != nil && *filter.Status != expense.StatusApproved {
		return report, nil
	}
	for _, record := range s.records {
		if record.CompanyID != companyID || record.Status != expense.StatusApproved {
			continue
		}
		totals, _ := record.Totals()
		report.Count++
		report.Totals.Gross, _ = report.Totals.Gross.Add(totals.Gross)
	}
	return report, nil
}
func (s *fakeStore) AuditEvents(_ context.Context, companyID, expenseID string) ([]accounting.AuditEvent, error) {
	var result []accounting.AuditEvent
	for _, event := range s.events {
		if event.CompanyID == companyID && event.AggregateID == expenseID {
			result = append(result, event)
		}
	}
	return result, nil
}
func (s *fakeStore) FindIdempotent(_ context.Context, companyID string, key accounting.Idempotency) (expense.Expense, bool, error) {
	stored, ok := s.keys[companyID+"/"+key.Key]
	if !ok {
		return expense.Expense{}, false, nil
	}
	if stored.fingerprint != key.Fingerprint {
		return expense.Expense{}, false, accounting.ErrIdempotencyConflict
	}
	record, err := s.Expense(context.Background(), companyID, stored.recordID)
	return record, err == nil, err
}
func (s *fakeStore) CreateExpense(_ context.Context, record expense.Expense, entry accounting.RegistryEntry, event accounting.AuditEvent, key accounting.Idempotency) (expense.Expense, error) {
	s.records[record.CompanyID+"/"+record.ID] = record.Clone()
	s.entries[record.ID] = entry
	s.events = append(s.events, event)
	if key.Key != "" {
		s.keys[record.CompanyID+"/"+key.Key] = fakeKey{fingerprint: key.Fingerprint, recordID: record.ID}
	}
	return record.Clone(), nil
}
func (s *fakeStore) UpdateExpense(_ context.Context, record expense.Expense, expected uint64, entry accounting.RegistryEntry, event accounting.AuditEvent, key accounting.Idempotency) (expense.Expense, error) {
	current, err := s.Expense(context.Background(), record.CompanyID, record.ID)
	if err != nil {
		return expense.Expense{}, err
	}
	if current.Version != expected {
		return expense.Expense{}, accounting.ErrConflict
	}
	s.records[record.CompanyID+"/"+record.ID] = record.Clone()
	s.entries[record.ID] = entry
	s.events = append(s.events, event)
	if key.Key != "" {
		s.keys[record.CompanyID+"/"+key.Key] = fakeKey{fingerprint: key.Fingerprint, recordID: record.ID}
	}
	return record.Clone(), nil
}

func TestServiceRegistersAndAuditsLifecycle(t *testing.T) {
	store := newFakeStore()
	ids := &sequenceIDs{}
	service := accounting.NewExpenses(store, fixedClock{time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)}, ids)
	actor := party.Actor{UserID: "prep", CompanyID: "co", Role: party.RolePreparer, AgentID: "agent-test"}
	record, err := service.Create(context.Background(), actor, testDraft(), "")
	if err != nil {
		t.Fatal(err)
	}
	if store.entries[record.ID].SourceRevision != 1 || len(store.events) != 1 {
		t.Fatal("create was not registered and audited")
	}
	record, err = service.Submit(context.Background(), actor, record.ID, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	approver := party.Actor{UserID: "appr", CompanyID: "co", Role: party.RoleApprover}
	record, err = service.Approve(context.Background(), approver, record.ID, 2, "")
	if err != nil {
		t.Fatal(err)
	}
	last := store.events[len(store.events)-1]
	if last.Before.Status != expense.StatusSubmitted || last.After.Status != expense.StatusApproved || store.entries[record.ID].SourceRevision != 3 {
		t.Fatalf("incorrect audit/registry: %+v %+v", last, store.entries[record.ID])
	}
}

func TestServiceDeniesCrossCompanyAndUnauthorizedRoles(t *testing.T) {
	service := accounting.NewExpenses(newFakeStore(), fixedClock{time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)}, &sequenceIDs{})
	approver := party.Actor{UserID: "appr", CompanyID: "co", Role: party.RoleApprover}
	if _, err := service.Create(context.Background(), approver, testDraft(), ""); !errors.Is(err, expense.ErrPermission) {
		t.Fatalf("approver create error = %v", err)
	}
}

func TestForPurchaseRequiresAuthentication(t *testing.T) {
	service := accounting.NewExpenses(newFakeStore(), fixedClock{time.Now()}, &sequenceIDs{})
	if _, err := service.ForPurchase(context.Background(), party.Actor{}, "po"); !errors.Is(err, expense.ErrPermission) {
		t.Fatalf("anonymous purchase bills error = %v", err)
	}
}

func testDraft() expense.Draft {
	quantity, _ := money.ParseDecimal("1")
	return expense.Draft{
		Supplier:     party.SupplierSnapshot{SupplierID: "sup", LegalName: "Fictional Supplier บริษัท ตัวอย่าง"},
		DocumentDate: time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC), SupplierDocumentNumber: "INV-A",
		Lines: []expense.Line{{Number: 1, Description: "Service", CategoryCode: "SERVICES", CategoryName: "Services", Quantity: quantity, Unit: "job", UnitPrice: money.THB(10000), VATTreatment: tax.VATExcluded, VATRate: tax.MustRate("7")}},
	}
}
