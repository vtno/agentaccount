package sqlite

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/expense"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/tax"
)

var (
	testPreparer = party.Actor{UserID: "prep", CompanyID: "company-a", Role: party.RolePreparer}
	testApprover = party.Actor{UserID: "appr", CompanyID: "company-a", Role: party.RoleApprover}
	testTime     = time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := store.CreateCompanyProfile(context.Background(), companyProfileFixture("company-a")); err != nil {
		t.Fatal(err)
	}
	return store
}

func companyProfileFixture(companyID string) party.CompanyProfile {
	return party.CompanyProfile{
		CompanyID: companyID, LegalName: "Fictional Buyer Co.", Address: "123 Fictional Road", TaxID: "0105551111111", Branch: "00000",
		OutputLanguage: "en", IncludeSignature: true, IncludeStamp: true,
	}
}

func sqliteDraft() expense.Draft {
	quantity, _ := money.ParseDecimal("1.5")
	one, _ := money.ParseDecimal("1")
	return expense.Draft{
		Supplier:     party.SupplierSnapshot{SupplierID: "sup-thai", LegalName: "บริษัท สมมุติ จำกัด", TaxID: "0105551111111", Branch: "สำนักงานใหญ่"},
		DocumentDate: time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC), SupplierDocumentNumber: "ใบกำกับ-A-001",
		Project: "Project Lime", Reference: "REF-001", Remarks: "Fictional fixture", InternalNotes: "Internal only", WithholdingRate: tax.MustRate("3"),
		Lines: []expense.Line{
			{Number: 1, Description: "Cloud service", CategoryCode: "SOFTWARE", CategoryName: "Software", Quantity: quantity, Unit: "month", UnitPrice: money.THB(20000), VATTreatment: tax.VATExcluded, VATRate: tax.MustRate("7")},
			{Number: 2, Description: "Office supplies", CategoryCode: "OFFICE", CategoryName: "Office", Quantity: one, Unit: "box", UnitPrice: money.THB(5000), VATTreatment: tax.VATNone, VATRate: tax.MustRate("0"), VATRateSet: true},
		},
	}
}

func makeExpense(t *testing.T, id string, actor party.Actor) expense.Expense {
	t.Helper()
	record, err := expense.New(id, actor, sqliteDraft(), testTime)
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func createRecord(t *testing.T, store *Store, record expense.Expense, key accounting.Idempotency) expense.Expense {
	t.Helper()
	event := accounting.AuditEvent{ID: "audit-" + record.ID + "-" + key.Fingerprint, CompanyID: record.CompanyID, AggregateType: "expense", AggregateID: record.ID, Action: "expense.create", ActorUserID: record.CreatedBy, After: accounting.Material(record), OccurredAt: record.UpdatedAt}
	created, err := store.CreateExpense(context.Background(), record, accounting.RegistryFor(record), event, key)
	if err != nil {
		t.Fatal(err)
	}
	return created
}

func TestRoundTripRegistryAuditAndCompanyIsolation(t *testing.T) {
	store := openTestStore(t)
	record := makeExpense(t, "exp-roundtrip", testPreparer)
	createRecord(t, store, record, accounting.Idempotency{})
	got, err := store.Expense(context.Background(), record.CompanyID, record.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Supplier.LegalName != record.Supplier.LegalName || len(got.Lines) != 2 || got.Lines[0].Quantity.String() != "1.5" {
		t.Fatalf("round trip mismatch: %+v", got)
	}
	totals, err := got.Totals()
	if err != nil || totals.Gross != money.THB(37100) {
		t.Fatalf("totals = %+v, %v", totals, err)
	}
	var revision uint64
	if err := store.db.QueryRow(`SELECT source_revision FROM registry_entries WHERE company_id = ? AND record_id = ?`, record.CompanyID, record.ID).Scan(&revision); err != nil || revision != 1 {
		t.Fatalf("registry revision %d, %v", revision, err)
	}
	events, err := store.AuditEvents(context.Background(), record.CompanyID, record.ID)
	if err != nil || len(events) != 1 || events[0].After.Status != expense.StatusDraft {
		t.Fatalf("events = %+v, %v", events, err)
	}
	if _, err := store.Expense(context.Background(), "company-b", record.ID); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("cross-company get = %v", err)
	}
	otherRecords, err := store.ListExpenses(context.Background(), "company-b", accounting.ExpenseFilter{})
	if err != nil || len(otherRecords.Expenses) != 0 {
		t.Fatalf("cross-company list = %+v, %v", otherRecords, err)
	}
}

func TestOptimisticConcurrencyAndAtomicRollback(t *testing.T) {
	store := openTestStore(t)
	record := makeExpense(t, "exp-concurrent", testPreparer)
	createRecord(t, store, record, accounting.Idempotency{})
	var successes atomic.Int64
	var wait sync.WaitGroup
	for i := range 8 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			changed := record.Clone()
			changed.Remarks = fmt.Sprintf("writer-%d", i)
			changed.Version = 2
			event := accounting.AuditEvent{ID: fmt.Sprintf("audit-concurrent-%d", i), CompanyID: record.CompanyID, AggregateType: "expense", AggregateID: record.ID, Action: "expense.update", Before: accounting.Material(record), After: accounting.Material(changed), OccurredAt: testTime}
			_, err := store.UpdateExpense(context.Background(), changed, 1, accounting.RegistryFor(changed), event, accounting.Idempotency{})
			if err == nil {
				successes.Add(1)
			} else if !errors.Is(err, accounting.ErrConflict) {
				t.Errorf("update error = %v", err)
			}
		}()
	}
	wait.Wait()
	if successes.Load() != 1 {
		t.Fatalf("successful concurrent updates = %d, want 1", successes.Load())
	}
	var auditCount int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM audit_events WHERE aggregate_id = ?`, record.ID).Scan(&auditCount); err != nil || auditCount != 2 {
		t.Fatalf("audit count = %d, %v", auditCount, err)
	}

	rollback := makeExpense(t, "exp-rollback", testPreparer)
	badEntry := accounting.RegistryFor(rollback)
	badEntry.CompanyID = "other-company"
	event := accounting.AuditEvent{ID: "audit-rollback", CompanyID: rollback.CompanyID, AggregateType: "expense", AggregateID: rollback.ID, Action: "expense.create", After: accounting.Material(rollback), OccurredAt: testTime}
	if _, err := store.CreateExpense(context.Background(), rollback, badEntry, event, accounting.Idempotency{}); err == nil {
		t.Fatal("invalid registry unexpectedly committed")
	}
	if _, err := store.Expense(context.Background(), rollback.CompanyID, rollback.ID); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatal("source record committed without registry")
	}
}

func TestIdempotencyAndApprovedTotals(t *testing.T) {
	store := openTestStore(t)
	record := makeExpense(t, "exp-idem-original", testPreparer)
	key := accounting.Idempotency{Key: "create-key", Fingerprint: "same-request"}
	createRecord(t, store, record, key)
	replay := makeExpense(t, "exp-idem-different-id", testPreparer)
	got, err := store.CreateExpense(context.Background(), replay, accounting.RegistryFor(replay), accounting.AuditEvent{}, key)
	if err != nil || got.ID != record.ID {
		t.Fatalf("idempotent replay = %+v, %v", got, err)
	}
	if _, _, err := store.FindIdempotent(context.Background(), record.CompanyID, accounting.Idempotency{Key: key.Key, Fingerprint: "different"}); !errors.Is(err, accounting.ErrIdempotencyConflict) {
		t.Fatalf("different payload error = %v", err)
	}

	if err := got.Submit(testPreparer, 1, testTime); err != nil {
		t.Fatal(err)
	}
	updateWithEvent(t, store, got)
	if err := got.Approve(testApprover, 2, testTime); err != nil {
		t.Fatal(err)
	}
	updateWithEvent(t, store, got)
	for i, status := range []expense.Status{expense.StatusDraft, expense.StatusSubmitted, expense.StatusRejected} {
		item := makeExpense(t, fmt.Sprintf("exp-excluded-%d", i), testPreparer)
		item.Status = status
		createRecord(t, store, item, accounting.Idempotency{})
	}
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	report, err := store.ApprovedTotal(context.Background(), record.CompanyID, accounting.ExpenseFilter{From: &from, To: &to})
	if err != nil || report.Count != 1 || report.Totals.Gross != money.THB(37100) {
		t.Fatalf("approved report = %+v, %v", report, err)
	}
	outside := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	report, err = store.ApprovedTotal(context.Background(), record.CompanyID, accounting.ExpenseFilter{From: &outside, To: &outside})
	if err != nil || report.Count != 0 || report.Totals.Gross != 0 {
		t.Fatalf("filtered report = %+v, %v", report, err)
	}
}

func TestUnchangedLegacyExpenseCreateAndUpdateReplay(t *testing.T) {
	store := openTestStore(t)
	service := accounting.NewExpenses(store, purchaseClock{now: testTime}, &prefixedPurchaseIDs{prefix: "legacy-expense"})
	input := sqliteDraft()
	created, err := service.Create(context.Background(), testPreparer, input, "legacy-create")
	if err != nil {
		t.Fatal(err)
	}
	clearExpenseResponseSnapshot(t, store, created.ID, "legacy-create")
	replayed, err := service.Create(context.Background(), testPreparer, input, "legacy-create")
	if err != nil || replayed.ID != created.ID || replayed.Version != created.Version {
		t.Fatalf("unchanged legacy create replay = %+v, %v", replayed, err)
	}

	input.Remarks = "Legacy update"
	updated, err := service.Update(context.Background(), testPreparer, created.ID, created.Version, input, "legacy-update")
	if err != nil {
		t.Fatal(err)
	}
	clearExpenseResponseSnapshot(t, store, created.ID, "legacy-update")
	replayed, err = service.Update(context.Background(), testPreparer, created.ID, created.Version, input, "legacy-update")
	if err != nil || replayed.ID != updated.ID || replayed.Version != updated.Version || replayed.Remarks != updated.Remarks {
		t.Fatalf("unchanged legacy update replay = %+v, %v", replayed, err)
	}
	var auditCount int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM audit_events WHERE company_id = ? AND aggregate_id = ?`, created.CompanyID, created.ID).Scan(&auditCount); err != nil || auditCount != 2 {
		t.Fatalf("legacy replay audit count = %d, %v", auditCount, err)
	}
}

func TestLegacyExpenseReplayRequiresMatchingOriginalAudit(t *testing.T) {
	for _, test := range []struct {
		name        string
		damageAudit string
	}{
		{name: "missing", damageAudit: `DELETE FROM audit_events WHERE company_id = ? AND aggregate_id = ? AND request_id = ?`},
		{name: "version mismatch", damageAudit: `UPDATE audit_events SET after_version = after_version + 1 WHERE company_id = ? AND aggregate_id = ? AND request_id = ?`},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := openTestStore(t)
			service := accounting.NewExpenses(store, purchaseClock{now: testTime}, &prefixedPurchaseIDs{prefix: "legacy-audit"})
			created, err := service.Create(context.Background(), testPreparer, sqliteDraft(), "legacy-audit-key")
			if err != nil {
				t.Fatal(err)
			}
			clearExpenseResponseSnapshot(t, store, created.ID, "legacy-audit-key")
			if _, err := store.db.Exec(test.damageAudit, created.CompanyID, created.ID, "legacy-audit-key"); err != nil {
				t.Fatal(err)
			}
			if _, err := service.Create(context.Background(), testPreparer, sqliteDraft(), "legacy-audit-key"); !errors.Is(err, accounting.ErrIdempotencyConflict) {
				t.Fatalf("legacy replay with %s audit = %v", test.name, err)
			}
		})
	}
}

func clearExpenseResponseSnapshot(t *testing.T, store *Store, expenseID, key string) {
	t.Helper()
	if _, err := store.db.Exec(`UPDATE idempotency_keys SET response_json = '' WHERE company_id = ? AND record_id = ? AND key = ?`, testPreparer.CompanyID, expenseID, key); err != nil {
		t.Fatal(err)
	}
}

func updateWithEvent(t *testing.T, store *Store, record expense.Expense) {
	t.Helper()
	before := record.Clone()
	before.Version--
	event := accounting.AuditEvent{ID: fmt.Sprintf("audit-%s-v%d", record.ID, record.Version), CompanyID: record.CompanyID, AggregateType: "expense", AggregateID: record.ID, Action: "expense.transition", Before: accounting.Material(before), After: accounting.Material(record), OccurredAt: record.UpdatedAt}
	if _, err := store.UpdateExpense(context.Background(), record, before.Version, accounting.RegistryFor(record), event, accounting.Idempotency{}); err != nil {
		t.Fatal(err)
	}
}
