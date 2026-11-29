package sqlite

import (
	"context"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/expense"
	"agentaccount/money"
)

func TestListFiltersSortingAndPagination(t *testing.T) {
	store := openTestStore(t)
	fixtures := []struct {
		id, party, project, date string
		status                   expense.Status
	}{
		{"exp-list-a", "party-alpha", "Project X", "2026-11-01", expense.StatusDraft},
		{"exp-list-b", "party-alpha", "Project Y", "2026-11-02", expense.StatusApproved},
		{"exp-list-c", "party-beta", "Project X", "2026-11-03", expense.StatusDraft},
		{"exp-list-d", "party-alpha", "Project X", "2026-11-04", expense.StatusApproved},
		{"exp-list-e", "party-alpha", "Project X", "2026-11-05", expense.StatusApproved},
	}
	for i, fixture := range fixtures {
		record := makeExpense(t, fixture.id, testPreparer)
		record.Lines[0].UnitPrice = money.THB(int64(10000 * (i + 1)))
		record.Supplier.SupplierID = fixture.party
		record.Supplier.LegalName = fixture.party + " Limited"
		record.Project = fixture.project
		record.DocumentDate, _ = time.Parse("2006-01-02", fixture.date)
		record.Status = fixture.status
		createRecord(t, store, record, accounting.Idempotency{})
	}
	page, err := store.ListExpenses(context.Background(), "company-a", accounting.ExpenseFilter{Sort: "document_date_asc", Page: 1, PageSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	assertPageIDs(t, page, 5, 3, "exp-list-a", "exp-list-b")
	page, err = store.ListExpenses(context.Background(), "company-a", accounting.ExpenseFilter{Sort: "document_date_asc", Page: 3, PageSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	assertPageIDs(t, page, 5, 3, "exp-list-e")
	page, err = store.ListExpenses(context.Background(), "company-a", accounting.ExpenseFilter{Party: "party-alpha", Project: "Project X", Sort: "document_date_desc", Page: 1, PageSize: 20})
	if err != nil {
		t.Fatal(err)
	}
	assertPageIDs(t, page, 3, 1, "exp-list-e", "exp-list-d", "exp-list-a")
	approved := expense.StatusApproved
	from := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)
	page, err = store.ListExpenses(context.Background(), "company-a", accounting.ExpenseFilter{Status: &approved, From: &from, To: &to, Sort: "gross_desc", Page: 1, PageSize: 20})
	if err != nil {
		t.Fatal(err)
	}
	assertPageIDs(t, page, 2, 1, "exp-list-d", "exp-list-b")
	page, err = store.ListExpenses(context.Background(), "company-a", accounting.ExpenseFilter{Query: "Project Y", Page: 1, PageSize: 20})
	if err != nil {
		t.Fatal(err)
	}
	assertPageIDs(t, page, 1, 1, "exp-list-b")
	report, err := store.ApprovedTotal(context.Background(), "company-a", accounting.ExpenseFilter{Party: "party-alpha", Project: "Project X"})
	if err != nil || report.Count != 2 {
		t.Fatalf("party/project approved total = %+v, %v", report, err)
	}
	report, err = store.ApprovedTotal(context.Background(), "company-a", accounting.ExpenseFilter{Query: "Project Y"})
	if err != nil || report.Count != 1 {
		t.Fatalf("query approved total = %+v, %v", report, err)
	}
	draft := expense.StatusDraft
	report, err = store.ApprovedTotal(context.Background(), "company-a", accounting.ExpenseFilter{Status: &draft})
	if err != nil || report.Count != 0 || report.Totals.Gross != 0 {
		t.Fatalf("draft-filtered approved total = %+v, %v", report, err)
	}
}

func assertPageIDs(t *testing.T, page accounting.ExpensePage, total, pages int, ids ...string) {
	t.Helper()
	if page.Total != total || page.TotalPages != pages || len(page.Expenses) != len(ids) {
		t.Fatalf("page metadata/length = %+v, want total=%d pages=%d ids=%v", page, total, pages, ids)
	}
	for i, id := range ids {
		if page.Expenses[i].ID != id {
			t.Errorf("record %d = %s, want %s", i, page.Expenses[i].ID, id)
		}
	}
}

func TestListRejectsNoCrossCompanyPartyMatches(t *testing.T) {
	store := openTestStore(t)
	record := makeExpense(t, "exp-list-isolation", testPreparer)
	createRecord(t, store, record, accounting.Idempotency{})
	page, err := store.ListExpenses(context.Background(), "company-b", accounting.ExpenseFilter{Party: record.Supplier.SupplierID})
	if err != nil || page.Total != 0 {
		t.Fatalf("cross-company party filter = %+v, %v", page, err)
	}
}
