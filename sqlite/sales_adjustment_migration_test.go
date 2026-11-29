package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"

	"agentaccount/accounting"
	"agentaccount/document"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/sales"
	"agentaccount/tax"
)

func TestSalesAdjustmentMigrationPreservesIssuedFiscalHistory(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sales-adjustment-upgrade.db")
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
		if entry.Name() == "020_sales_fiscal_documents.sql" {
			break
		}
	}
	actor := party.Actor{UserID: "legacy-owner", CompanyID: "company-demo-th", Role: party.RoleOwner}
	if _, err := legacyDB.Exec(`INSERT INTO contacts (
		id, company_id, role, legal_name, display_name, tax_id, branch, address, email, phone, default_payment_terms, version, created_at, updated_at
	) VALUES ('legacy-customer', ?, 'customer', 'Legacy Customer', 'Legacy Customer', '0105559999999', '00000', 'Legacy address',
		'legacy@example.test', '020000000', '', 1, ?, ?)`, actor.CompanyID, timeString(testTime), timeString(testTime)); err != nil {
		t.Fatal(err)
	}
	quantity, err := money.ParseDecimal("2")
	if err != nil {
		t.Fatal(err)
	}
	issuer := sales.IssuerSnapshot{LegalName: "Legacy Issuer", Address: "Issuer address", TaxID: "0105551111111", Branch: "00000", Language: "th"}
	invoice, err := sales.New("legacy-adjustment-invoice", actor, sales.Draft{
		Type: sales.TypeInvoice, DocumentDate: testTime, Customer: sales.Customer{CustomerID: "legacy-customer", LegalName: "Legacy Customer"},
		WithholdingRate: 300,
		Lines:           []sales.Line{{Number: 1, Description: "บริการเดิม", Quantity: quantity, Unit: "job", UnitPrice: money.THB(50000), UnitPriceSet: true, VATTreatment: tax.VATExcluded, VATRate: 700, VATRateSet: true}},
	}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	if err := invoice.Issue(actor, 1, "INV-LEGACY-1", issuer, testTime); err != nil {
		t.Fatal(err)
	}
	taxInvoice, err := sales.NewTaxInvoice("legacy-adjustment-tax", actor, sales.TaxInvoiceDraft{
		SourceInvoiceID: invoice.ID, DocumentDate: testTime, TaxDate: testTime, Reference: "legacy-tax-reference",
	}, invoice, testTime)
	if err != nil {
		t.Fatal(err)
	}
	if err := taxInvoice.Issue(actor, 1, "TIV-LEGACY-1", issuer, testTime); err != nil {
		t.Fatal(err)
	}
	tx, err := legacyDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := insertSale(ctx, tx, invoice); err != nil {
		t.Fatal(err)
	}
	if err := insertSale(ctx, tx, taxInvoice); err != nil {
		t.Fatal(err)
	}
	event := accounting.AuditEvent{ActorUserID: actor.UserID}
	if err := insertSaleConversionTx(ctx, tx, taxInvoice, event); err != nil {
		t.Fatal(err)
	}
	for _, record := range []sales.Document{invoice, taxInvoice} {
		if err := registerTx(ctx, tx, accounting.SalesRegistryFor(record)); err != nil {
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
	for _, want := range []sales.Document{invoice, taxInvoice} {
		got, err := store.Sale(ctx, want.CompanyID, want.ID)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("migrated fiscal document %s = %+v, %v, want %+v", want.ID, got, err, want)
		}
		var registryNumber, registryStatus string
		var registryVersion uint64
		if err := store.db.QueryRow(`SELECT document_number, status, source_revision FROM registry_entries
			WHERE company_id = ? AND record_type = 'sales_document' AND record_id = ?`, want.CompanyID, want.ID).Scan(&registryNumber, &registryStatus, &registryVersion); err != nil ||
			registryNumber != want.Number || registryStatus != string(want.Status) || registryVersion != want.Version {
			t.Fatalf("migrated registry for %s = %s/%s/%d, %v", want.ID, registryNumber, registryStatus, registryVersion, err)
		}
	}
	relations, err := store.SalesRelations(ctx, actor.CompanyID, taxInvoice.ID)
	if err != nil || len(relations) != 1 || relations[0].RelationType != sales.RelationReferences || relations[0].TargetDocumentID != invoice.ID {
		t.Fatalf("migrated fiscal relation = %+v, %v", relations, err)
	}
	for documentType, prefix := range map[document.Type]string{document.TypeCreditNote: "CN", document.TypeDebitNote: "DN"} {
		policy, err := store.NumberingPolicy(ctx, actor.CompanyID, documentType)
		if err != nil || policy.Prefix != prefix || policy.NextValue != 1 {
			t.Fatalf("adjustment numbering policy %s = %+v, %v", documentType, policy, err)
		}
	}
}
