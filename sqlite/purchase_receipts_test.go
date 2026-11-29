package sqlite

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"agentaccount/accounting"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/purchase"
)

func issuePurchaseForReceipt(t *testing.T, service *accounting.Purchases, key string) purchase.Order {
	t.Helper()
	created, err := service.Create(context.Background(), testPreparer, purchaseDraftFixture(), key+"-create")
	if err != nil {
		t.Fatal(err)
	}
	issued, err := service.Issue(context.Background(), testPreparer, created.ID, 1, "", "", key+"-issue")
	if err != nil {
		t.Fatal(err)
	}
	return issued
}

func receiptDecimal(t *testing.T, value string) money.Decimal {
	t.Helper()
	quantity, err := money.ParseDecimal(value)
	if err != nil {
		t.Fatal(err)
	}
	return quantity
}

func receiptInput(t *testing.T, id, quantity string) purchase.ReceiptInput {
	t.Helper()
	return purchase.ReceiptInput{
		ID: id, ReceiptDate: testTime, Warehouse: "Bangkok", Note: "Fictional delivery",
		Lines: []purchase.GoodsReceiptLine{{LineNumber: 1, Quantity: receiptDecimal(t, quantity), Warehouse: "A-01"}},
	}
}

func TestPurchaseReceivePartialHistoryOriginalReplayAndMaterialAudit(t *testing.T) {
	store := openTestStore(t)
	service := accounting.NewPurchases(store, purchaseClock{now: testTime}, &purchaseIDs{})
	actor := testPreparer
	actor.AgentID = "agent-receiving"
	created, err := service.Create(context.Background(), actor, purchaseDraftFixture(), "receive-create")
	if err != nil {
		t.Fatal(err)
	}
	issued, err := service.Issue(context.Background(), actor, created.ID, 1, "", "", "receive-issue")
	if err != nil {
		t.Fatal(err)
	}
	firstInput := receiptInput(t, "gr-001", "0.75")
	firstInput.Lines = append(firstInput.Lines, purchase.GoodsReceiptLine{LineNumber: 2, Quantity: receiptDecimal(t, "0.25"), Warehouse: "B-02"})
	first, err := service.Receive(context.Background(), actor, issued.ID, 2, firstInput, "receive-first")
	if err != nil {
		t.Fatal(err)
	}
	if first.Receipt.ID != "gr-001" || first.Receipt.CompanyID != issued.CompanyID || first.Receipt.PurchaseOrderID != issued.ID ||
		first.Receipt.Version != 1 || first.Receipt.Status != purchase.ReceiptStatusReceived || first.Receipt.Supplier != issued.Supplier ||
		first.Receipt.CreatedBy != actor.UserID || first.Order.Version != 3 || len(first.Order.Receipts) != 1 {
		t.Fatalf("first receiving result = %+v", first)
	}
	persisted, err := service.Get(context.Background(), actor, issued.ID)
	if err != nil || !samePurchaseJSON(persisted, first.Order) {
		t.Fatalf("persisted first receipt = %+v, %v, want %+v", persisted, err, first.Order)
	}
	var orderRevision, receiptRevision uint64
	var receiptStatus, receiptOccurredOn string
	if err := store.db.QueryRow(`SELECT source_revision FROM registry_entries WHERE company_id = ? AND record_type = 'purchase_order' AND record_id = ?`, issued.CompanyID, issued.ID).Scan(&orderRevision); err != nil || orderRevision != 3 {
		t.Fatalf("order registry revision = %d, %v", orderRevision, err)
	}
	if err := store.db.QueryRow(`SELECT source_revision, status, occurred_on FROM registry_entries
		WHERE company_id = ? AND record_type = 'goods_receipt' AND record_id = ?`, issued.CompanyID, first.Receipt.ID).Scan(&receiptRevision, &receiptStatus, &receiptOccurredOn); err != nil {
		t.Fatal(err)
	}
	if receiptRevision != 1 || receiptStatus != "received" || receiptOccurredOn != "2026-11-15" {
		t.Fatalf("receipt registry = %d/%s/%s", receiptRevision, receiptStatus, receiptOccurredOn)
	}
	events, err := store.AuditEvents(context.Background(), issued.CompanyID, issued.ID)
	if err != nil || len(events) != 3 {
		t.Fatalf("receiving audit count = %d, %v", len(events), err)
	}
	event := events[2]
	if event.Action != "purchase.receive" || event.ActorUserID != actor.UserID || event.AgentID != actor.AgentID || event.RequestID != "receive-first" ||
		event.Before.Version != 2 || event.After.Version != 3 || len(event.Before.Receipts) != 0 || len(event.After.Receipts) != 1 {
		t.Fatalf("receiving audit metadata = %+v", event)
	}
	material := event.After.Receipts[0]
	if material.ID != first.Receipt.ID || material.PurchaseOrderID != issued.ID || material.ReceiptDate != "2026-11-15" ||
		material.Warehouse != "Bangkok" || material.Note != firstInput.Note ||
		material.CreatedBy != actor.UserID || material.CreatedAt != "2026-11-15T12:00:00Z" || len(material.Lines) != 2 ||
		material.Lines[0].Quantity != "0.75" || material.Lines[0].Warehouse != "A-01" || material.Lines[1].Quantity != "0.25" {
		t.Fatalf("receipt audit material = %+v", material)
	}
	var beforeJSON, afterJSON string
	if err := store.db.QueryRow(`SELECT before_json, after_json FROM audit_events
		WHERE company_id = ? AND aggregate_id = ? AND action = 'purchase.receive' AND request_id = 'receive-first'`,
		issued.CompanyID, issued.ID).Scan(&beforeJSON, &afterJSON); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(beforeJSON, issued.Supplier.Address) || strings.Contains(afterJSON, issued.Supplier.Address) {
		t.Fatal("receiving audit leaked the supplier address")
	}
	beforeAddressFields := strings.Count(beforeJSON, `"address":`)
	afterAddressFields := strings.Count(afterJSON, `"address":`)
	if beforeAddressFields != 1 || afterAddressFields != 1 {
		t.Fatalf("receiving audit address fields = before %d after %d, want only the issuer address", beforeAddressFields, afterAddressFields)
	}
	var snapshotAddress string
	if err := store.db.QueryRow(`SELECT supplier_address FROM goods_receipts WHERE company_id = ? AND id = ?`,
		issued.CompanyID, first.Receipt.ID).Scan(&snapshotAddress); err != nil || snapshotAddress != issued.Supplier.Address {
		t.Fatalf("stored receipt supplier address = %q, %v, want %q", snapshotAddress, err, issued.Supplier.Address)
	}

	second, err := service.Receive(context.Background(), actor, issued.ID, 3, receiptInput(t, "gr-000", "0.25"), "receive-second")
	if err != nil {
		t.Fatal(err)
	}
	remaining, err := second.Order.RemainingQuantities()
	if err != nil {
		t.Fatal(err)
	}
	if remaining[1].String() != "1" || remaining[2].String() != "0.75" {
		t.Fatalf("remaining after partial receipts = %+v", remaining)
	}
	finalInput := purchase.ReceiptInput{ID: "gr-003", ReceiptDate: testTime.AddDate(0, 0, 1), Lines: []purchase.GoodsReceiptLine{
		{LineNumber: 2, Quantity: remaining[2]}, {LineNumber: 1, Quantity: remaining[1]},
	}}
	final, err := service.Receive(context.Background(), actor, issued.ID, 4, finalInput, "receive-final")
	if err != nil {
		t.Fatal(err)
	}
	remaining, err = final.Order.RemainingQuantities()
	if err != nil || remaining[1].Sign() != 0 || remaining[2].Sign() != 0 || final.Order.Version != 5 || len(final.Order.Receipts) != 3 {
		t.Fatalf("exact remaining receiving = %+v, remaining %+v, %v", final.Order, remaining, err)
	}
	reloaded, err := service.Get(context.Background(), actor, issued.ID)
	if err != nil || !samePurchaseJSON(reloaded, final.Order) {
		t.Fatalf("reloaded receipt history = %+v, %v", reloaded, err)
	}
	if reloaded.Issuer != issued.Issuer || reloaded.Supplier != issued.Supplier || !reflect.DeepEqual(reloaded.Lines, issued.Lines) ||
		!reflect.DeepEqual(reloaded.LineTotalSnapshots, issued.LineTotalSnapshots) || reloaded.TotalSnapshot != issued.TotalSnapshot || reloaded.WithholdingRate != issued.WithholdingRate {
		t.Fatal("receiving changed issuer, supplier, line, tax, or total snapshots")
	}

	replayed, err := service.Receive(context.Background(), actor, issued.ID, 2, firstInput, "receive-first")
	if err != nil || !samePurchaseJSON(replayed, first) {
		t.Fatalf("original first replay = %+v, %v, want %+v", replayed, err, first)
	}
	secondReplay, err := service.Receive(context.Background(), actor, issued.ID, 3, receiptInput(t, "gr-000", "0.25"), "receive-second")
	if err != nil || !samePurchaseJSON(secondReplay, second) || secondReplay.Order.Version != 4 || len(secondReplay.Order.Receipts) != 2 {
		t.Fatalf("original second replay = %+v, %v", secondReplay, err)
	}
	conflictingInput := firstInput
	conflictingInput.Note = "Different payload"
	if _, err := service.Receive(context.Background(), actor, issued.ID, 2, conflictingInput, "receive-first"); !errors.Is(err, accounting.ErrIdempotencyConflict) {
		t.Fatalf("changed receiving replay = %v", err)
	}
	if _, err := service.Receive(context.Background(), testApprover, issued.ID, 2, firstInput, "receive-first"); !errors.Is(err, purchase.ErrPermission) {
		t.Fatalf("unauthorized receiving replay = %v", err)
	}
	other := actor
	other.CompanyID = "company-b"
	if _, err := service.Receive(context.Background(), other, issued.ID, 2, firstInput, "receive-first"); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("cross-company receiving replay = %v", err)
	}
	if _, err := service.Receive(context.Background(), actor, issued.ID, 2, receiptInput(t, "gr-stale", "0.1"), "receive-stale"); !errors.Is(err, purchase.ErrStaleVersion) {
		t.Fatalf("stale receiving = %v", err)
	}
	var expenses, payments, allocations int
	if err := store.db.QueryRow(`SELECT (SELECT COUNT(*) FROM expenses), (SELECT COUNT(*) FROM payments), (SELECT COUNT(*) FROM payment_allocations)`).Scan(&expenses, &payments, &allocations); err != nil {
		t.Fatal(err)
	}
	if expenses != 0 || payments != 0 || allocations != 0 {
		t.Fatalf("receiving created financial side effects: expenses=%d payments=%d allocations=%d", expenses, payments, allocations)
	}
	closed, err := service.Close(context.Background(), testApprover, issued.ID, 5, "Received in full", "receive-close")
	if err != nil || closed.Status != purchase.StatusClosed || len(closed.Receipts) != 3 {
		t.Fatalf("close after receiving = %+v, %v", closed, err)
	}
	replayed, err = service.Receive(context.Background(), actor, issued.ID, 2, firstInput, "receive-first")
	if err != nil || !samePurchaseJSON(replayed, first) {
		t.Fatalf("original replay after close = %+v, %v", replayed, err)
	}
	if _, err := store.db.Exec(`UPDATE idempotency_keys SET response_json = '' WHERE company_id = ? AND key = ?`, issued.CompanyID, "receive-first"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Receive(context.Background(), actor, issued.ID, 2, firstInput, "receive-first"); !errors.Is(err, accounting.ErrIdempotencyConflict) {
		t.Fatalf("legacy receiving replay = %v, want safe conflict", err)
	}
}

func TestPurchaseReceiveGeneratesIDAndReplaysBlankCallerInput(t *testing.T) {
	store := openTestStore(t)
	service := accounting.NewPurchases(store, purchaseClock{now: testTime}, &purchaseIDs{})
	issued := issuePurchaseForReceipt(t, service, "receive-generated-id")
	input := receiptInput(t, "", "0.5")
	first, err := service.Receive(context.Background(), testPreparer, issued.ID, 2, input, "receive-generated-id-original")
	if err != nil {
		t.Fatal(err)
	}
	if first.Receipt.ID != "po-test-004" || first.Order.Version != 3 || len(first.Order.Receipts) != 1 {
		t.Fatalf("generated receiving result = %+v", first)
	}
	replayed, err := service.Receive(context.Background(), testPreparer, issued.ID, 2, input, "receive-generated-id-original")
	if err != nil || !samePurchaseJSON(replayed, first) {
		t.Fatalf("blank-ID replay = %+v, %v, want original %+v", replayed, err, first)
	}
	changed := input
	changed.Note = "Changed delivery note"
	if _, err := service.Receive(context.Background(), testPreparer, issued.ID, 2, changed, "receive-generated-id-original"); !errors.Is(err, accounting.ErrIdempotencyConflict) {
		t.Fatalf("changed blank-ID replay = %v, want idempotency conflict", err)
	}
	var receipts, events int
	if err := store.db.QueryRow(`SELECT (SELECT COUNT(*) FROM goods_receipts),
		(SELECT COUNT(*) FROM audit_events WHERE action = 'purchase.receive')`).Scan(&receipts, &events); err != nil {
		t.Fatal(err)
	}
	if receipts != 1 || events != 1 {
		t.Fatalf("blank-ID replay created receipts/events = %d/%d, want 1/1", receipts, events)
	}
}

func TestPurchaseReceiveOverReceiptAndDuplicateIDRollback(t *testing.T) {
	store := openTestStore(t)
	service := accounting.NewPurchases(store, purchaseClock{now: testTime}, &purchaseIDs{})
	firstOrder := issuePurchaseForReceipt(t, service, "rollback-first")
	if _, err := service.Receive(context.Background(), testPreparer, firstOrder.ID, 2, receiptInput(t, "gr-shared", "1.5"), "rollback-original"); err != nil {
		t.Fatal(err)
	}
	secondOrder := issuePurchaseForReceipt(t, service, "rollback-second")

	if _, err := service.Receive(context.Background(), testPreparer, firstOrder.ID, 3, receiptInput(t, "gr-over", "0.500001"), "rollback-over"); !errors.Is(err, purchase.ErrInvalid) {
		t.Fatalf("over-receipt error = %v", err)
	}
	assertReceivingRollback(t, store, firstOrder, 3, 1, "rollback-over")
	if _, err := service.Receive(context.Background(), testPreparer, firstOrder.ID, 3, receiptInput(t, "gr-shared", "0.1"), "rollback-duplicate-same-order"); !errors.Is(err, purchase.ErrInvalid) {
		t.Fatalf("same-order duplicate receipt error = %v", err)
	}
	assertReceivingRollback(t, store, firstOrder, 3, 1, "rollback-duplicate-same-order")

	if _, err := service.Receive(context.Background(), testPreparer, secondOrder.ID, 2, receiptInput(t, "gr-shared", "0.25"), "rollback-duplicate-cross-order"); !errors.Is(err, accounting.ErrConflict) {
		t.Fatalf("cross-order duplicate receipt error = %v", err)
	}
	assertReceivingRollback(t, store, secondOrder, 2, 0, "rollback-duplicate-cross-order")
	var receipts, lines, receiveEvents int
	if err := store.db.QueryRow(`SELECT (SELECT COUNT(*) FROM goods_receipts), (SELECT COUNT(*) FROM goods_receipt_lines),
		(SELECT COUNT(*) FROM audit_events WHERE action = 'purchase.receive')`).Scan(&receipts, &lines, &receiveEvents); err != nil {
		t.Fatal(err)
	}
	if receipts != 1 || lines != 1 || receiveEvents != 1 {
		t.Fatalf("failed receiving left partial rows: receipts=%d lines=%d events=%d", receipts, lines, receiveEvents)
	}
}

func assertReceivingRollback(t *testing.T, store *Store, order purchase.Order, wantVersion uint64, wantReceipts int, key string) {
	t.Helper()
	persisted, err := store.Purchase(context.Background(), order.CompanyID, order.ID)
	if err != nil || persisted.Version != wantVersion || len(persisted.Receipts) != wantReceipts {
		t.Fatalf("rollback order = version %d receipts %d, %v; want version %d receipts %d", persisted.Version, len(persisted.Receipts), err, wantVersion, wantReceipts)
	}
	var revision uint64
	if err := store.db.QueryRow(`SELECT source_revision FROM registry_entries WHERE company_id = ? AND record_type = 'purchase_order' AND record_id = ?`, order.CompanyID, order.ID).Scan(&revision); err != nil || revision != wantVersion {
		t.Fatalf("rollback registry revision = %d, %v, want %d", revision, err, wantVersion)
	}
	var keys int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM idempotency_keys WHERE company_id = ? AND key = ?`, order.CompanyID, key).Scan(&keys); err != nil || keys != 0 {
		t.Fatalf("rollback idempotency rows = %d, %v", keys, err)
	}
}

func TestGoodsReceiptMigrationConstraints(t *testing.T) {
	store := openTestStore(t)
	service := accounting.NewPurchases(store, purchaseClock{now: testTime}, &purchaseIDs{})
	issued := issuePurchaseForReceipt(t, service, "receipt-migration")
	tx, err := store.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec(`INSERT INTO goods_receipts (
		id, company_id, purchase_order_id, version, status, supplier_id, supplier_legal_name, supplier_tax_id, supplier_branch, supplier_address,
		receipt_date, warehouse, note, created_by, created_at, updated_at
	) VALUES (?, ?, ?, 1, 'received', ?, ?, ?, ?, ?, ?, '', '', ?, ?, ?)`,
		"gr-invalid-quantity", issued.CompanyID, issued.ID, issued.Supplier.SupplierID, issued.Supplier.LegalName, issued.Supplier.TaxID,
		issued.Supplier.Branch, issued.Supplier.Address, "2026-11-15", testPreparer.UserID, timeString(testTime), timeString(testTime))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO goods_receipt_lines (company_id, goods_receipt_id, purchase_order_id, line_number, quantity, warehouse)
		VALUES (?, ?, ?, 1, '0', '')`, issued.CompanyID, "gr-invalid-quantity", issued.ID); err == nil {
		t.Fatal("zero quantity passed the migration constraint")
	}
	tx.Rollback()
	if _, err := store.db.Exec(`INSERT INTO goods_receipts (
		id, company_id, purchase_order_id, version, status, supplier_id, supplier_legal_name, supplier_tax_id, supplier_branch, supplier_address,
		receipt_date, warehouse, note, created_by, created_at, updated_at
	) VALUES ('gr-cross-company', 'company-b', ?, 1, 'received', '', '', '', '', '', '2026-11-15', '', '', 'prep', ?, ?)`, issued.ID, timeString(testTime), timeString(testTime)); err == nil {
		t.Fatal("cross-company purchase order reference passed the foreign key")
	}
	var orphaned int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM goods_receipts WHERE id IN ('gr-invalid-quantity', 'gr-cross-company')`).Scan(&orphaned); err != nil || orphaned != 0 {
		t.Fatalf("constraint failures persisted %d receipts, %v", orphaned, err)
	}
}

func TestConcurrentPurchaseReceivingOptimisticAndSameKeyReplay(t *testing.T) {
	path := t.TempDir() + "/purchase-receiving-race.db"
	firstStore, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer firstStore.Close()
	secondStore, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer secondStore.Close()
	if err := firstStore.CreateCompanyProfile(context.Background(), companyProfileFixture("company-a")); err != nil {
		t.Fatal(err)
	}
	seed := accounting.NewPurchases(firstStore, purchaseClock{now: testTime}, &prefixedPurchaseIDs{prefix: "receipt-seed"})
	issued := issuePurchaseForReceipt(t, seed, "receiving-race")
	first := accounting.NewPurchases(firstStore, purchaseClock{now: testTime}, &prefixedPurchaseIDs{prefix: "receipt-a"})
	second := accounting.NewPurchases(secondStore, purchaseClock{now: testTime}, &prefixedPurchaseIDs{prefix: "receipt-b"})

	type raceResult struct {
		result accounting.ReceiveResult
		err    error
	}
	race := func(services []*accounting.Purchases, inputs []purchase.ReceiptInput, keys []string) []raceResult {
		t.Helper()
		start := make(chan struct{})
		results := make(chan raceResult, len(services))
		var wg sync.WaitGroup
		for i, service := range services {
			wg.Add(1)
			go func(i int, service *accounting.Purchases) {
				defer wg.Done()
				<-start
				result, err := service.Receive(context.Background(), testPreparer, issued.ID, 2, inputs[i], keys[i])
				results <- raceResult{result: result, err: err}
			}(i, service)
		}
		close(start)
		wg.Wait()
		close(results)
		var collected []raceResult
		for result := range results {
			collected = append(collected, result)
		}
		return collected
	}

	results := race([]*accounting.Purchases{first, second}, []purchase.ReceiptInput{receiptInput(t, "gr-race-a", "0.5"), receiptInput(t, "gr-race-b", "0.5")}, []string{"race-a", "race-b"})
	var successes, stale int
	for _, result := range results {
		switch {
		case result.err == nil:
			successes++
		case errors.Is(result.err, purchase.ErrStaleVersion):
			stale++
		default:
			t.Fatalf("concurrent receiving error = %v", result.err)
		}
	}
	if successes != 1 || stale != 1 {
		t.Fatalf("concurrent receiving successes/stale = %d/%d, want 1/1", successes, stale)
	}
	persisted, err := firstStore.Purchase(context.Background(), issued.CompanyID, issued.ID)
	if err != nil || persisted.Version != 3 || len(persisted.Receipts) != 1 {
		t.Fatalf("concurrent receiving persisted = %+v, %v", persisted, err)
	}

	shared := issuePurchaseForReceipt(t, seed, "receiving-shared")
	sharedInput := receiptInput(t, "gr-shared-race", "0.5")
	original, err := first.Receive(context.Background(), testPreparer, shared.ID, 2, sharedInput, "shared-receive")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	replays := make(chan raceResult, 2)
	for _, service := range []*accounting.Purchases{first, second} {
		wg.Add(1)
		go func(service *accounting.Purchases) {
			defer wg.Done()
			result, err := service.Receive(context.Background(), testPreparer, shared.ID, 2, sharedInput, "shared-receive")
			replays <- raceResult{result: result, err: err}
		}(service)
	}
	wg.Wait()
	close(replays)
	for replay := range replays {
		if replay.err != nil || !samePurchaseJSON(replay.result, original) {
			t.Fatalf("same-key receiving replay = %+v, %v", replay.result, replay.err)
		}
	}
	var receiptCount, eventCount int
	if err := firstStore.db.QueryRow(`SELECT (SELECT COUNT(*) FROM goods_receipts WHERE company_id = ? AND purchase_order_id = ?),
		(SELECT COUNT(*) FROM audit_events WHERE company_id = ? AND aggregate_id = ? AND action = 'purchase.receive')`,
		shared.CompanyID, shared.ID, shared.CompanyID, shared.ID).Scan(&receiptCount, &eventCount); err != nil {
		t.Fatal(err)
	}
	if receiptCount != 1 || eventCount != 1 {
		t.Fatalf("same-key receiving persisted receipts/events = %d/%d", receiptCount, eventCount)
	}
}

func TestPurchaseReceivePermissionDeniedBeforeStoreReplay(t *testing.T) {
	store := openTestStore(t)
	service := accounting.NewPurchases(store, purchaseClock{now: testTime}, &purchaseIDs{})
	issued := issuePurchaseForReceipt(t, service, "receive-direct-auth")
	input := receiptInput(t, "gr-direct-auth", "1")
	key := accounting.Idempotency{Key: "direct-auth", Fingerprint: fmt.Sprintf("%s-%s", issued.ID, input.ID)}
	if _, err := store.ReceivePurchase(context.Background(), party.Actor{}, issued.ID, 2, input, testTime, accounting.AuditEvent{}, key); !errors.Is(err, purchase.ErrPermission) {
		t.Fatalf("direct unauthenticated store receiving = %v", err)
	}
	if _, err := store.ReceivePurchase(context.Background(), testApprover, issued.ID, 2, input, testTime, accounting.AuditEvent{}, key); !errors.Is(err, purchase.ErrPermission) {
		t.Fatalf("direct unauthorized store receiving = %v", err)
	}
}
