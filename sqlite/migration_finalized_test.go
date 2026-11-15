package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"agentaccount/accounting"
	"agentaccount/expense"
)

func TestFinancialPresenceMigrationPreservesFinalizedZeroHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schema-002-finalized.db")
	legacyDB, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	legacyDB.SetMaxOpenConns(1)
	if _, err := legacyDB.Exec(`CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"001_expenses.sql", "002_audit_material.sql"} {
		script, err := migrations.ReadFile("migrations/" + version)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := legacyDB.Exec(string(script)); err != nil {
			t.Fatal(err)
		}
		if _, err := legacyDB.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (?, ?)`, version, testTime); err != nil {
			t.Fatal(err)
		}
	}
	for _, status := range []expense.Status{expense.StatusSubmitted, expense.StatusApproved} {
		record := legacyExpense(t, "legacy-"+string(status)+"-zero", 0, 0)
		record.Status = status
		insertLegacyExpense(t, legacyDB, record)
	}
	if err := legacyDB.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, status := range []expense.Status{expense.StatusSubmitted, expense.StatusApproved} {
		id := "legacy-" + string(status) + "-zero"
		record, err := store.Expense(context.Background(), "company-a", id)
		if err != nil {
			t.Fatal(err)
		}
		if record.Status != status || record.Version != 1 {
			t.Fatalf("finalized history changed: %+v", record)
		}
		if !record.Lines[0].UnitPriceSet || !record.Lines[0].VATRateSet || !record.Lines[0].Complete() {
			t.Fatalf("finalized zero line was omitted: %+v", record.Lines[0])
		}
		lineTotals, err := record.LineTotals()
		if err != nil || len(lineTotals) != 2 {
			t.Fatalf("finalized line totals = %+v, %v", lineTotals, err)
		}
		detailTotals, err := record.Totals()
		if err != nil {
			t.Fatal(err)
		}
		if status == expense.StatusApproved {
			report, err := store.ApprovedTotal(context.Background(), "company-a", accounting.ExpenseFilter{Query: id})
			if err != nil || report.Count != 1 || report.Totals != detailTotals {
				t.Fatalf("detail/report totals disagree: detail=%+v report=%+v err=%v", detailTotals, report, err)
			}
			if err := record.Edit(testPreparer, 1, sqliteDraft(), testTime); !errors.Is(err, expense.ErrInvalidTransition) {
				t.Fatalf("approved history became editable: %v", err)
			}
		}
	}
}
