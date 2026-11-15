package expense_test

import (
	"errors"
	"testing"
	"time"

	"agentaccount/expense"
	"agentaccount/money"
	"agentaccount/party"
)

func TestPartialDraftsSaveAndPreviewButCannotSubmit(t *testing.T) {
	t.Parallel()
	input := expense.Draft{Lines: []expense.Line{{Number: 1, Description: "Incomplete line"}}}
	record, err := expense.New("exp-partial", preparer, input, fixedNow)
	if err != nil {
		t.Fatalf("save partial draft: %v", err)
	}
	if !record.DocumentDate.IsZero() {
		t.Fatal("empty document date did not remain empty")
	}
	totals, err := record.Totals()
	if err != nil || totals.Gross != money.THB(0) {
		t.Fatalf("partial totals = %+v, %v", totals, err)
	}
	if err := record.Submit(preparer, 1, fixedNow); !errors.Is(err, expense.ErrInvalid) {
		t.Fatalf("partial submission error = %v", err)
	}
}

func TestEmptyDraftIsValid(t *testing.T) {
	t.Parallel()
	record, err := expense.New("exp-empty", party.Actor{UserID: "prep", CompanyID: "company-demo", Role: party.RolePreparer}, expense.Draft{}, time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(record.Lines) != 0 {
		t.Fatal("empty draft gained lines")
	}
}
