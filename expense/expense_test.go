package expense_test

import (
	"errors"
	"testing"
	"time"

	"agentaccount/expense"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/tax"
)

var (
	preparer = party.Actor{UserID: "user-preparer", CompanyID: "company-demo", Role: party.RolePreparer}
	approver = party.Actor{UserID: "user-approver", CompanyID: "company-demo", Role: party.RoleApprover}
	fixedNow = time.Date(2026, 11, 15, 9, 30, 0, 0, time.UTC)
)

func draft(t *testing.T) expense.Draft {
	t.Helper()
	quantity, err := money.ParseDecimal("2")
	if err != nil {
		t.Fatal(err)
	}
	unitQuantity, err := money.ParseDecimal("1")
	if err != nil {
		t.Fatal(err)
	}
	return expense.Draft{
		Supplier:               party.SupplierSnapshot{SupplierID: "sup-001", LegalName: "บริษัท ตัวอย่าง จำกัด", TaxID: "0105550000000", Branch: "00000"},
		DocumentDate:           time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC),
		SupplierDocumentNumber: "BILL-042",
		Project:                "Office renovation",
		WithholdingRate:        tax.MustRate("3"),
		Lines: []expense.Line{
			{Number: 1, Description: "Software subscription", CategoryCode: "SOFTWARE", CategoryName: "Software", Quantity: quantity, Unit: "month", UnitPrice: money.THB(50000), VATTreatment: tax.VATExcluded, VATRate: tax.MustRate("7")},
			{Number: 2, Description: "ค่าจัดส่ง", CategoryCode: "DELIVERY", CategoryName: "Delivery", Quantity: unitQuantity, Unit: "trip", UnitPrice: money.THB(10000), Discount: money.THB(1000), VATTreatment: tax.VATNone, VATRate: tax.MustRate("0"), VATRateSet: true},
		},
	}
}

func newExpense(t *testing.T) expense.Expense {
	t.Helper()
	e, err := expense.New("exp-001", preparer, draft(t), fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestExactMultiLineTotals(t *testing.T) {
	t.Parallel()
	e := newExpense(t)
	got, err := e.Totals()
	if err != nil {
		t.Fatal(err)
	}
	assertMoney(t, "subtotal", got.Subtotal, 110000)
	assertMoney(t, "discount", got.Discount, 1000)
	assertMoney(t, "base", got.TaxableBase, 109000)
	assertMoney(t, "VAT", got.VAT, 7000)
	assertMoney(t, "gross", got.Gross, 116000)
	assertMoney(t, "withholding", got.Withholding, 3270)
	assertMoney(t, "net", got.Net, 112730)
}

func TestLifecycleAndSelfApproval(t *testing.T) {
	t.Parallel()
	e := newExpense(t)
	if err := e.Submit(preparer, 1, fixedNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	selfApprover := approver
	selfApprover.UserID = preparer.UserID
	if err := e.Approve(selfApprover, 2, fixedNow.Add(2*time.Minute)); !errors.Is(err, expense.ErrSelfApproval) {
		t.Fatalf("self-approval error = %v", err)
	}
	if err := e.Approve(approver, 2, fixedNow.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if e.Status != expense.StatusApproved || e.ApprovedBy != approver.UserID || e.Version != 3 {
		t.Fatalf("approved expense has incorrect metadata: %+v", e)
	}
	if err := e.Edit(preparer, 3, draft(t), fixedNow); !errors.Is(err, expense.ErrInvalidTransition) {
		t.Fatalf("approved edit error = %v", err)
	}
}

func TestRejectionRequiresReasonAndEditReturnsToDraft(t *testing.T) {
	t.Parallel()
	e := newExpense(t)
	if err := e.Submit(preparer, 1, fixedNow); err != nil {
		t.Fatal(err)
	}
	if err := e.Reject(approver, 2, " ", fixedNow); !errors.Is(err, expense.ErrInvalid) {
		t.Fatalf("blank rejection error = %v", err)
	}
	if err := e.Reject(approver, 2, "Please add the supplier tax invoice number", fixedNow); err != nil {
		t.Fatal(err)
	}
	if err := e.Edit(preparer, 3, draft(t), fixedNow); err != nil {
		t.Fatal(err)
	}
	if e.Status != expense.StatusDraft || e.Version != 4 {
		t.Fatalf("rejected edit did not return to draft: %+v", e)
	}
}

func TestOptimisticVersionAndSubmissionValidation(t *testing.T) {
	t.Parallel()
	e := newExpense(t)
	if err := e.Submit(preparer, 0, fixedNow); !errors.Is(err, expense.ErrStaleVersion) {
		t.Fatalf("stale version error = %v", err)
	}
	input := draft(t)
	input.SupplierDocumentNumber = ""
	e, err := expense.New("exp-002", preparer, input, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Submit(preparer, 1, fixedNow); !errors.Is(err, expense.ErrInvalid) {
		t.Fatalf("missing document number error = %v", err)
	}
}

func TestAgentContextDoesNotGrantPermission(t *testing.T) {
	t.Parallel()
	agent := preparer
	agent.AgentID = "agent-session"
	input := draft(t)
	if _, err := expense.New("exp-agent", agent, input, fixedNow); err != nil {
		t.Fatalf("authorized agent could not prepare: %v", err)
	}
	agent.Role = party.RoleApprover
	if _, err := expense.New("exp-agent-2", agent, input, fixedNow); !errors.Is(err, expense.ErrPermission) {
		t.Fatalf("approver agent created expense: %v", err)
	}
}

func assertMoney(t *testing.T, name string, got money.Money, satang int64) {
	t.Helper()
	if got.Satang() != satang {
		t.Errorf("%s = %s, want %d satang", name, got, satang)
	}
}

func TestLineNumbersMustBeStableAndUnique(t *testing.T) {
	t.Parallel()
	input := draft(t)
	input.Lines[1].Number = 1
	if _, err := expense.New("exp-duplicate-line", preparer, input, fixedNow); !errors.Is(err, expense.ErrInvalid) {
		t.Fatalf("duplicate line number error = %v", err)
	}
}
