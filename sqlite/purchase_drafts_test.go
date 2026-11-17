package sqlite

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/purchase"
	"agentaccount/tax"
)

type purchaseClock struct{ now time.Time }

func (c purchaseClock) Now() time.Time { return c.now }

type purchaseIDs struct{ next int }

func (g *purchaseIDs) NewID() (string, error) {
	g.next++
	return fmt.Sprintf("po-test-%03d", g.next), nil
}

func purchaseDraftFixture() purchase.Draft {
	quantity, _ := money.ParseDecimal("2")
	one, _ := money.ParseDecimal("1")
	return purchase.Draft{
		Supplier: party.SupplierSnapshot{SupplierID: "sup-purchase", LegalName: "บริษัท จำลอง จำกัด", TaxID: "0105559999999", Branch: "สำนักงานใหญ่", Address: "1 Test Road"},
		Buyer:    "Mira Purchaser", DocumentDate: time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC), DueDate: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC),
		CreditDays: 6, Project: "Office rollout", Reference: "PO-REF-001", Remarks: "Fictional", InternalNotes: "secret", Warehouse: "Bangkok",
		WithholdingRate: tax.MustRate("3"),
		Lines: []purchase.Line{
			{Number: 1, Description: "Strategy workshop", Quantity: quantity, Unit: "day", UnitPrice: money.THB(50000), UnitPriceSet: true, VATTreatment: tax.VATExcluded, VATRate: tax.MustRate("7"), VATRateSet: true},
			{Number: 2, Description: "Printed handbook", Quantity: one, Unit: "book", UnitPrice: money.THB(10000), UnitPriceSet: true, VATTreatment: tax.VATNone, VATRate: tax.MustRate("0"), VATRateSet: true},
		},
	}
}

func TestPurchaseCreateGetReplayRegistryAndAudit(t *testing.T) {
	store := openTestStore(t)
	ids := &purchaseIDs{}
	service := accounting.NewPurchases(store, purchaseClock{now: testTime}, ids)
	input := purchaseDraftFixture()
	created, err := service.Create(context.Background(), testPreparer, input, "purchase-key-1")
	if err != nil {
		t.Fatal(err)
	}
	if created.ID != "po-test-001" || created.Version != 1 || created.Status != purchase.StatusDraft {
		t.Fatalf("created = %+v", created)
	}
	replayed, err := service.Create(context.Background(), testPreparer, input, "purchase-key-1")
	if err != nil || replayed.ID != created.ID {
		t.Fatalf("replayed = %+v, %v", replayed, err)
	}
	got, err := service.Get(context.Background(), testPreparer, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Supplier.LegalName != input.Supplier.LegalName || len(got.Lines) != 2 || got.Lines[0].Quantity.String() != "2" {
		t.Fatalf("round trip = %+v", got)
	}
	totals, err := got.Totals()
	if err != nil || totals.Gross != money.THB(117000) || totals.Withholding != money.THB(3300) || totals.Net != money.THB(113700) {
		t.Fatalf("totals = %+v, %v", totals, err)
	}
	var revision uint64
	var documentNumber string
	if err := store.db.QueryRow(`SELECT source_revision, document_number FROM registry_entries WHERE company_id = ? AND record_type = 'purchase_order' AND record_id = ?`, created.CompanyID, created.ID).Scan(&revision, &documentNumber); err != nil || revision != 1 {
		t.Fatalf("registry revision = %d, %v", revision, err)
	}
	if documentNumber != "" {
		t.Fatalf("draft registry invented document number %q", documentNumber)
	}
	events, err := store.AuditEvents(context.Background(), created.CompanyID, created.ID)
	if err != nil || len(events) != 1 || events[0].After.Totals.Gross != "1170.00" || events[0].After.InternalNotes != "[redacted]" {
		t.Fatalf("audit = %+v, %v", events, err)
	}
	changed := input
	changed.Project = "different"
	if _, err := service.Create(context.Background(), testPreparer, changed, "purchase-key-1"); !errors.Is(err, accounting.ErrIdempotencyConflict) {
		t.Fatalf("idempotency conflict = %v", err)
	}
	if _, err := service.Get(context.Background(), party.Actor{}, created.ID); !errors.Is(err, purchase.ErrPermission) {
		t.Fatalf("unauthenticated get = %v", err)
	}
	if _, err := service.Get(context.Background(), party.Actor{UserID: "other", CompanyID: "company-b", Role: party.RoleApprover}, created.ID); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("cross-company get = %v", err)
	}
	second, err := service.Create(context.Background(), testPreparer, input, "purchase-key-2")
	if err != nil || second.ID == created.ID {
		t.Fatalf("second draft = %+v, %v", second, err)
	}
}

func TestPurchaseCreatePartialDraftAndPermission(t *testing.T) {
	store := openTestStore(t)
	service := accounting.NewPurchases(store, purchaseClock{now: testTime}, &purchaseIDs{})
	input := purchaseDraftFixture()
	input.DocumentDate = time.Time{}
	input.Lines = []purchase.Line{{Number: 1, Description: "Incomplete", Quantity: money.Decimal{}, UnitPriceSet: false, VATTreatment: tax.VATExcluded, VATRateSet: false}}
	created, err := service.Create(context.Background(), testPreparer, input, "partial-key")
	if err != nil {
		t.Fatal(err)
	}
	got, err := service.Get(context.Background(), testPreparer, created.ID)
	if err != nil || !got.DocumentDate.IsZero() || len(got.Lines) != 1 || got.Lines[0].UnitPriceSet {
		t.Fatalf("partial round trip = %+v, %v", got, err)
	}
	if _, err := service.Create(context.Background(), party.Actor{}, input, "denied"); !errors.Is(err, purchase.ErrPermission) {
		t.Fatalf("unauthenticated create = %v", err)
	}
	other := testPreparer
	other.CompanyID = "company-b"
	if _, err := service.Get(context.Background(), other, created.ID); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("cross-company partial get = %v", err)
	}
}

type prefixedPurchaseIDs struct {
	prefix string
	next   int
}

func (g *prefixedPurchaseIDs) NewID() (string, error) {
	g.next++
	return fmt.Sprintf("%s-%03d", g.prefix, g.next), nil
}

func TestConcurrentPurchaseIdempotentCreateReturnsOriginal(t *testing.T) {
	path := t.TempDir() + "/purchase-race.db"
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
	first := accounting.NewPurchases(firstStore, purchaseClock{now: testTime}, &prefixedPurchaseIDs{prefix: "po-a"})
	second := accounting.NewPurchases(secondStore, purchaseClock{now: testTime}, &prefixedPurchaseIDs{prefix: "po-b"})
	input := purchaseDraftFixture()
	start := make(chan struct{})
	results := make(chan struct {
		id  string
		err error
	}, 2)
	var wg sync.WaitGroup
	for _, service := range []*accounting.Purchases{first, second} {
		wg.Add(1)
		go func(service *accounting.Purchases) {
			defer wg.Done()
			<-start
			record, err := service.Create(context.Background(), testPreparer, input, "shared-race-key")
			results <- struct {
				id  string
				err error
			}{id: record.ID, err: err}
		}(service)
	}
	close(start)
	wg.Wait()
	close(results)
	var ids []string
	for result := range results {
		if result.err != nil {
			t.Fatalf("concurrent idempotent create = %v", result.err)
		}
		ids = append(ids, result.id)
	}
	if len(ids) != 2 || ids[0] != ids[1] {
		t.Fatalf("idempotent create returned IDs %v, want one original", ids)
	}
}
