package sqlite

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"

	"agentaccount/accounting"
	"agentaccount/party"
	"agentaccount/purchase"
)

func purchaseIssuerFixture() purchase.IssuerSnapshot {
	return purchase.IssuerSnapshot{
		LegalName: "Fictional Buyer Co.", Address: "123 Fictional Road", TaxID: "0105551111111", Branch: "00000",
		Language: "en", IncludeSignature: true, IncludeStamp: true,
	}
}

func samePurchaseJSON(first, second any) bool {
	left, leftErr := json.Marshal(first)
	right, rightErr := json.Marshal(second)
	return leftErr == nil && rightErr == nil && bytes.Equal(left, right)
}

func TestPurchaseIssueGeneratedNumberSnapshotsAuditAndOriginalReplay(t *testing.T) {
	store := openTestStore(t)
	service := accounting.NewPurchases(store, purchaseClock{now: testTime}, &purchaseIDs{})
	actor := testPreparer
	actor.AgentID = "agent-purchase-issue"
	input := purchaseDraftFixture()
	created, err := service.Create(context.Background(), actor, input, "issue-create")
	if err != nil {
		t.Fatal(err)
	}
	if created.Number != "" {
		t.Fatalf("draft number = %q, want empty", created.Number)
	}
	issuer := purchaseIssuerFixture()
	issued, err := service.Issue(context.Background(), actor, created.ID, 1, " ", issuer, "  Ready to order  ", "issue-original")
	if err != nil {
		t.Fatal(err)
	}
	if issued.Status != purchase.StatusIssued || issued.Version != 2 || issued.Number != "PO-202611-0001" ||
		issued.IssuedBy != actor.UserID || !issued.IssuedAt.Equal(testTime) || issued.Issuer != issuer {
		t.Fatalf("issued = %+v", issued)
	}
	if !samePurchaseJSON(issued.Supplier, input.Supplier) || !samePurchaseJSON(issued.Lines, input.Lines) ||
		issued.TotalSnapshot.Gross.String() != "1170.00" || len(issued.LineTotalSnapshots) != len(input.Lines) {
		t.Fatalf("issued snapshots do not match draft: %+v", issued)
	}
	persisted, err := service.Get(context.Background(), actor, issued.ID)
	if err != nil || !samePurchaseJSON(persisted.Clone(), issued.Clone()) {
		t.Fatalf("persisted issue = %+v, %v, want %+v", persisted, err, issued)
	}
	changed := input
	changed.Lines = append([]purchase.Line(nil), input.Lines...)
	changed.Supplier.LegalName = "Changed supplier"
	changed.Lines[0].Description = "Changed line"
	if _, err := service.Update(context.Background(), actor, issued.ID, 2, changed, "issued-edit"); !errors.Is(err, purchase.ErrInvalidTransition) {
		t.Fatalf("issued edit = %v", err)
	}
	afterEdit, err := service.Get(context.Background(), actor, issued.ID)
	if err != nil || !samePurchaseJSON(afterEdit.Clone(), issued.Clone()) {
		t.Fatalf("issued edit changed snapshot: %+v, %v", afterEdit, err)
	}
	var status, number string
	var revision uint64
	if err := store.db.QueryRow(`SELECT status, document_number, source_revision FROM registry_entries
		WHERE company_id = ? AND record_type = 'purchase_order' AND record_id = ?`, issued.CompanyID, issued.ID).Scan(&status, &number, &revision); err != nil {
		t.Fatal(err)
	}
	if status != "issued" || number != issued.Number || revision != 2 {
		t.Fatalf("registry = %s/%s/%d", status, number, revision)
	}
	events, err := store.AuditEvents(context.Background(), issued.CompanyID, issued.ID)
	if err != nil || len(events) != 2 {
		t.Fatalf("issue audit = %+v, %v", events, err)
	}
	event := events[1]
	if event.Action != "purchase.issue" || event.ActorUserID != actor.UserID || event.AgentID != actor.AgentID ||
		event.RequestID != "issue-original" || event.Reason != "Ready to order" || event.Before.Version != 1 ||
		event.Before.DocumentNumber != "" || event.After.Version != 2 || event.After.DocumentNumber != issued.Number ||
		string(event.After.Status) != string(purchase.StatusIssued) || event.After.SubmittedBy != actor.UserID {
		t.Fatalf("issue audit metadata = %+v", event)
	}
	if _, err := service.Close(context.Background(), testApprover, issued.ID, 2, "Completed", "issue-close"); err != nil {
		t.Fatal(err)
	}
	replayed, err := service.Issue(context.Background(), actor, created.ID, 1, "", issuer, "Ready to order", "issue-original")
	if err != nil || !samePurchaseJSON(replayed, issued) {
		t.Fatalf("original issue replay = %+v, %v, want %+v", replayed, err, issued)
	}
	if _, err := service.Issue(context.Background(), testApprover, created.ID, 1, "", issuer, "Ready to order", "issue-original"); !errors.Is(err, purchase.ErrPermission) {
		t.Fatalf("approver replay = %v, want permission denial", err)
	}
	if _, err := service.Issue(context.Background(), actor, created.ID, 1, "PO-CHANGED", issuer, "Ready to order", "issue-original"); !errors.Is(err, accounting.ErrIdempotencyConflict) {
		t.Fatalf("changed issue replay = %v", err)
	}
	if _, err := store.db.Exec(`UPDATE idempotency_keys SET response_json = '' WHERE company_id = ? AND key = ?`, actor.CompanyID, "issue-original"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Issue(context.Background(), actor, created.ID, 1, "", issuer, "Ready to order", "issue-original"); !errors.Is(err, accounting.ErrIdempotencyConflict) {
		t.Fatalf("legacy issue replay = %v, want safe conflict", err)
	}
}

func TestPurchaseIssueExplicitNumberValidationPermissionsAndCompanyIsolation(t *testing.T) {
	store := openTestStore(t)
	service := accounting.NewPurchases(store, purchaseClock{now: testTime}, &purchaseIDs{})
	created, err := service.Create(context.Background(), testPreparer, purchaseDraftFixture(), "issue-permission-create")
	if err != nil {
		t.Fatal(err)
	}
	issuer := purchaseIssuerFixture()
	if _, err := service.Issue(context.Background(), testApprover, created.ID, 1, "PO-DENIED", issuer, "", "issue-denied"); !errors.Is(err, purchase.ErrPermission) {
		t.Fatalf("approver issue = %v", err)
	}
	owner := party.Actor{UserID: "owner", CompanyID: testPreparer.CompanyID, Role: party.RoleOwner}
	issued, err := service.Issue(context.Background(), owner, created.ID, 1, "  PO-IMPORT-001  ", issuer, "", "issue-owner")
	if err != nil || issued.Number != "PO-IMPORT-001" || issued.IssuedBy != owner.UserID {
		t.Fatalf("owner issue = %+v, %v", issued, err)
	}
	duplicate, err := service.Create(context.Background(), testPreparer, purchaseDraftFixture(), "issue-duplicate-create")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Issue(context.Background(), testPreparer, duplicate.ID, 1, "PO-IMPORT-001", issuer, "", "issue-duplicate"); !errors.Is(err, accounting.ErrConflict) {
		t.Fatalf("duplicate supplied number = %v", err)
	}
	unchanged, err := service.Get(context.Background(), testPreparer, duplicate.ID)
	if err != nil || unchanged.Version != 1 || unchanged.Status != purchase.StatusDraft || unchanged.Number != "" {
		t.Fatalf("duplicate issue changed draft: %+v, %v", unchanged, err)
	}
	partial, err := service.Create(context.Background(), testPreparer, purchase.Draft{}, "issue-partial-create")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Issue(context.Background(), testPreparer, partial.ID, 1, "", issuer, "", "issue-partial"); !errors.Is(err, purchase.ErrInvalid) {
		t.Fatalf("partial issue = %v", err)
	}
	unchanged, err = service.Get(context.Background(), testPreparer, partial.ID)
	if err != nil || unchanged.Version != 1 || unchanged.Number != "" {
		t.Fatalf("partial issue changed draft: %+v, %v", unchanged, err)
	}
	var sequences int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM numbering_sequences WHERE company_id = ?`, testPreparer.CompanyID).Scan(&sequences); err != nil || sequences != 0 {
		t.Fatalf("failed validation persisted %d sequences, %v", sequences, err)
	}
	other := testPreparer
	other.CompanyID = "company-b"
	otherOrder, err := service.Create(context.Background(), other, purchaseDraftFixture(), "issue-other-company-create")
	if err != nil {
		t.Fatal(err)
	}
	otherIssued, err := service.Issue(context.Background(), other, otherOrder.ID, 1, "PO-IMPORT-001", issuer, "", "issue-other-company")
	if err != nil || otherIssued.Number != "PO-IMPORT-001" {
		t.Fatalf("cross-company supplied number = %+v, %v", otherIssued, err)
	}
	if _, err := service.Issue(context.Background(), other, created.ID, 2, "PO-CROSS-COMPANY", issuer, "", "issue-cross-company"); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("cross-company issue = %v", err)
	}
}

func TestPurchaseIssueNumberingIsolatedByCompanyAndMonth(t *testing.T) {
	store := openTestStore(t)
	service := accounting.NewPurchases(store, purchaseClock{now: testTime}, &purchaseIDs{})
	other := testPreparer
	other.CompanyID = "company-b"
	october := purchaseDraftFixture()
	october.DocumentDate = october.DocumentDate.AddDate(0, -1, 0)
	october.DueDate = october.DueDate.AddDate(0, -1, 0)
	tests := []struct {
		actor  party.Actor
		input  purchase.Draft
		number string
		want   string
	}{
		{actor: testPreparer, input: purchaseDraftFixture(), number: "PO-202611-0001", want: "PO-202611-0001"},
		{actor: testPreparer, input: purchaseDraftFixture(), want: "PO-202611-0002"},
		{actor: testPreparer, input: october, want: "PO-202610-0001"},
		{actor: other, input: purchaseDraftFixture(), want: "PO-202611-0001"},
	}
	for i, test := range tests {
		created, err := service.Create(context.Background(), test.actor, test.input, fmt.Sprintf("issue-period-create-%d", i))
		if err != nil {
			t.Fatal(err)
		}
		issued, err := service.Issue(context.Background(), test.actor, created.ID, 1, test.number, purchaseIssuerFixture(), "", fmt.Sprintf("issue-period-%d", i))
		if err != nil || issued.Number != test.want {
			t.Fatalf("issue %d number = %q, %v, want %q", i, issued.Number, err, test.want)
		}
	}
}

func TestConcurrentPurchaseIssueNumbersAndSameKeyReplay(t *testing.T) {
	path := t.TempDir() + "/purchase-issue-race.db"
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
	first := accounting.NewPurchases(firstStore, purchaseClock{now: testTime}, &prefixedPurchaseIDs{prefix: "po-issue-a"})
	second := accounting.NewPurchases(secondStore, purchaseClock{now: testTime}, &prefixedPurchaseIDs{prefix: "po-issue-b"})
	services := []*accounting.Purchases{first, second}
	orders := make([]purchase.Order, 6)
	for i := range orders {
		orders[i], err = services[i%2].Create(context.Background(), testPreparer, purchaseDraftFixture(), fmt.Sprintf("issue-race-create-%d", i))
		if err != nil {
			t.Fatal(err)
		}
	}
	start := make(chan struct{})
	type result struct {
		record purchase.Order
		err    error
	}
	results := make(chan result, len(orders))
	var wg sync.WaitGroup
	for i, order := range orders {
		wg.Add(1)
		go func(i int, order purchase.Order) {
			defer wg.Done()
			<-start
			store := []*Store{firstStore, secondStore}[i%2]
			service := accounting.NewPurchases(store, purchaseClock{now: testTime}, &prefixedPurchaseIDs{prefix: fmt.Sprintf("audit-issue-race-%d", i)})
			record, err := service.Issue(context.Background(), testPreparer, order.ID, 1, "", purchaseIssuerFixture(), "", fmt.Sprintf("issue-race-%d", i))
			results <- result{record: record, err: err}
		}(i, order)
	}
	close(start)
	wg.Wait()
	close(results)
	numbers := map[string]bool{}
	for result := range results {
		if result.err != nil {
			t.Fatalf("concurrent issue = %v", result.err)
		}
		numbers[result.record.Number] = true
	}
	if len(numbers) != len(orders) {
		t.Fatalf("concurrent numbers = %v, want %d unique", numbers, len(orders))
	}
	for i := range orders {
		if !numbers[fmt.Sprintf("PO-202611-%04d", i+1)] {
			t.Fatalf("concurrent numbers = %v, missing sequence %d", numbers, i+1)
		}
	}
	shared, err := first.Create(context.Background(), testPreparer, purchaseDraftFixture(), "issue-shared-create")
	if err != nil {
		t.Fatal(err)
	}
	start = make(chan struct{})
	results = make(chan result, 2)
	for _, service := range services {
		wg.Add(1)
		go func(service *accounting.Purchases) {
			defer wg.Done()
			<-start
			record, err := service.Issue(context.Background(), testPreparer, shared.ID, 1, "", purchaseIssuerFixture(), "Shared request", "issue-shared-key")
			results <- result{record: record, err: err}
		}(service)
	}
	close(start)
	wg.Wait()
	close(results)
	var original purchase.Order
	for result := range results {
		if result.err != nil {
			t.Fatalf("same-key issue = %v", result.err)
		}
		if original.ID == "" {
			original = result.record
		} else if !samePurchaseJSON(result.record, original) {
			t.Fatalf("same-key results differ: %+v and %+v", result.record, original)
		}
	}
	if original.Number != "PO-202611-0007" {
		t.Fatalf("same-key issue number = %q, want one next allocation", original.Number)
	}
	var issueEvents, next int
	if err := firstStore.db.QueryRow(`SELECT COUNT(*) FROM audit_events WHERE action = 'purchase.issue' AND aggregate_id = ?`, shared.ID).Scan(&issueEvents); err != nil {
		t.Fatal(err)
	}
	if err := firstStore.db.QueryRow(`SELECT next_value FROM numbering_sequences WHERE company_id = ? AND document_type = 'purchase_order' AND period = '202611'`, testPreparer.CompanyID).Scan(&next); err != nil {
		t.Fatal(err)
	}
	if issueEvents != 1 || next != 8 {
		t.Fatalf("same-key issue events/sequence = %d/%d, want 1/8", issueEvents, next)
	}
}
