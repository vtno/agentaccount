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

type receiptTimestampPayment struct {
	id          string
	allocatedAt string
	reversedAt  string
	cash        int64
	withholding int64
	selected    bool
}

func TestReceiptBalanceMigrationRFC3339NanoChronology(t *testing.T) {
	tests := []struct {
		name     string
		issuedAt string
		payments []receiptTimestampPayment
		want     sales.ReceiptBalanceSnapshot
	}{
		{
			name:     "payment whole second before fractional issuance",
			issuedAt: "2026-01-02T00:00:00.5Z",
			payments: []receiptTimestampPayment{
				{id: "pre", allocatedAt: "2026-01-02T00:00:00Z", cash: 40000, withholding: 1000, selected: true},
				{id: "post", allocatedAt: "2026-01-02T00:00:01Z", cash: 64000, withholding: 2000},
			},
			want: sales.ReceiptBalanceSnapshot{OutstandingCash: 64000, OutstandingWithholding: 2000},
		},
		{
			name:     "payment equal whole and padded fractional instants",
			issuedAt: "2026-01-02T00:00:00.000000000Z",
			payments: []receiptTimestampPayment{
				{id: "equal", allocatedAt: "2026-01-02T00:00:00Z", cash: 40000, withholding: 1000, selected: true},
			},
			want: sales.ReceiptBalanceSnapshot{OutstandingCash: 64000, OutstandingWithholding: 2000},
		},
		{
			name:     "payment one nanosecond after issuance",
			issuedAt: "2026-01-02T00:00:00.5Z",
			payments: []receiptTimestampPayment{
				{id: "selected", allocatedAt: "2026-01-01T23:59:59Z", cash: 1000, selected: true},
				{id: "post", allocatedAt: "2026-01-02T00:00:00.500000001Z", cash: 40000, withholding: 1000},
			},
			want: sales.ReceiptBalanceSnapshot{OutstandingCash: 103000, OutstandingWithholding: 3000},
		},
		{
			name:     "reversal whole second before fractional issuance",
			issuedAt: "2026-01-02T00:00:00.5Z",
			payments: []receiptTimestampPayment{
				{id: "selected", allocatedAt: "2026-01-01T23:59:59Z", cash: 1000, selected: true},
				{id: "reversed", allocatedAt: "2026-01-01T23:59:59.999999999Z", reversedAt: "2026-01-02T00:00:00Z", cash: 40000, withholding: 1000},
			},
			want: sales.ReceiptBalanceSnapshot{OutstandingCash: 103000, OutstandingWithholding: 3000},
		},
		{
			name:     "reversal equal whole and padded fractional instants",
			issuedAt: "2026-01-02T00:00:00.000000000Z",
			payments: []receiptTimestampPayment{
				{id: "selected", allocatedAt: "2026-01-01T23:59:59Z", cash: 1000, selected: true},
				{id: "reversed", allocatedAt: "2026-01-01T23:59:59.999999999Z", reversedAt: "2026-01-02T00:00:00Z", cash: 40000, withholding: 1000},
			},
			want: sales.ReceiptBalanceSnapshot{OutstandingCash: 103000, OutstandingWithholding: 3000},
		},
		{
			name:     "reversal one nanosecond after issuance",
			issuedAt: "2026-01-02T00:00:00.5Z",
			payments: []receiptTimestampPayment{
				{id: "selected", allocatedAt: "2026-01-01T23:59:59Z", cash: 1000, selected: true},
				{id: "reversed", allocatedAt: "2026-01-02T00:00:00.25Z", reversedAt: "2026-01-02T00:00:00.500000001Z", cash: 40000, withholding: 1000},
			},
			want: sales.ReceiptBalanceSnapshot{OutstandingCash: 63000, OutstandingWithholding: 2000},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			legacyDB, path, actor := openReceiptTimestampLegacyDB(t)
			issuedAt, err := time.Parse(time.RFC3339Nano, test.issuedAt)
			if err != nil {
				t.Fatal(err)
			}
			tx, err := legacyDB.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			invoice := insertReceiptTimestampInvoice(t, ctx, tx, actor, issuedAt.AddDate(0, 0, -1))
			var selected sales.PaymentSnapshot
			for _, payment := range test.payments {
				insertReceiptTimestampPayment(t, ctx, tx, actor, invoice, payment)
				if payment.selected {
					selected = sales.PaymentSnapshot{
						AllocationID: payment.id + "-allocation", PaymentID: payment.id, PaymentDate: invoice.DocumentDate,
						Method: "bank_transfer", PaymentReference: payment.id + "-reference", Cash: money.THB(payment.cash),
						ConfirmedWithholding: money.THB(payment.withholding), WithholdingReference: "LEGACY-WHT",
					}
				}
			}
			if selected.AllocationID == "" {
				t.Fatal("fixture has no selected payment")
			}
			receipt, err := sales.NewReceipt("timestamp-receipt", actor, sales.ReceiptDraft{
				SourceInvoiceID: invoice.ID, AllocationIDs: []string{selected.AllocationID}, DocumentDate: issuedAt,
			}, invoice, []sales.PaymentSnapshot{selected}, issuedAt.Add(-time.Nanosecond))
			if err != nil {
				t.Fatal(err)
			}
			issuer := sales.IssuerSnapshot{LegalName: "Legacy Issuer", Address: "Issuer address", TaxID: "0105551111111", Branch: "00000", Language: "th"}
			if err := receipt.IssueReceipt(actor, 1, "RC-TIMESTAMP", issuer, sales.ReceiptBalanceSnapshot{}, issuedAt); err != nil {
				t.Fatal(err)
			}
			if err := insertSale(ctx, tx, receipt); err != nil {
				t.Fatal(err)
			}
			if err := insertSaleConversionTx(ctx, tx, receipt, accounting.AuditEvent{ActorUserID: actor.UserID}); err != nil {
				t.Fatal(err)
			}
			if test.issuedAt != timeString(issuedAt) {
				if _, err := tx.ExecContext(ctx, `UPDATE sales_documents SET issued_at = ? WHERE company_id = ? AND id = ?`, test.issuedAt, actor.CompanyID, receipt.ID); err != nil {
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
			if migrated.ReceiptBalance == nil || *migrated.ReceiptBalance != test.want {
				t.Fatalf("migrated balance = %+v, want %+v", migrated.ReceiptBalance, test.want)
			}
		})
	}
}

func openReceiptTimestampLegacyDB(t *testing.T) (*sql.DB, string, party.Actor) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "receipt-timestamp-upgrade.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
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
		if _, err := db.Exec(string(script)); err != nil {
			t.Fatalf("apply legacy migration %s: %v", entry.Name(), err)
		}
		if _, err := db.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (?, ?)`, entry.Name(), timeString(testTime)); err != nil {
			t.Fatal(err)
		}
		if entry.Name() == "021_sales_adjustments.sql" {
			break
		}
	}
	actor := party.Actor{UserID: "legacy-owner", CompanyID: "company-demo-th", Role: party.RoleOwner}
	if _, err := db.Exec(`INSERT INTO contacts (
		id, company_id, role, legal_name, display_name, tax_id, branch, address, email, phone, default_payment_terms, version, created_at, updated_at
	) VALUES ('legacy-receipt-customer', ?, 'customer', 'Legacy Receipt Customer', 'Legacy Receipt Customer', '0105559999999', '00000', 'Legacy address',
		'legacy-receipt@example.test', '020000000', '', 1, ?, ?)`, actor.CompanyID, timeString(testTime), timeString(testTime)); err != nil {
		t.Fatal(err)
	}
	return db, path, actor
}

func insertReceiptTimestampInvoice(t *testing.T, ctx context.Context, tx *sql.Tx, actor party.Actor, issuedAt time.Time) sales.Document {
	t.Helper()
	quantity, err := money.ParseDecimal("1")
	if err != nil {
		t.Fatal(err)
	}
	invoice, err := sales.New("timestamp-invoice", actor, sales.Draft{
		Type: sales.TypeInvoice, DocumentDate: issuedAt, Customer: sales.Customer{CustomerID: "legacy-receipt-customer", LegalName: "Legacy Receipt Customer"},
		WithholdingRate: 300,
		Lines: []sales.Line{{
			Number: 1, Description: "Legacy service", Quantity: quantity, Unit: "job", UnitPrice: money.THB(100000), UnitPriceSet: true,
			VATTreatment: tax.VATExcluded, VATRate: 700, VATRateSet: true,
		}},
	}, issuedAt)
	if err != nil {
		t.Fatal(err)
	}
	issuer := sales.IssuerSnapshot{LegalName: "Legacy Issuer", Address: "Issuer address", TaxID: "0105551111111", Branch: "00000", Language: "th"}
	if err := invoice.Issue(actor, 1, "INV-TIMESTAMP", issuer, issuedAt); err != nil {
		t.Fatal(err)
	}
	if err := insertSale(ctx, tx, invoice); err != nil {
		t.Fatal(err)
	}
	return invoice
}

func insertReceiptTimestampPayment(t *testing.T, ctx context.Context, tx *sql.Tx, actor party.Actor, invoice sales.Document, payment receiptTimestampPayment) {
	t.Helper()
	if _, err := tx.ExecContext(ctx, `INSERT INTO payments (
		id, company_id, revision, status, kind, direction, payment_date, method, payment_account_id, reference, cash_satang, idempotency_key, created_by, created_at
	) VALUES (?, ?, 1, 'recorded', 'cash_payment', 'incoming', ?, 'bank_transfer', '', ?, ?, ?, ?, ?)`,
		payment.id, actor.CompanyID, dateString(invoice.DocumentDate), payment.id+"-reference", payment.cash, payment.id+"-key", actor.UserID, payment.allocatedAt); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO payment_allocations (
		id, company_id, payment_id, document_id, document_type, allocation_index, allocated_at, cash_satang, confirmed_withholding_satang, withholding_reference
	) VALUES (?, ?, ?, ?, 'invoice', 0, ?, ?, ?, 'LEGACY-WHT')`,
		payment.id+"-allocation", actor.CompanyID, payment.id, invoice.ID, payment.allocatedAt, payment.cash, payment.withholding); err != nil {
		t.Fatal(err)
	}
	if payment.reversedAt == "" {
		return
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO payment_reversals (id, company_id, payment_id, actor_id, reversed_at, reason)
		VALUES (?, ?, ?, ?, ?, 'Timestamp reversal')`, payment.id+"-reversal", actor.CompanyID, payment.id, actor.UserID, payment.reversedAt); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO payment_reversal_allocations (
		company_id, payment_id, reversal_id, allocation_id, document_id, allocation_index, allocated_at, cash_satang, confirmed_withholding_satang, withholding_reference
	) VALUES (?, ?, ?, ?, ?, 0, ?, ?, ?, 'LEGACY-WHT')`,
		actor.CompanyID, payment.id, payment.id+"-reversal", payment.id+"-allocation", invoice.ID, payment.allocatedAt, -payment.cash, -payment.withholding); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE payments SET revision = 2, status = 'reversed' WHERE company_id = ? AND id = ?`, actor.CompanyID, payment.id); err != nil {
		t.Fatal(err)
	}
}
