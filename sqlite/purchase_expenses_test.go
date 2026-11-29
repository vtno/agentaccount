package sqlite

import (
	"context"
	"testing"
	"time"

	"agentaccount/party"
	"agentaccount/purchase"
)

func TestExpensesForPurchaseReturnsEveryBillInDateAndIDOrder(t *testing.T) {
	store := openTestStore(t)
	order := createLinkedPurchase(t, store, testPreparer, purchase.StatusIssued)
	service := expenseServiceWithPurchase(store)
	for i := 0; i < 105; i++ {
		input := sqliteDraft()
		input.Supplier = order.Supplier
		input.PurchaseOrderID = order.ID
		input.DocumentDate = time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)
		if i == 104 {
			input.DocumentDate = time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC)
		}
		if _, err := service.Create(context.Background(), testPreparer, input, ""); err != nil {
			t.Fatal(err)
		}
	}
	bills, err := service.ForPurchase(context.Background(), testPreparer, order.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(bills) != 105 {
		t.Fatalf("linked bill count = %d, want 105", len(bills))
	}
	if bills[0].DocumentDate.Format("2006-01-02") != "2026-11-13" {
		t.Fatalf("first linked bill = %+v", bills[0])
	}
	for i := 1; i < len(bills); i++ {
		previous, current := bills[i-1], bills[i]
		if current.DocumentDate.Before(previous.DocumentDate) || current.DocumentDate.Equal(previous.DocumentDate) && current.ID <= previous.ID {
			t.Fatalf("linked bills out of order at %d: %+v then %+v", i, previous, current)
		}
	}
	other := party.Actor{UserID: "other", CompanyID: "other-company", Role: party.RolePreparer}
	otherBills, err := service.ForPurchase(context.Background(), other, order.ID)
	if err != nil || len(otherBills) != 0 {
		t.Fatalf("cross-company linked bills = %+v, %v", otherBills, err)
	}
}
