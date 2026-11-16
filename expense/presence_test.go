package expense_test

import (
	"errors"
	"testing"

	"agentaccount/expense"
	"agentaccount/tax"
)

func TestUnpricedLineCannotRideAlongToApproval(t *testing.T) {
	t.Parallel()
	input := draft(t)
	input.Lines = append(input.Lines, expense.Line{Number: 3, Description: "Unpriced service", CategoryCode: "SERVICES", CategoryName: "Services",
		Quantity: input.Lines[0].Quantity, Unit: "job", VATTreatment: tax.VATExcluded})
	record, err := expense.New("exp-unpriced", preparer, input, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := record.Submit(preparer, 1, fixedNow); !errors.Is(err, expense.ErrInvalid) {
		t.Fatalf("unpriced submission error = %v", err)
	}
	if err := record.Approve(approver, 1, fixedNow); !errors.Is(err, expense.ErrInvalidTransition) {
		t.Fatalf("unpriced approval error = %v", err)
	}
	input.Lines[2].UnitPriceSet = true
	input.Lines[2].VATRateSet = true
	if err := record.Edit(preparer, 1, input, fixedNow); err != nil {
		t.Fatal(err)
	}
	if err := record.Submit(preparer, 2, fixedNow); err != nil {
		t.Fatalf("explicit zero submission: %v", err)
	}
	if err := record.Approve(approver, 3, fixedNow); err != nil {
		t.Fatalf("explicit zero approval: %v", err)
	}
}

func TestCategoryRequirementAndErrorCompatibility(t *testing.T) {
	t.Parallel()
	input := draft(t)
	input.Lines = input.Lines[:1]
	input.Lines[0].CategoryCode = ""
	record, err := expense.New("exp-category", preparer, input, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	totals, err := record.Totals()
	if err != nil || totals.Gross != 0 {
		t.Fatalf("uncategorized partial totals = %+v, %v", totals, err)
	}
	_, err = input.Lines[0].Calculate()
	if !errors.Is(err, expense.ErrInvalid) {
		t.Fatalf("category error = %v, want invalid expense", err)
	}
	var validation *expense.ValidationError
	if !errors.As(err, &validation) || validation.Line != 0 || validation.Field != "category" {
		t.Fatalf("category validation = %+v, %v", validation, err)
	}
	const want = "lines[0].category: invalid expense: category is required"
	if err.Error() != want {
		t.Fatalf("category error = %q, want %q", err, want)
	}
}
