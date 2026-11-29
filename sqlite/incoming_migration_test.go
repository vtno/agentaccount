package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"agentaccount/money"
)

func TestIncomingPaymentMigrationPreservesOutgoingHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "incoming-payment-upgrade.db")
	legacyDB, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	legacyDB.SetMaxOpenConns(1)
	if _, err := legacyDB.Exec(`CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	entries, err := migrations.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() == "019_incoming_payments.sql" {
			break
		}
		script, err := migrations.ReadFile("migrations/" + entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := legacyDB.Exec(string(script)); err != nil {
			t.Fatalf("apply legacy migration %s: %v", entry.Name(), err)
		}
		if _, err := legacyDB.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (?, ?)`, entry.Name(), timeString(testTime)); err != nil {
			t.Fatal(err)
		}
	}
	record := legacyExpense(t, "legacy-approved-payment", 10000, 0)
	record.Status = "approved"
	insertLegacyExpense(t, legacyDB, record)
	if _, err := legacyDB.Exec(`INSERT INTO payments (id, company_id, revision, status, kind, direction, payment_date, method,
		reference, cash_satang, idempotency_key, created_by, created_at) VALUES
		('legacy-payment', 'company-a', 1, 'recorded', 'cash_payment', 'outgoing', '2026-11-14', 'bank_transfer', 'PAY-LEGACY', 1000, 'legacy-key', 'owner', ?)`, timeString(testTime)); err != nil {
		t.Fatal(err)
	}
	if _, err := legacyDB.Exec(`INSERT INTO payment_allocations (id, company_id, payment_id, document_id, allocation_index,
		allocated_at, cash_satang, confirmed_withholding_satang, withholding_reference) VALUES
		('legacy-allocation', 'company-a', 'legacy-payment', ?, 0, ?, 1000, 0, '')`, record.ID, timeString(testTime)); err != nil {
		t.Fatal(err)
	}
	if err := legacyDB.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	paymentRecord, err := store.Payment(context.Background(), "company-a", "legacy-payment")
	if err != nil || paymentRecord.Cash != money.THB(1000) || len(paymentRecord.Allocations) != 1 || paymentRecord.Allocations[0].Document.Type != "expense" {
		t.Fatalf("legacy payment = %+v, %v", paymentRecord, err)
	}
}
