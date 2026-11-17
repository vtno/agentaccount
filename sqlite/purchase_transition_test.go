package sqlite

import (
	"context"
	"errors"
	"testing"

	"agentaccount/accounting"
	"agentaccount/purchase"
)

func issuePurchaseForTransition(t *testing.T, store *Store, service *accounting.Purchases, idempotencyKey string) purchase.Order {
	t.Helper()
	created, err := service.Create(context.Background(), testPreparer, purchaseDraftFixture(), idempotencyKey)
	if err != nil {
		t.Fatal(err)
	}
	issuer := purchase.IssuerSnapshot{LegalName: "Demo Company", Address: "1 Demo Road", TaxID: "0105550000000", Branch: "Head Office", Language: "en", IncludeSignature: true, IncludeStamp: true}
	if err := created.Issue(testPreparer, 1, "PO-202611-001", issuer, testTime); err != nil {
		t.Fatal(err)
	}
	event := accounting.AuditEvent{ID: "audit-issue-" + created.ID, CompanyID: created.CompanyID, AggregateType: "purchase_order", AggregateID: created.ID,
		Action: "purchase.issue", ActorUserID: testPreparer.UserID, Before: accounting.MaterialPurchase(created), After: accounting.MaterialPurchase(created), OccurredAt: created.UpdatedAt}
	issued, err := store.UpdatePurchase(context.Background(), created, 1, accounting.PurchaseRegistryFor(created), event, accounting.Idempotency{})
	if err != nil {
		t.Fatal(err)
	}
	return issued
}

func TestPurchaseCloseAndVoidPersistence(t *testing.T) {
	t.Run("close", func(t *testing.T) {
		store := openTestStore(t)
		service := accounting.NewPurchases(store, purchaseClock{now: testTime}, &purchaseIDs{})
		issued := issuePurchaseForTransition(t, store, service, "close-seed")
		closed, err := service.Close(context.Background(), testApprover, issued.ID, 2, "Received in full", "close-key")
		if err != nil {
			t.Fatal(err)
		}
		if closed.Status != purchase.StatusClosed || closed.Version != 3 || closed.ClosedBy != testApprover.UserID || closed.CloseReason != "Received in full" {
			t.Fatalf("closed = %+v", closed)
		}
		replayed, err := service.Close(context.Background(), testApprover, issued.ID, 2, "Received in full", "close-key")
		if err != nil || replayed.Version != 3 || replayed.Status != purchase.StatusClosed {
			t.Fatalf("close replay = %+v, %v", replayed, err)
		}
		if _, err := service.Close(context.Background(), testPreparer, issued.ID, 2, "Received in full", "close-key"); !errors.Is(err, purchase.ErrPermission) {
			t.Fatalf("unauthorized close replay = %v", err)
		}
		reloaded, err := service.Get(context.Background(), testApprover, issued.ID)
		if err != nil || reloaded.Status != purchase.StatusClosed || reloaded.ClosedBy != testApprover.UserID || reloaded.CloseReason != "Received in full" || reloaded.ClosedAt.IsZero() {
			t.Fatalf("reloaded close = %+v, %v", reloaded, err)
		}
		var status string
		var revision uint64
		if err := store.db.QueryRow(`SELECT status, source_revision FROM registry_entries WHERE company_id = ? AND record_type = 'purchase_order' AND record_id = ?`, issued.CompanyID, issued.ID).Scan(&status, &revision); err != nil || status != "closed" || revision != 3 {
			t.Fatalf("registry = %s/%d, %v", status, revision, err)
		}
		events, err := store.AuditEvents(context.Background(), issued.CompanyID, issued.ID)
		if err != nil || len(events) != 3 || events[2].Action != "purchase.close" || events[2].After.Status != "closed" || events[2].Reason != "Received in full" {
			t.Fatalf("audit = %+v, %v", events, err)
		}
	})

	t.Run("void", func(t *testing.T) {
		store := openTestStore(t)
		service := accounting.NewPurchases(store, purchaseClock{now: testTime}, &purchaseIDs{})
		issued := issuePurchaseForTransition(t, store, service, "void-seed")
		voided, err := service.Void(context.Background(), testApprover, issued.ID, 2, "Supplier cancelled", "void-key")
		if err != nil {
			t.Fatal(err)
		}
		if voided.Status != purchase.StatusVoid || voided.Version != 3 || voided.VoidReason != "Supplier cancelled" {
			t.Fatalf("voided = %+v", voided)
		}
		replayed, err := service.Void(context.Background(), testApprover, issued.ID, 2, "Supplier cancelled", "void-key")
		if err != nil || replayed.Status != purchase.StatusVoid {
			t.Fatalf("void replay = %+v, %v", replayed, err)
		}
		if _, err := service.Void(context.Background(), testPreparer, issued.ID, 2, "Supplier cancelled", "void-key"); !errors.Is(err, purchase.ErrPermission) {
			t.Fatalf("unauthorized void replay = %v", err)
		}
		reloaded, err := service.Get(context.Background(), testApprover, issued.ID)
		if err != nil || reloaded.Status != purchase.StatusVoid || reloaded.VoidedBy != testApprover.UserID || reloaded.VoidReason != "Supplier cancelled" || reloaded.VoidedAt.IsZero() {
			t.Fatalf("reloaded void = %+v, %v", reloaded, err)
		}
		events, err := store.AuditEvents(context.Background(), issued.CompanyID, issued.ID)
		if err != nil || len(events) != 3 || events[2].Reason != "Supplier cancelled" {
			t.Fatalf("void audit = %+v, %v", events, err)
		}
		if _, err := service.Void(context.Background(), testApprover, issued.ID, 3, "Supplier cancelled", "void-key-2"); !errors.Is(err, purchase.ErrInvalidTransition) {
			t.Fatalf("second void = %v", err)
		}
	})
}

func TestPurchaseCloseVoidPermissionsAndVersions(t *testing.T) {
	store := openTestStore(t)
	service := accounting.NewPurchases(store, purchaseClock{now: testTime}, &purchaseIDs{})
	issued := issuePurchaseForTransition(t, store, service, "permission-seed")
	if _, err := service.Close(context.Background(), testPreparer, issued.ID, 2, "Not allowed", "prep-close"); !errors.Is(err, purchase.ErrPermission) {
		t.Fatalf("preparer close = %v", err)
	}
	if _, err := service.Close(context.Background(), testApprover, issued.ID, 1, "Stale", "stale-close"); !errors.Is(err, purchase.ErrStaleVersion) {
		t.Fatalf("stale close = %v", err)
	}
	if _, err := service.Close(context.Background(), testApprover, issued.ID, 2, "", "empty-close"); err == nil {
		t.Fatal("empty close reason unexpectedly succeeded")
	}
	other := testApprover
	other.CompanyID = "company-b"
	if _, err := service.Void(context.Background(), other, issued.ID, 2, "Cross company", "cross-void"); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("cross-company void = %v", err)
	}
}

func TestPurchaseLifecycleReasonNormalization(t *testing.T) {
	store := openTestStore(t)
	service := accounting.NewPurchases(store, purchaseClock{now: testTime}, &purchaseIDs{})
	issued := issuePurchaseForTransition(t, store, service, "normalize-seed")
	closed, err := service.Close(context.Background(), testApprover, issued.ID, 2, "  Received in full  ", "normalize-key")
	if err != nil {
		t.Fatal(err)
	}
	if closed.CloseReason != "Received in full" {
		t.Fatalf("normalized close reason = %q", closed.CloseReason)
	}
	replayed, err := service.Close(context.Background(), testApprover, issued.ID, 2, "Received in full", "normalize-key")
	if err != nil || replayed.Version != closed.Version {
		t.Fatalf("normalized replay = %+v, %v", replayed, err)
	}
	events, err := store.AuditEvents(context.Background(), issued.CompanyID, issued.ID)
	if err != nil || len(events) != 3 || events[2].Reason != "Received in full" {
		t.Fatalf("normalized audit reason = %+v, %v", events, err)
	}
}
