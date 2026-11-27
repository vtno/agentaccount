package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"agentaccount/accounting"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/sales"
	"agentaccount/tax"
)

func TestReceiptBalanceMigrationBackfillsIssuedSnapshotsOnly(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "receipt-balance-upgrade.db")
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
		if entry.Name() == "021_sales_adjustments.sql" {
			break
		}
	}

	actor := party.Actor{UserID: "legacy-owner", CompanyID: "company-demo-th", Role: party.RoleOwner}
	if _, err := legacyDB.Exec(`INSERT INTO contacts (
		id, company_id, role, legal_name, display_name, tax_id, branch, address, email, phone, default_payment_terms, version, created_at, updated_at
	) VALUES ('legacy-receipt-customer', ?, 'customer', 'Legacy Receipt Customer', 'Legacy Receipt Customer', '0105559999999', '00000', 'Legacy address',
		'legacy-receipt@example.test', '020000000', '', 1, ?, ?)`, actor.CompanyID, timeString(testTime), timeString(testTime)); err != nil {
		t.Fatal(err)
	}
	quantity, err := money.ParseDecimal("2")
	if err != nil {
		t.Fatal(err)
	}
	issuer := sales.IssuerSnapshot{LegalName: "Legacy Issuer", Address: "Issuer address", TaxID: "0105551111111", Branch: "00000", Language: "th"}
	invoice, err := sales.New("legacy-balance-invoice", actor, sales.Draft{
		Type: sales.TypeInvoice, DocumentDate: testTime, Customer: sales.Customer{CustomerID: "legacy-receipt-customer", LegalName: "Legacy Receipt Customer"},
		WithholdingRate: 300,
		Lines:           []sales.Line{{Number: 1, Description: "Legacy service", Quantity: quantity, Unit: "job", UnitPrice: money.THB(100000), UnitPriceSet: true, VATTreatment: tax.VATExcluded, VATRate: 700, VATRateSet: true}},
	}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	if err := invoice.Issue(actor, 1, "INV-LEGACY-BALANCE", issuer, testTime); err != nil {
		t.Fatal(err)
	}
	selected := sales.PaymentSnapshot{
		AllocationID: "legacy-selected-allocation", PaymentID: "legacy-balance-payment", PaymentDate: invoice.DocumentDate,
		Method: "bank_transfer", PaymentReference: "LEGACY-PAYMENT", Cash: 9000, ConfirmedWithholding: 900, WithholdingReference: "LEGACY-WHT",
	}
	newReceipt := func(id string) (sales.Document, error) {
		return sales.NewReceipt(id, actor, sales.ReceiptDraft{
			SourceInvoiceID: invoice.ID, AllocationIDs: []string{selected.AllocationID}, DocumentDate: testTime,
		}, invoice, []sales.PaymentSnapshot{selected}, testTime)
	}
	receipt, err := newReceipt("legacy-balance-receipt")
	if err != nil {
		t.Fatal(err)
	}
	if err := receipt.IssueReceipt(actor, 1, "RC-LEGACY-BALANCE", issuer, sales.ReceiptBalanceSnapshot{}, testTime); err != nil {
		t.Fatal(err)
	}
	draft, err := newReceipt("legacy-balance-draft")
	if err != nil {
		t.Fatal(err)
	}

	tx, err := legacyDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := insertSale(ctx, tx, invoice); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO payments (
		id, company_id, revision, status, kind, direction, payment_date, method, payment_account_id, reference, cash_satang, idempotency_key, created_by, created_at
	) VALUES ('legacy-balance-payment', ?, 1, 'recorded', 'cash_payment', 'incoming', ?, 'bank_transfer', '', 'LEGACY-PAYMENT', 30000, 'legacy-payment-key', ?, ?)`,
		actor.CompanyID, dateString(testTime), actor.UserID, timeString(testTime)); err != nil {
		t.Fatal(err)
	}
	for _, allocation := range []struct {
		id          string
		index       int
		cash        int64
		withholding int64
	}{{"legacy-selected-allocation", 0, 10000, 1000}, {"legacy-unselected-allocation", 1, 20000, 2000}} {
		if _, err := tx.ExecContext(ctx, `INSERT INTO payment_allocations (
			id, company_id, payment_id, document_id, document_type, allocation_index, allocated_at, cash_satang, confirmed_withholding_satang, withholding_reference
		) VALUES (?, ?, 'legacy-balance-payment', ?, 'invoice', ?, ?, ?, ?, 'LEGACY-WHT')`,
			allocation.id, actor.CompanyID, invoice.ID, allocation.index, timeString(testTime), allocation.cash, allocation.withholding); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO payment_reversals (id, company_id, payment_id, actor_id, reversed_at, reason)
		VALUES ('legacy-partial-reversal', ?, 'legacy-balance-payment', ?, ?, 'Partial legacy reversal')`, actor.CompanyID, actor.UserID, timeString(testTime)); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO payment_reversal_allocations (
		company_id, payment_id, reversal_id, allocation_id, document_id, allocation_index, allocated_at, cash_satang, confirmed_withholding_satang, withholding_reference
	) VALUES (?, 'legacy-balance-payment', 'legacy-partial-reversal', 'legacy-selected-allocation', ?, 0, ?, -1000, -100, 'LEGACY-WHT')`,
		actor.CompanyID, invoice.ID, timeString(testTime)); err != nil {
		t.Fatal(err)
	}
	for _, record := range []sales.Document{receipt, draft} {
		if err := insertSale(ctx, tx, record); err != nil {
			t.Fatal(err)
		}
		if err := insertSaleConversionTx(ctx, tx, record, accounting.AuditEvent{ActorUserID: actor.UserID}); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := legacyDB.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	migrated, err := store.Sale(ctx, actor.CompanyID, receipt.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := sales.ReceiptBalanceSnapshot{OutstandingCash: 179000, OutstandingWithholding: 3100}
	if migrated.ReceiptBalance == nil || *migrated.ReceiptBalance != want {
		t.Fatalf("migrated balance = %+v, want %+v", migrated.ReceiptBalance, want)
	}
	migratedDraft, err := store.Sale(ctx, actor.CompanyID, draft.ID)
	if err != nil || migratedDraft.ReceiptBalance != nil {
		t.Fatalf("migrated draft balance = %+v, %v", migratedDraft.ReceiptBalance, err)
	}

	payments := accounting.NewIncomingPayments(store, paymentTestClock{testTime}, &paymentTestIDs{})
	if _, err := payments.Record(ctx, actor, incomingInput(invoice.ID, 1000, 0), "post-receipt-migration-payment"); err != nil {
		t.Fatal(err)
	}
	unchanged, err := store.Sale(ctx, actor.CompanyID, receipt.ID)
	if err != nil || unchanged.ReceiptBalance == nil || *unchanged.ReceiptBalance != want {
		t.Fatalf("migrated receipt balance changed with later payment = %+v, %v", unchanged.ReceiptBalance, err)
	}
}
