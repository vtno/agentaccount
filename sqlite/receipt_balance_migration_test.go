package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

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
	quantity, err := money.ParseDecimal("1")
	if err != nil {
		t.Fatal(err)
	}
	issuer := sales.IssuerSnapshot{LegalName: "Legacy Issuer", Address: "Issuer address", TaxID: "0105551111111", Branch: "00000", Language: "th"}
	receiptIssuedAt := time.Date(2026, time.January, 2, 0, 0, 0, 0, time.UTC)
	invoiceDate := receiptIssuedAt.AddDate(0, 0, -1)
	invoice, err := sales.New("legacy-balance-invoice", actor, sales.Draft{
		Type: sales.TypeInvoice, DocumentDate: invoiceDate, Customer: sales.Customer{CustomerID: "legacy-receipt-customer", LegalName: "Legacy Receipt Customer"},
		WithholdingRate: 300,
		Lines:           []sales.Line{{Number: 1, Description: "Legacy service", Quantity: quantity, Unit: "job", UnitPrice: money.THB(100000), UnitPriceSet: true, VATTreatment: tax.VATExcluded, VATRate: 700, VATRateSet: true}},
	}, invoiceDate)
	if err != nil {
		t.Fatal(err)
	}
	if err := invoice.Issue(actor, 1, "INV-LEGACY-BALANCE", issuer, invoiceDate); err != nil {
		t.Fatal(err)
	}
	preIssuancePaymentAt := receiptIssuedAt.Add(-5 * time.Hour)
	preReversedPaymentAt := receiptIssuedAt.Add(-4 * time.Hour)
	preIssuanceReversalAt := receiptIssuedAt.Add(-3 * time.Hour)
	atReversalPaymentAt := receiptIssuedAt.Add(-2 * time.Hour)
	postIssuanceReversalAt := receiptIssuedAt.Add(time.Hour)
	postIssuancePaymentAt := receiptIssuedAt.Add(2 * time.Hour)
	selected := sales.PaymentSnapshot{
		AllocationID: "legacy-at-issuance-allocation", PaymentID: "legacy-at-issuance-payment", PaymentDate: invoice.DocumentDate,
		Method: "bank_transfer", PaymentReference: "legacy-at-issuance-payment-reference", Cash: 5000, ConfirmedWithholding: 200, WithholdingReference: "LEGACY-WHT",
	}
	newReceipt := func(id string) (sales.Document, error) {
		return sales.NewReceipt(id, actor, sales.ReceiptDraft{
			SourceInvoiceID: invoice.ID, AllocationIDs: []string{selected.AllocationID}, DocumentDate: receiptIssuedAt,
		}, invoice, []sales.PaymentSnapshot{selected}, receiptIssuedAt.Add(-time.Minute))
	}
	receipt, err := newReceipt("legacy-balance-receipt")
	if err != nil {
		t.Fatal(err)
	}
	if err := receipt.IssueReceipt(actor, 1, "RC-LEGACY-BALANCE", issuer, sales.ReceiptBalanceSnapshot{}, receiptIssuedAt); err != nil {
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
	type legacyAllocation struct {
		id          string
		cash        int64
		withholding int64
	}
	insertPayment := func(paymentID string, allocatedAt time.Time, allocations []legacyAllocation) {
		t.Helper()
		var cash int64
		for _, allocation := range allocations {
			cash += allocation.cash
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO payments (
			id, company_id, revision, status, kind, direction, payment_date, method, payment_account_id, reference, cash_satang, idempotency_key, created_by, created_at
		) VALUES (?, ?, 1, 'recorded', 'cash_payment', 'incoming', ?, 'bank_transfer', '', ?, ?, ?, ?, ?)`,
			paymentID, actor.CompanyID, dateString(invoiceDate), paymentID+"-reference", cash, paymentID+"-key", actor.UserID, timeString(allocatedAt)); err != nil {
			t.Fatal(err)
		}
		for i, allocation := range allocations {
			if _, err := tx.ExecContext(ctx, `INSERT INTO payment_allocations (
				id, company_id, payment_id, document_id, document_type, allocation_index, allocated_at, cash_satang, confirmed_withholding_satang, withholding_reference
			) VALUES (?, ?, ?, ?, 'invoice', ?, ?, ?, ?, 'LEGACY-WHT')`,
				allocation.id, actor.CompanyID, paymentID, invoice.ID, i, timeString(allocatedAt), allocation.cash, allocation.withholding); err != nil {
				t.Fatal(err)
			}
		}
	}
	insertReversal := func(reversalID, paymentID string, reversedAt, originalAllocatedAt time.Time, allocations []legacyAllocation) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, `INSERT INTO payment_reversals (id, company_id, payment_id, actor_id, reversed_at, reason)
			VALUES (?, ?, ?, ?, ?, 'Legacy reversal')`, reversalID, actor.CompanyID, paymentID, actor.UserID, timeString(reversedAt)); err != nil {
			t.Fatal(err)
		}
		for i, allocation := range allocations {
			if _, err := tx.ExecContext(ctx, `INSERT INTO payment_reversal_allocations (
				company_id, payment_id, reversal_id, allocation_id, document_id, allocation_index, allocated_at, cash_satang, confirmed_withholding_satang, withholding_reference
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'LEGACY-WHT')`,
				actor.CompanyID, paymentID, reversalID, allocation.id, invoice.ID, i, timeString(originalAllocatedAt), -allocation.cash, -allocation.withholding); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE payments SET revision = 2, status = 'reversed' WHERE company_id = ? AND id = ?`, actor.CompanyID, paymentID); err != nil {
			t.Fatal(err)
		}
	}
	preIssuanceAllocations := []legacyAllocation{{id: "legacy-selected-allocation", cash: 15000, withholding: 400}, {id: "legacy-unselected-allocation", cash: 25000, withholding: 600}}
	preReversedAllocations := []legacyAllocation{{id: "legacy-pre-reversed-allocation", cash: 10000, withholding: 500}}
	atReversalAllocations := []legacyAllocation{{id: "legacy-at-reversal-allocation", cash: 3000, withholding: 100}}
	insertPayment("legacy-pre-issuance-payment", preIssuancePaymentAt, preIssuanceAllocations)
	insertPayment("legacy-pre-reversed-payment", preReversedPaymentAt, preReversedAllocations)
	insertReversal("legacy-pre-issuance-reversal", "legacy-pre-reversed-payment", preIssuanceReversalAt, preReversedPaymentAt, preReversedAllocations)
	insertPayment("legacy-at-issuance-payment", receiptIssuedAt, []legacyAllocation{{id: "legacy-at-issuance-allocation", cash: 5000, withholding: 200}})
	insertPayment("legacy-at-reversal-payment", atReversalPaymentAt, atReversalAllocations)
	insertReversal("legacy-at-issuance-reversal", "legacy-at-reversal-payment", receiptIssuedAt, atReversalPaymentAt, atReversalAllocations)
	insertReversal("legacy-post-issuance-reversal", "legacy-pre-issuance-payment", postIssuanceReversalAt, preIssuancePaymentAt, preIssuanceAllocations)
	insertPayment("legacy-post-issuance-payment", postIssuancePaymentAt, []legacyAllocation{{id: "legacy-post-issuance-allocation", cash: 64000, withholding: 2000}})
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
	want := sales.ReceiptBalanceSnapshot{OutstandingCash: 59000, OutstandingWithholding: 1800}
	if migrated.ReceiptBalance == nil || *migrated.ReceiptBalance != want {
		t.Fatalf("migrated balance = %+v, want %+v", migrated.ReceiptBalance, want)
	}
	migratedDraft, err := store.Sale(ctx, actor.CompanyID, draft.ID)
	if err != nil || migratedDraft.ReceiptBalance != nil {
		t.Fatalf("migrated draft balance = %+v, %v", migratedDraft.ReceiptBalance, err)
	}

	payments := accounting.NewIncomingPayments(store, paymentTestClock{receiptIssuedAt.Add(3 * time.Hour)}, &paymentTestIDs{})
	if _, err := payments.Record(ctx, actor, incomingInput(invoice.ID, 1000, 0), "post-receipt-migration-payment"); err != nil {
		t.Fatal(err)
	}
	unchanged, err := store.Sale(ctx, actor.CompanyID, receipt.ID)
	if err != nil || unchanged.ReceiptBalance == nil || *unchanged.ReceiptBalance != want {
		t.Fatalf("migrated receipt balance changed with later payment = %+v, %v", unchanged.ReceiptBalance, err)
	}
}
