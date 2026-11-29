package sqlite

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

var expenseLinkPurchaseIDs = &prefixedPurchaseIDs{prefix: "linked-po"}

type expenseLinkClock struct{ now time.Time }

func (c *expenseLinkClock) Now() time.Time { return c.now }

func expenseServiceWithPurchase(store *Store) *accounting.Expenses {
	return accounting.NewExpensesWithPurchase(store, store, purchaseClock{now: testTime}, &prefixedPurchaseIDs{prefix: "linked-expense"})
}

func createLinkedPurchase(t *testing.T, store *Store, actor party.Actor, status purchase.Status) purchase.Order {
	t.Helper()
	service := accounting.NewPurchases(store, purchaseClock{now: testTime}, expenseLinkPurchaseIDs)
	created, err := service.Create(context.Background(), actor, purchaseDraftFixture(), "")
	if err != nil {
		t.Fatal(err)
	}
	issued, err := service.Issue(context.Background(), actor, created.ID, created.Version, "PO-"+created.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	approver := party.Actor{UserID: "approver-" + actor.CompanyID, CompanyID: actor.CompanyID, Role: party.RoleApprover}
	switch status {
	case purchase.StatusIssued:
		return issued
	case purchase.StatusClosed:
		closed, err := service.Close(context.Background(), approver, issued.ID, issued.Version, "Complete", "")
		if err != nil {
			t.Fatal(err)
		}
		return closed
	case purchase.StatusVoid:
		voided, err := service.Void(context.Background(), approver, issued.ID, issued.Version, "Cancelled", "")
		if err != nil {
			t.Fatal(err)
		}
		return voided
	default:
		return created
	}
}

func TestExpensePurchaseLinkLifecycleAndOriginalReplay(t *testing.T) {
	store := openTestStore(t)
	firstPO := createLinkedPurchase(t, store, testPreparer, purchase.StatusIssued)
	secondPO := createLinkedPurchase(t, store, testPreparer, purchase.StatusIssued)
	service := expenseServiceWithPurchase(store)
	input := sqliteDraft()
	input.Supplier = party.SupplierSnapshot{}
	input.PurchaseOrderID = firstPO.ID
	created, err := service.Create(context.Background(), testPreparer, input, "linked-create")
	if err != nil {
		t.Fatal(err)
	}
	if created.PurchaseOrderID != firstPO.ID || created.Supplier != firstPO.Supplier {
		t.Fatalf("created linked expense = %+v", created)
	}
	loaded, err := store.Expense(context.Background(), created.CompanyID, created.ID)
	if err != nil || loaded.PurchaseOrderID != firstPO.ID {
		t.Fatalf("loaded linked expense = %+v, %v", loaded, err)
	}
	var relationType, createdBy string
	if err := store.db.QueryRow(`SELECT relation_type, created_by FROM expense_purchase_links WHERE company_id = ? AND expense_id = ?`, created.CompanyID, created.ID).Scan(&relationType, &createdBy); err != nil || relationType != "fulfills" || createdBy != testPreparer.UserID {
		t.Fatalf("link metadata = %q/%q, %v", relationType, createdBy, err)
	}

	relink := sqliteDraft()
	relink.Supplier = created.Supplier
	relink.PurchaseOrderID = secondPO.ID
	updated, err := service.Update(context.Background(), testPreparer, created.ID, created.Version, relink, "linked-relink")
	if err != nil || updated.PurchaseOrderID != secondPO.ID || updated.Version != 2 {
		t.Fatalf("relinked expense = %+v, %v", updated, err)
	}
	replayed, err := service.Create(context.Background(), testPreparer, input, "linked-create")
	if err != nil || replayed.Version != 1 || replayed.PurchaseOrderID != firstPO.ID {
		t.Fatalf("original create replay = %+v, %v", replayed, err)
	}
	if _, err := store.db.Exec(`UPDATE idempotency_keys SET response_json = '' WHERE company_id = ? AND key = ?`, created.CompanyID, "linked-create"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Create(context.Background(), testPreparer, input, "linked-create"); !errors.Is(err, accounting.ErrIdempotencyConflict) {
		t.Fatalf("legacy replay after relink = %v", err)
	}
	changed := input
	changed.PurchaseOrderID = secondPO.ID
	if _, err := service.Create(context.Background(), testPreparer, changed, "linked-create"); !errors.Is(err, accounting.ErrIdempotencyConflict) {
		t.Fatalf("changed create key = %v", err)
	}

	unlink := relink
	unlink.PurchaseOrderID = ""
	unlinked, err := service.Update(context.Background(), testPreparer, created.ID, updated.Version, unlink, "linked-unlink")
	if err != nil || unlinked.PurchaseOrderID != "" {
		t.Fatalf("unlinked expense = %+v, %v", unlinked, err)
	}
	var linkCount int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM expense_purchase_links WHERE company_id = ? AND expense_id = ?`, created.CompanyID, created.ID).Scan(&linkCount); err != nil || linkCount != 0 {
		t.Fatalf("remaining links = %d, %v", linkCount, err)
	}
	events, err := service.Audit(context.Background(), testPreparer, created.ID)
	if err != nil || len(events) != 3 || events[0].After.PurchaseOrderID != firstPO.ID || events[1].Before.PurchaseOrderID != firstPO.ID || events[1].After.PurchaseOrderID != secondPO.ID || events[2].After.PurchaseOrderID != "" {
		t.Fatalf("reconstructed audit = %+v, %v", events, err)
	}
}

func TestExpensePurchaseLinkRejectedEditAndMultipleBills(t *testing.T) {
	store := openTestStore(t)
	order := createLinkedPurchase(t, store, testPreparer, purchase.StatusClosed)
	service := expenseServiceWithPurchase(store)
	input := sqliteDraft()
	input.Supplier = order.Supplier
	input.PurchaseOrderID = order.ID
	first, err := service.Create(context.Background(), testPreparer, input, "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Create(context.Background(), testPreparer, input, "")
	if err != nil || second.ID == first.ID {
		t.Fatalf("second bill = %+v, %v", second, err)
	}
	first, err = service.Submit(context.Background(), testPreparer, first.ID, first.Version, "")
	if err != nil {
		t.Fatal(err)
	}
	first, err = service.Reject(context.Background(), testApprover, first.ID, first.Version, "Correct supplier bill", "")
	if err != nil {
		t.Fatal(err)
	}
	edited, err := service.Update(context.Background(), testPreparer, first.ID, first.Version, input, "")
	if err != nil || edited.Status != expense.StatusDraft || edited.PurchaseOrderID != order.ID {
		t.Fatalf("rejected edit = %+v, %v", edited, err)
	}
}

func TestExpensePurchaseLinkRejectsInvalidPurchaseRelationships(t *testing.T) {
	for _, status := range []purchase.Status{purchase.StatusDraft, purchase.StatusVoid} {
		t.Run(string(status), func(t *testing.T) {
			store := openTestStore(t)
			order := createLinkedPurchase(t, store, testPreparer, status)
			input := sqliteDraft()
			input.PurchaseOrderID = order.ID
			_, err := expenseServiceWithPurchase(store).Create(context.Background(), testPreparer, input, "")
			assertSQLitePurchaseLinkValidation(t, err)
		})
	}
	t.Run("supplier", func(t *testing.T) {
		store := openTestStore(t)
		order := createLinkedPurchase(t, store, testPreparer, purchase.StatusIssued)
		input := sqliteDraft()
		input.PurchaseOrderID = order.ID
		_, err := expenseServiceWithPurchase(store).Create(context.Background(), testPreparer, input, "")
		assertSQLitePurchaseLinkValidation(t, err)
	})
	t.Run("cross company", func(t *testing.T) {
		store := openTestStore(t)
		other := testPreparer
		other.CompanyID = "company-b"
		if err := store.CreateCompanyProfile(context.Background(), companyProfileFixture(other.CompanyID)); err != nil {
			t.Fatal(err)
		}
		order := createLinkedPurchase(t, store, other, purchase.StatusIssued)
		input := sqliteDraft()
		input.Supplier = order.Supplier
		input.PurchaseOrderID = order.ID
		_, err := expenseServiceWithPurchase(store).Create(context.Background(), testPreparer, input, "")
		assertSQLitePurchaseLinkValidation(t, err)
	})
}

func TestExpensePurchaseLinkMigrationForeignKeysAndRollback(t *testing.T) {
	store := openTestStore(t)
	other := testPreparer
	other.CompanyID = "company-b"
	if err := store.CreateCompanyProfile(context.Background(), companyProfileFixture(other.CompanyID)); err != nil {
		t.Fatal(err)
	}
	order := createLinkedPurchase(t, store, other, purchase.StatusIssued)
	record := makeExpense(t, "exp-cross-company-link", testPreparer)
	createRecord(t, store, record, accounting.Idempotency{})
	if _, err := store.db.Exec(`INSERT INTO expense_purchase_links (company_id, expense_id, purchase_order_id, relation_type, created_by, created_at)
		VALUES (?, ?, ?, 'fulfills', ?, ?)`, record.CompanyID, record.ID, order.ID, record.CreatedBy, timeString(record.CreatedAt)); err == nil {
		t.Fatal("cross-company composite foreign key unexpectedly succeeded")
	}

	validOrder := createLinkedPurchase(t, store, testPreparer, purchase.StatusIssued)
	rollback := makeExpense(t, "exp-link-rollback", testPreparer)
	rollback.PurchaseOrderID = validOrder.ID
	rollback.Supplier = validOrder.Supplier
	badEntry := accounting.RegistryFor(rollback)
	badEntry.CompanyID = "other-company"
	event := accounting.AuditEvent{ID: "audit-link-rollback", CompanyID: rollback.CompanyID, AggregateType: "expense", AggregateID: rollback.ID, Action: "expense.create", ActorUserID: rollback.CreatedBy, After: accounting.Material(rollback), OccurredAt: rollback.UpdatedAt}
	if _, err := store.CreateExpense(context.Background(), rollback, badEntry, event, accounting.Idempotency{}); err == nil {
		t.Fatal("invalid registry unexpectedly committed")
	}
	var sources, links, audits int
	if err := store.db.QueryRow(`SELECT (SELECT COUNT(*) FROM expenses WHERE id = ?), (SELECT COUNT(*) FROM expense_purchase_links WHERE expense_id = ?), (SELECT COUNT(*) FROM audit_events WHERE aggregate_id = ?)`, rollback.ID, rollback.ID, rollback.ID).Scan(&sources, &links, &audits); err != nil || sources != 0 || links != 0 || audits != 0 {
		t.Fatalf("rollback rows = %d/%d/%d, %v", sources, links, audits, err)
	}
}

func TestExpensePurchaseLinkRechecksPurchaseInsideCreateTransaction(t *testing.T) {
	store := openTestStore(t)
	order := createLinkedPurchase(t, store, testPreparer, purchase.StatusIssued)
	input := sqliteDraft()
	input.Supplier = order.Supplier
	input.PurchaseOrderID = order.ID
	record, err := expense.New("exp-void-race", testPreparer, input, testTime)
	if err != nil {
		t.Fatal(err)
	}
	purchases := accounting.NewPurchases(store, purchaseClock{now: testTime}, &prefixedPurchaseIDs{prefix: "void-race"})
	if _, err := purchases.Void(context.Background(), testApprover, order.ID, order.Version, "Concurrent cancellation", ""); err != nil {
		t.Fatal(err)
	}
	event := accounting.AuditEvent{ID: "audit-void-race", CompanyID: record.CompanyID, AggregateType: "expense", AggregateID: record.ID, Action: "expense.create", ActorUserID: record.CreatedBy, After: accounting.Material(record), OccurredAt: record.UpdatedAt}
	_, err = store.CreateExpense(context.Background(), record, accounting.RegistryFor(record), event, accounting.Idempotency{})
	assertSQLitePurchaseLinkValidation(t, err)
	if _, err := store.Expense(context.Background(), record.CompanyID, record.ID); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("void-linked source committed: %v", err)
	}
}

func TestApprovedExpenseTotalExcludesLinkedPurchaseOrder(t *testing.T) {
	store := openTestStore(t)
	order := createLinkedPurchase(t, store, testPreparer, purchase.StatusIssued)
	service := expenseServiceWithPurchase(store)
	input := sqliteDraft()
	input.Supplier = order.Supplier
	input.PurchaseOrderID = order.ID
	created, err := service.Create(context.Background(), testPreparer, input, "")
	if err != nil {
		t.Fatal(err)
	}
	created, err = service.Submit(context.Background(), testPreparer, created.ID, created.Version, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Approve(context.Background(), testApprover, created.ID, created.Version, ""); err != nil {
		t.Fatal(err)
	}
	report, err := service.ApprovedTotal(context.Background(), testApprover, accounting.ExpenseFilter{})
	if err != nil {
		t.Fatal(err)
	}
	want, _ := created.Totals()
	if report.Count != 1 || report.Totals.Gross != want.Gross {
		t.Fatalf("approved total = %+v, want one bill gross %s; PO %s", report, want.Gross, order.TotalSnapshot.Gross)
	}
}

func assertSQLitePurchaseLinkValidation(t *testing.T, err error) {
	t.Helper()
	var validation *expense.ValidationError
	if !errors.As(err, &validation) || validation.Field != "purchase_order_id" {
		t.Fatalf("purchase link error = %v", err)
	}
}

func TestExpensePurchaseLinkDirectUpdateValidatesAndDeletes(t *testing.T) {
	store := openTestStore(t)
	order := createLinkedPurchase(t, store, testPreparer, purchase.StatusIssued)
	record := makeExpense(t, "exp-direct-update", testPreparer)
	record.PurchaseOrderID = order.ID
	record.Supplier = order.Supplier
	createRecord(t, store, record, accounting.Idempotency{})
	updated := record.Clone()
	updated.Version++
	updated.Supplier.SupplierID = "mismatch"
	event := accounting.AuditEvent{ID: "audit-direct-mismatch", CompanyID: updated.CompanyID, AggregateType: "expense", AggregateID: updated.ID, Action: "expense.update", Before: accounting.Material(record), After: accounting.Material(updated), OccurredAt: testTime}
	if _, err := store.UpdateExpense(context.Background(), updated, record.Version, accounting.RegistryFor(updated), event, accounting.Idempotency{}); err == nil {
		t.Fatal("supplier mismatch bypassed direct persistence")
	}
	loaded, err := store.Expense(context.Background(), record.CompanyID, record.ID)
	if err != nil || loaded.Version != record.Version || loaded.PurchaseOrderID != order.ID {
		t.Fatalf("failed update changed record = %+v, %v", loaded, err)
	}
	unlinked := record.Clone()
	unlinked.Version++
	unlinked.PurchaseOrderID = ""
	event.ID = "audit-direct-unlink"
	event.After = accounting.Material(unlinked)
	if _, err := store.UpdateExpense(context.Background(), unlinked, record.Version, accounting.RegistryFor(unlinked), event, accounting.Idempotency{}); err != nil {
		t.Fatal(err)
	}
	loaded, err = store.Expense(context.Background(), record.CompanyID, record.ID)
	if err != nil || loaded.PurchaseOrderID != "" {
		t.Fatalf("direct unlink = %+v, %v", loaded, err)
	}
}

func TestExpensePurchaseLinkCreationMetadata(t *testing.T) {
	store := openTestStore(t)
	firstPO := createLinkedPurchase(t, store, testPreparer, purchase.StatusIssued)
	secondPO := createLinkedPurchase(t, store, testPreparer, purchase.StatusIssued)
	clock := &expenseLinkClock{now: testTime}
	service := accounting.NewExpensesWithPurchase(store, store, clock, &prefixedPurchaseIDs{prefix: "metadata-expense"})
	input := sqliteDraft()
	input.Supplier = firstPO.Supplier
	input.PurchaseOrderID = firstPO.ID
	created, err := service.Create(context.Background(), testPreparer, input, "")
	if err != nil {
		t.Fatal(err)
	}
	assertExpenseLinkMetadata(t, store, created.ID, testPreparer.UserID, testTime)

	clock.now = testTime.Add(time.Hour)
	input.Remarks = "Unrelated edit"
	created, err = service.Update(context.Background(), testPreparer, created.ID, created.Version, input, "")
	if err != nil {
		t.Fatal(err)
	}
	assertExpenseLinkMetadata(t, store, created.ID, testPreparer.UserID, testTime)

	clock.now = testTime.Add(2 * time.Hour)
	created, err = service.Submit(context.Background(), testPreparer, created.ID, created.Version, "")
	if err != nil {
		t.Fatal(err)
	}
	clock.now = testTime.Add(3 * time.Hour)
	created, err = service.Reject(context.Background(), testApprover, created.ID, created.Version, "Correct relationship", "")
	if err != nil {
		t.Fatal(err)
	}
	assertExpenseLinkMetadata(t, store, created.ID, testPreparer.UserID, testTime)

	relinkActor := party.Actor{UserID: "link-editor", CompanyID: testPreparer.CompanyID, Role: party.RolePreparer}
	clock.now = testTime.Add(4 * time.Hour)
	input.PurchaseOrderID = secondPO.ID
	created, err = service.Update(context.Background(), relinkActor, created.ID, created.Version, input, "")
	if err != nil {
		t.Fatal(err)
	}
	assertExpenseLinkMetadata(t, store, created.ID, relinkActor.UserID, clock.now)

	clock.now = testTime.Add(5 * time.Hour)
	created, err = service.Submit(context.Background(), relinkActor, created.ID, created.Version, "")
	if err != nil {
		t.Fatal(err)
	}
	clock.now = testTime.Add(6 * time.Hour)
	if _, err := service.Approve(context.Background(), testApprover, created.ID, created.Version, ""); err != nil {
		t.Fatal(err)
	}
	assertExpenseLinkMetadata(t, store, created.ID, relinkActor.UserID, testTime.Add(4*time.Hour))
}

func assertExpenseLinkMetadata(t *testing.T, store *Store, expenseID, wantBy string, wantAt time.Time) {
	t.Helper()
	var createdBy, createdAt string
	if err := store.db.QueryRow(`SELECT created_by, created_at FROM expense_purchase_links WHERE company_id = ? AND expense_id = ?`, testPreparer.CompanyID, expenseID).Scan(&createdBy, &createdAt); err != nil {
		t.Fatal(err)
	}
	if createdBy != wantBy || createdAt != timeString(wantAt) {
		t.Fatalf("link metadata = %q/%q, want %q/%q", createdBy, createdAt, wantBy, timeString(wantAt))
	}
}
