package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"agentaccount/money"
	"agentaccount/sales"
	"agentaccount/tax"
)

func TestSalesFiscalMigrationPreservesCompleteLegacySalesHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sales-fiscal-upgrade.db")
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
		if entry.Name() == "019_incoming_payments.sql" {
			break
		}
	}
	createdAt := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	issuedAt := createdAt.Add(time.Hour)
	rejectedAt := issuedAt.Add(time.Hour)
	_, err = legacyDB.Exec(`INSERT INTO sales_documents (
		id, company_id, type, version, status, customer_id, customer_legal_name, customer_tax_id, customer_branch,
		customer_address, customer_email, customer_phone, document_date, due_date, project_id, reference, remarks,
		internal_notes, withholding_rate_bp, rounding_policy, subtotal_satang, discount_satang, taxable_base_satang,
		vat_satang, gross_satang, withholding_satang, net_satang, created_by, created_at, updated_at, number,
		issuer_legal_name, issuer_address, issuer_tax_id, issuer_branch, issuer_language, issuer_contact_email, issuer_website,
		issuer_include_signature, issuer_include_stamp, issued_by, issued_at, accepted_by, accepted_at,
		rejected_by, rejected_at, rejection_reason, voided_by, voided_at, void_reason, source_quotation_id
	) VALUES (
		'legacy-sale', 'company-a', 'quotation', 4, 'rejected', 'customer-legacy', 'Legacy Customer', '0105559999999', '00001',
		'Legacy customer address', 'customer@legacy.test', '020000001', '2026-11-01', '2026-12-01', 'project-legacy', 'LEGACY-REF', 'Visible remarks',
		'Private notes', 300, 'thb_half_up_v1', 10000, 1000, 9000, 630, 9630, 270, 9360, 'legacy-preparer', ?, ?, 'QT-LEGACY',
		'Legacy Issuer', 'Legacy issuer address', '0105551111111', '00000', 'th', 'issuer@legacy.test', 'https://legacy.example.test',
		1, 1, 'legacy-issuer', ?, 'legacy-acceptor', ?, 'legacy-rejector', ?, 'Customer declined', '', NULL, '', 'legacy-source'
	)`, timeString(createdAt), timeString(rejectedAt), timeString(issuedAt), timeString(issuedAt), timeString(rejectedAt))
	if err != nil {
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
	record, err := store.Sale(context.Background(), "company-a", "legacy-sale")
	if err != nil {
		t.Fatal(err)
	}
	if record.Status != sales.StatusRejected || record.Issuer.ContactEmail != "issuer@legacy.test" || record.Issuer.Website != "https://legacy.example.test" ||
		record.RejectedBy != "legacy-rejector" || !record.RejectedAt.Equal(rejectedAt) || record.RejectionReason != "Customer declined" ||
		record.Customer.Address != "Legacy customer address" || record.InternalNotes != "Private notes" || record.WithholdingRate != tax.Rate(300) ||
		record.TotalSnapshot != (sales.Totals{Subtotal: money.THB(10000), Discount: money.THB(1000), TaxableBase: money.THB(9000), VAT: money.THB(630), Gross: money.THB(9630), Withholding: money.THB(270), Net: money.THB(9360)}) ||
		record.AcceptedBy != "legacy-acceptor" || !record.AcceptedAt.Equal(issuedAt) || record.SourceQuotationID != "legacy-source" {
		t.Fatalf("legacy sale changed during fiscal migration: %+v", record)
	}
}
