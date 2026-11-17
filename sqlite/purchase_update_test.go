package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/money"
	"agentaccount/purchase"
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
	updatedInput.Project = "Updated project"
	updatedInput.Reference = "UPDATED-PO"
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
	if _, err := service.Update(context.Background(), testPreparer, first.ID, 1, updatedInput, "stale-update"); !errors.Is(err, purchase.ErrStaleVersion) {
		t.Fatalf("stale update = %v", err)
	}
	var revision uint64
	if err := store.db.QueryRow(`SELECT source_revision FROM registry_entries WHERE company_id = ? AND record_type = 'purchase_order' AND record_id = ?`, first.CompanyID, first.ID).Scan(&revision); err != nil || revision != 2 {
		t.Fatalf("registry revision = %d, %v", revision, err)
	}
	events, err := store.AuditEvents(context.Background(), first.CompanyID, first.ID)
	if err != nil || len(events) != 2 || events[1].Before.Version != 1 || events[1].After.Version != 2 || events[1].After.Project != "Updated project" {
		t.Fatalf("audit = %+v, %v", events, err)
	}

	status := purchase.StatusDraft
	page, err := service.List(context.Background(), testPreparer, accounting.PurchaseFilter{Status: &status, Party: "sup-purchase", Project: "Updated project", Sort: "gross_desc", PageSize: 1})
	if err != nil || page.Total != 1 || len(page.Orders) != 1 || page.Orders[0].ID != first.ID {
		t.Fatalf("filtered page = %+v, %v", page, err)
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
