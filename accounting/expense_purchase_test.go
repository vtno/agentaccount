package accounting_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/expense"
	"agentaccount/party"
	"agentaccount/purchase"
)

type fakeExpensePurchases struct {
	orders map[string]purchase.Order
	calls  int
}

func (s *fakeExpensePurchases) Purchase(_ context.Context, companyID, id string) (purchase.Order, error) {
	s.calls++
	order, ok := s.orders[companyID+"/"+id]
	if !ok {
		return purchase.Order{}, accounting.ErrNotFound
	}
	return order.Clone(), nil
}

func linkedExpenseService(store *fakeStore, purchases *fakeExpensePurchases) *accounting.Expenses {
	return accounting.NewExpensesWithPurchase(store, purchases, fixedClock{time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)}, &sequenceIDs{})
}

func TestExpensePurchaseValidationCopiesSupplierAndPreservesAuthorization(t *testing.T) {
	store := newFakeStore()
	purchases := &fakeExpensePurchases{orders: map[string]purchase.Order{
		"co/po-issued": {ID: "po-issued", CompanyID: "co", Status: purchase.StatusIssued, Supplier: party.SupplierSnapshot{SupplierID: "sup-po", LegalName: "PO Supplier"}},
	}}
	service := linkedExpenseService(store, purchases)
	actor := party.Actor{UserID: "prep", CompanyID: "co", Role: party.RolePreparer}
	input := testDraft()
	input.Supplier = party.SupplierSnapshot{}
	input.PurchaseOrderID = " po-issued "
	created, err := service.Create(context.Background(), actor, input, "")
	if err != nil {
		t.Fatal(err)
	}
	if created.PurchaseOrderID != "po-issued" || created.Supplier != purchases.orders["co/po-issued"].Supplier {
		t.Fatalf("linked expense = %+v", created)
	}
	if store.events[0].After.PurchaseOrderID != "po-issued" {
		t.Fatalf("audit purchase_order_id = %q", store.events[0].After.PurchaseOrderID)
	}
	if _, err := service.Create(context.Background(), party.Actor{}, input, ""); !errors.Is(err, expense.ErrPermission) || purchases.calls != 1 {
		t.Fatalf("unauthorized create = %v, purchase calls = %d", err, purchases.calls)
	}
}

func TestExpensePurchaseValidationFailuresAreFieldedAndSafe(t *testing.T) {
	actor := party.Actor{UserID: "prep", CompanyID: "co", Role: party.RolePreparer}
	for _, test := range []struct {
		name  string
		order purchase.Order
	}{
		{name: "draft", order: purchase.Order{Status: purchase.StatusDraft}},
		{name: "void", order: purchase.Order{Status: purchase.StatusVoid}},
		{name: "cross company", order: purchase.Order{CompanyID: "other", Status: purchase.StatusIssued}},
		{name: "supplier mismatch", order: purchase.Order{CompanyID: "co", Status: purchase.StatusIssued, Supplier: party.SupplierSnapshot{SupplierID: "other-supplier"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.order.ID == "" {
				test.order.ID = "po"
			}
			if test.order.CompanyID == "" {
				test.order.CompanyID = "co"
			}
			if test.order.Supplier.SupplierID == "" {
				test.order.Supplier.SupplierID = "sup"
			}
			store := newFakeStore()
			purchases := &fakeExpensePurchases{orders: map[string]purchase.Order{"co/po": test.order}}
			input := testDraft()
			input.PurchaseOrderID = "po"
			_, err := linkedExpenseService(store, purchases).Create(context.Background(), actor, input, "")
			assertPurchaseOrderValidation(t, err)
			if len(store.records) != 0 || len(store.events) != 0 {
				t.Fatal("invalid link created source or audit records")
			}
		})
	}

	store := newFakeStore()
	input := testDraft()
	input.PurchaseOrderID = "missing"
	_, err := linkedExpenseService(store, &fakeExpensePurchases{orders: map[string]purchase.Order{}}).Create(context.Background(), actor, input, "")
	assertPurchaseOrderValidation(t, err)
	_, err = accounting.NewExpenses(store, fixedClock{time.Now()}, &sequenceIDs{}).Create(context.Background(), actor, input, "")
	assertPurchaseOrderValidation(t, err)
}

func TestExpensePurchaseReplaySkipsValidationAndChangedLinkConflicts(t *testing.T) {
	store := newFakeStore()
	purchases := &fakeExpensePurchases{orders: map[string]purchase.Order{
		"co/po": {ID: "po", CompanyID: "co", Status: purchase.StatusIssued, Supplier: testDraft().Supplier},
	}}
	service := linkedExpenseService(store, purchases)
	actor := party.Actor{UserID: "prep", CompanyID: "co", Role: party.RolePreparer}
	input := testDraft()
	input.PurchaseOrderID = "po"
	created, err := service.Create(context.Background(), actor, input, "create-key")
	if err != nil {
		t.Fatal(err)
	}
	delete(purchases.orders, "co/po")
	replayed, err := service.Create(context.Background(), actor, input, "create-key")
	if err != nil || replayed.ID != created.ID || purchases.calls != 1 {
		t.Fatalf("replay = %+v, %v, calls = %d", replayed, err, purchases.calls)
	}
	changed := input
	changed.PurchaseOrderID = "different"
	if _, err := service.Create(context.Background(), actor, changed, "create-key"); !errors.Is(err, accounting.ErrIdempotencyConflict) {
		t.Fatalf("changed link replay = %v", err)
	}
	if len(store.records) != 1 || len(store.events) != 1 {
		t.Fatal("replays created extra source or audit rows")
	}
}

func TestLinkPurchaseEditsCompleteDraftAndAuditsDedicatedAction(t *testing.T) {
	store := newFakeStore()
	purchases := &fakeExpensePurchases{orders: map[string]purchase.Order{
		"co/po-first":  {ID: "po-first", CompanyID: "co", Status: purchase.StatusIssued, Supplier: testDraft().Supplier},
		"co/po-second": {ID: "po-second", CompanyID: "co", Status: purchase.StatusClosed, Supplier: testDraft().Supplier},
	}}
	service := linkedExpenseService(store, purchases)
	actor := party.Actor{UserID: "prep", CompanyID: "co", Role: party.RolePreparer}
	created, err := service.Create(context.Background(), actor, testDraft(), "")
	if err != nil {
		t.Fatal(err)
	}
	linked, err := service.LinkPurchase(context.Background(), actor, created.ID, created.Version, " po-first ", "link-key")
	if err != nil {
		t.Fatal(err)
	}
	if linked.Version != 2 || linked.PurchaseOrderID != "po-first" || linked.Supplier != created.Supplier || linked.DocumentDate != created.DocumentDate ||
		linked.SupplierDocumentNumber != created.SupplierDocumentNumber || linked.Project != created.Project || linked.Reference != created.Reference ||
		linked.Remarks != created.Remarks || linked.InternalNotes != created.InternalNotes || linked.WithholdingRate != created.WithholdingRate || len(linked.Lines) != len(created.Lines) {
		t.Fatalf("dedicated link changed another field: before=%+v after=%+v", created, linked)
	}
	event := store.events[len(store.events)-1]
	if event.Action != "expense.link_purchase" || event.Before.PurchaseOrderID != "" || event.After.PurchaseOrderID != "po-first" || event.RequestID != "link-key" {
		t.Fatalf("link audit = %+v", event)
	}
	relinked, err := service.LinkPurchase(context.Background(), actor, created.ID, linked.Version, "po-second", "relink-key")
	if err != nil || relinked.PurchaseOrderID != "po-second" {
		t.Fatalf("relink = %+v, %v", relinked, err)
	}
	unlinked, err := service.LinkPurchase(context.Background(), actor, created.ID, relinked.Version, "", "unlink-key")
	if err != nil || unlinked.PurchaseOrderID != "" {
		t.Fatalf("unlink = %+v, %v", unlinked, err)
	}
	if _, err := service.LinkPurchase(context.Background(), actor, created.ID, unlinked.Version, "po-first", "link-key"); !errors.Is(err, accounting.ErrIdempotencyConflict) {
		t.Fatalf("changed link key = %v", err)
	}
}

func TestLinkPurchaseRejectedReturnsToDraftAndReplaysBeforeLookup(t *testing.T) {
	store := newFakeStore()
	order := purchase.Order{ID: "po", CompanyID: "co", Status: purchase.StatusIssued, Supplier: testDraft().Supplier}
	purchases := &fakeExpensePurchases{orders: map[string]purchase.Order{"co/po": order}}
	service := linkedExpenseService(store, purchases)
	actor := party.Actor{UserID: "prep", CompanyID: "co", Role: party.RolePreparer}
	approver := party.Actor{UserID: "appr", CompanyID: "co", Role: party.RoleApprover}
	created, err := service.Create(context.Background(), actor, testDraft(), "")
	if err != nil {
		t.Fatal(err)
	}
	created, err = service.Submit(context.Background(), actor, created.ID, created.Version, "")
	if err != nil {
		t.Fatal(err)
	}
	rejected, err := service.Reject(context.Background(), approver, created.ID, created.Version, "Correct", "")
	if err != nil {
		t.Fatal(err)
	}
	linked, err := service.LinkPurchase(context.Background(), actor, rejected.ID, rejected.Version, "po", "rejected-link")
	if err != nil || linked.Status != expense.StatusDraft || linked.PurchaseOrderID != "po" {
		t.Fatalf("rejected link = %+v, %v", linked, err)
	}
	delete(purchases.orders, "co/po")
	replayed, err := service.LinkPurchase(context.Background(), actor, rejected.ID, rejected.Version, "po", "rejected-link")
	if err != nil || replayed.Version != linked.Version || replayed.PurchaseOrderID != "po" || purchases.calls != 1 {
		t.Fatalf("replay = %+v, %v", replayed, err)
	}
}

func TestLinkPurchaseRejectsUnauthorizedStaleAndUnavailableValidation(t *testing.T) {
	actor := party.Actor{UserID: "prep", CompanyID: "co", Role: party.RolePreparer}
	store := newFakeStore()
	purchases := &fakeExpensePurchases{orders: map[string]purchase.Order{
		"co/po": {ID: "po", CompanyID: "co", Status: purchase.StatusIssued, Supplier: testDraft().Supplier},
	}}
	service := linkedExpenseService(store, purchases)
	created, err := service.Create(context.Background(), actor, testDraft(), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.LinkPurchase(context.Background(), party.Actor{CompanyID: "co", Role: party.RoleApprover}, created.ID, 1, "po", ""); !errors.Is(err, expense.ErrPermission) {
		t.Fatalf("role = %v", err)
	}
	if _, err := service.LinkPurchase(context.Background(), actor, created.ID, 0, "po", ""); !errors.Is(err, expense.ErrStaleVersion) {
		t.Fatalf("stale = %v", err)
	}
	if _, err := accounting.NewExpenses(store, fixedClock{time.Now()}, &sequenceIDs{}).LinkPurchase(context.Background(), actor, created.ID, 1, "po", ""); err == nil {
		t.Fatal("missing purchase port accepted link")
	} else {
		assertPurchaseOrderValidation(t, err)
	}
	if loaded, err := store.Expense(context.Background(), actor.CompanyID, created.ID); err != nil || loaded.Version != 1 || loaded.PurchaseOrderID != "" {
		t.Fatalf("failed links changed expense = %+v, %v", loaded, err)
	}
}

func assertPurchaseOrderValidation(t *testing.T, err error) {
	t.Helper()
	var validation *expense.ValidationError
	if !errors.As(err, &validation) || validation.Field != "purchase_order_id" || validation.Line != -1 {
		t.Fatalf("purchase link error = %v", err)
	}
}
