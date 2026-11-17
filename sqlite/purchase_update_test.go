package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/money"
	"agentaccount/purchase"
	"agentaccount/tax"
)

func TestPurchaseUpdateReplayAuditAndList(t *testing.T) {
	store := openTestStore(t)
	service := accounting.NewPurchases(store, purchaseClock{now: testTime}, &purchaseIDs{})
	firstInput := purchaseDraftFixture()
	first, err := service.Create(context.Background(), testPreparer, firstInput, "create-first")
	if err != nil {
		t.Fatal(err)
	}
	secondInput := firstInput
	secondInput.Supplier.SupplierID = "sup-other"
	secondInput.Supplier.LegalName = "Another Supplier"
	secondInput.Project = "Other project"
	second, err := service.Create(context.Background(), testPreparer, secondInput, "create-second")
	if err != nil {
		t.Fatal(err)
	}

	updatedInput := firstInput
	updatedInput.Lines = append([]purchase.Line(nil), firstInput.Lines...)
	updatedInput.Project = "Updated project"
	updatedInput.Reference = "UPDATED-PO"
	updatedInput.Buyer = "Updated Buyer"
	updatedInput.DueDate = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	updatedInput.CreditDays = 17
	updatedInput.Warehouse = "Updated warehouse"
	updatedInput.Lines[0].UnitPrice = money.THB(60000)
	updated, err := service.Update(context.Background(), testPreparer, first.ID, 1, updatedInput, "update-first")
	if err != nil {
		t.Fatal(err)
	}
	if updated.Version != 2 || updated.Project != "Updated project" {
		t.Fatalf("updated = %+v", updated)
	}
	replayed, err := service.Update(context.Background(), testPreparer, first.ID, 1, updatedInput, "update-first")
	if err != nil || replayed.Version != 2 {
		t.Fatalf("update replay = %+v, %v", replayed, err)
	}
	totals, err := replayed.Totals()
	if err != nil || totals.Gross != money.THB(138400) {
		t.Fatalf("updated totals = %+v, %v", totals, err)
	}
	nextInput := updatedInput
	nextInput.Reference = "THIRD-PO"
	if _, err := service.Update(context.Background(), testPreparer, first.ID, 2, nextInput, "update-third"); err != nil {
		t.Fatal(err)
	}
	replayed, err = service.Update(context.Background(), testPreparer, first.ID, 1, updatedInput, "update-first")
	if err != nil || replayed.Version != 2 || replayed.Reference != "UPDATED-PO" {
		t.Fatalf("original update replay = %+v, %v", replayed, err)
	}
	createdReplay, err := service.Create(context.Background(), testPreparer, firstInput, "create-first")
	if err != nil || createdReplay.Version != 1 || createdReplay.Reference != firstInput.Reference {
		t.Fatalf("original create replay = %+v, %v", createdReplay, err)
	}
	if _, err := service.Update(context.Background(), testPreparer, first.ID, 1, updatedInput, "stale-update"); !errors.Is(err, purchase.ErrStaleVersion) {
		t.Fatalf("stale update = %v", err)
	}
	var revision uint64
	if err := store.db.QueryRow(`SELECT source_revision FROM registry_entries WHERE company_id = ? AND record_type = 'purchase_order' AND record_id = ?`, first.CompanyID, first.ID).Scan(&revision); err != nil || revision != 3 {
		t.Fatalf("registry revision = %d, %v", revision, err)
	}
	events, err := store.AuditEvents(context.Background(), first.CompanyID, first.ID)
	if err != nil || len(events) != 3 || events[1].Before.Version != 1 || events[1].After.Version != 2 || events[1].After.Project != "Updated project" {
		t.Fatalf("audit = %+v, %v", events, err)
	}
	if events[1].After.Buyer != "Updated Buyer" || events[1].After.DueDate != "2026-12-01" || events[1].After.CreditDays != 17 || events[1].After.Warehouse != "Updated warehouse" {
		t.Fatalf("audit omitted editable purchase terms: %+v", events[1].After)
	}

	status := purchase.StatusDraft
	page, err := service.List(context.Background(), testPreparer, accounting.PurchaseFilter{Status: &status, Party: "sup-purchase", Project: "Updated project", Sort: "gross_desc", PageSize: 1})
	if err != nil || page.Total != 1 || len(page.Orders) != 1 || page.Orders[0].ID != first.ID {
		t.Fatalf("filtered page = %+v, %v", page, err)
	}
	if page.Totals.Count != 1 || page.Totals.Totals.Gross != money.THB(138400) {
		t.Fatalf("filtered totals = %+v", page.Totals)
	}
	page, err = service.List(context.Background(), testPreparer, accounting.PurchaseFilter{Query: "THIRD-PO", PageSize: 1})
	if err != nil || page.Total != 1 || page.Orders[0].ID != first.ID {
		t.Fatalf("search page = %+v, %v", page, err)
	}
	if _, err := service.List(context.Background(), testPreparer, accounting.PurchaseFilter{Page: int(^uint(0) >> 1), PageSize: 100}); err == nil {
		t.Fatal("expected page offset overflow rejection")
	}
	from := time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)
	page, err = service.List(context.Background(), testPreparer, accounting.PurchaseFilter{From: &from, To: &to, Sort: "supplier_asc", Page: 1, PageSize: 1})
	if err != nil || page.Total != 2 || page.TotalPages != 2 || len(page.Orders) != 1 || page.Orders[0].ID != second.ID {
		t.Fatalf("first sorted page = %+v, %v", page, err)
	}
	page, err = service.List(context.Background(), testPreparer, accounting.PurchaseFilter{From: &from, To: &to, Sort: "supplier_asc", Page: 2, PageSize: 1})
	if err != nil || len(page.Orders) != 1 || page.Orders[0].ID != first.ID {
		t.Fatalf("second sorted page = %+v, %v", page, err)
	}
	other := testPreparer
	other.CompanyID = "company-b"
	page, err = service.List(context.Background(), other, accounting.PurchaseFilter{})
	if err != nil || page.Total != 0 || len(page.Orders) != 0 {
		t.Fatalf("cross-company page = %+v, %v", page, err)
	}
}

func TestPurchaseLegacyReplayCannotReturnLaterState(t *testing.T) {
	store := openTestStore(t)
	service := accounting.NewPurchases(store, purchaseClock{now: testTime}, &purchaseIDs{})
	input := purchaseDraftFixture()
	created, err := service.Create(context.Background(), testPreparer, input, "legacy-create")
	if err != nil {
		t.Fatal(err)
	}
	updated := input
	updated.Lines = append([]purchase.Line(nil), input.Lines...)
	updated.Lines[0].UnitPrice = money.THB(70000)
	if _, err := service.Update(context.Background(), testPreparer, created.ID, 1, updated, "legacy-update"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`UPDATE idempotency_keys SET response_json = '' WHERE company_id = ? AND key = ?`, created.CompanyID, "legacy-create"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Create(context.Background(), testPreparer, input, "legacy-create"); !errors.Is(err, accounting.ErrIdempotencyConflict) {
		t.Fatalf("legacy replay = %v, want safe idempotency conflict", err)
	}
}

func TestPurchaseListTotalsOverflowIsChecked(t *testing.T) {
	store := openTestStore(t)
	service := accounting.NewPurchases(store, purchaseClock{now: testTime}, &purchaseIDs{})
	input := purchaseDraftFixture()
	input.WithholdingRate = 0
	quantity, _ := money.ParseDecimal("1")
	input.Lines = []purchase.Line{{Number: 1, Description: "Maximum", Quantity: quantity, Unit: "item", UnitPrice: money.THB(9223372036854775807), UnitPriceSet: true, VATTreatment: tax.VATNone, VATRate: 0, VATRateSet: true}}
	if _, err := service.Create(context.Background(), testPreparer, input, "max-gross"); err != nil {
		t.Fatal(err)
	}
	input.Lines[0].UnitPrice = money.THB(1)
	if _, err := service.Create(context.Background(), testPreparer, input, "one-satang"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.List(context.Background(), testPreparer, accounting.PurchaseFilter{}); !errors.Is(err, money.ErrInvalid) {
		t.Fatalf("aggregate overflow = %v, want checked money error", err)
	}
}
