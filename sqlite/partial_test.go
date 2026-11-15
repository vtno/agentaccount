package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/expense"
)

func TestPartialDraftRoundTrip(t *testing.T) {
	store := openTestStore(t)
	record, err := expense.New("exp-partial-roundtrip", testPreparer, expense.Draft{
		Lines: []expense.Line{{Number: 1, Description: "Description only"}},
	}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	createRecord(t, store, record, accounting.Idempotency{})
	got, err := store.Expense(context.Background(), record.CompanyID, record.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.DocumentDate.Equal(time.Time{}) || len(got.Lines) != 1 || got.Lines[0].Description != "Description only" {
		t.Fatalf("partial round trip mismatch: %+v", got)
	}
	totals, err := got.Totals()
	if err != nil || totals.Gross.Satang() != 0 {
		t.Fatalf("unexpected partial totals: %+v, %v", totals, err)
	}
	if err := got.Submit(testPreparer, 1, testTime); !errors.Is(err, expense.ErrInvalid) {
		t.Fatalf("partial submission error = %v", err)
	}
}

func TestEmptyDraftRoundTrip(t *testing.T) {
	store := openTestStore(t)
	record, err := expense.New("exp-empty-roundtrip", testPreparer, expense.Draft{}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	createRecord(t, store, record, accounting.Idempotency{})
	got, err := store.Expense(context.Background(), record.CompanyID, record.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.DocumentDate.IsZero() || len(got.Lines) != 0 {
		t.Fatalf("empty round trip mismatch: %+v", got)
	}
}
