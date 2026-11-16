package sqlite

import (
	"context"
	"errors"
	"testing"

	"agentaccount/accounting"
	"agentaccount/party"
)

func TestPaymentCommandsRequirePaymentCapability(t *testing.T) {
	store := openTestStore(t)
	cashExpense := approvedPaymentExpense(t, store, "exp-auth-cash", "company-a", "0")
	withholdingExpense := approvedPaymentExpense(t, store, "exp-auth-withholding", "company-a", "100")
	service := newPaymentService(store)
	cashInput := supplierPaymentInput(cashExpense.ID, 1000, 0)
	withholdingInput := supplierPaymentInput(withholdingExpense.ID, 0, 35000)
	withholdingInput.Method = ""

	denied := []party.Actor{
		{UserID: "preparer", CompanyID: "company-a", Role: party.RolePreparer},
		{UserID: "arbitrary", CompanyID: "company-a", Role: party.Role("accountant")},
		{Role: party.RoleOwner},
	}
	for _, actor := range denied {
		if _, err := service.RecordCash(context.Background(), actor, cashInput, "denied-cash"); !errors.Is(err, accounting.ErrPaymentPermission) {
			t.Fatalf("RecordCash actor %+v error = %v", actor, err)
		}
		if _, err := service.RecordWithholding(context.Background(), actor, withholdingInput, "denied-withholding"); !errors.Is(err, accounting.ErrPaymentPermission) {
			t.Fatalf("RecordWithholding actor %+v error = %v", actor, err)
		}
		if _, err := service.Reverse(context.Background(), actor, "missing-payment", "Denied", "denied-reverse"); !errors.Is(err, accounting.ErrPaymentPermission) {
			t.Fatalf("Reverse actor %+v error = %v", actor, err)
		}
	}
	var paymentCount int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM payments`).Scan(&paymentCount); err != nil || paymentCount != 0 {
		t.Fatalf("denied commands persisted payments: count=%d err=%v", paymentCount, err)
	}

	recorded, err := service.RecordCash(context.Background(), testApprover, cashInput, "authorized-cash")
	if err != nil {
		t.Fatalf("approver RecordCash: %v", err)
	}
	if _, err := service.RecordCash(context.Background(), denied[0], cashInput, "authorized-cash"); !errors.Is(err, accounting.ErrPaymentPermission) {
		t.Fatalf("denied RecordCash replay error = %v", err)
	}
	owner := party.Actor{UserID: "owner", CompanyID: "company-a", Role: party.RoleOwner}
	withheld, err := service.RecordWithholding(context.Background(), owner, withholdingInput, "authorized-withholding")
	if err != nil {
		t.Fatalf("owner RecordWithholding: %v", err)
	}
	if _, err := service.RecordWithholding(context.Background(), denied[2], withholdingInput, "authorized-withholding"); !errors.Is(err, accounting.ErrPaymentPermission) {
		t.Fatalf("denied withholding replay error = %v", err)
	}
	if _, err := service.Reverse(context.Background(), owner, recorded.ID, "Incorrect transfer", "authorized-reverse"); err != nil {
		t.Fatalf("owner Reverse: %v", err)
	}
	if _, err := service.Reverse(context.Background(), denied[1], recorded.ID, "Incorrect transfer", "authorized-reverse"); !errors.Is(err, accounting.ErrPaymentPermission) {
		t.Fatalf("denied Reverse replay error = %v", err)
	}
	if withheld.Kind != "withholding_settlement" {
		t.Fatalf("owner withholding result = %+v", withheld)
	}
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM payments`).Scan(&paymentCount); err != nil || paymentCount != 2 {
		t.Fatalf("authorized payment count = %d, %v", paymentCount, err)
	}
}
