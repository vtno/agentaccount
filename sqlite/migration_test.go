package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"agentaccount/accounting"
	"agentaccount/expense"
	"agentaccount/money"
	"agentaccount/tax"
)

func TestFinancialPresenceMigrationRequiresZeroReconfirmation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schema-002.db")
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
	insertLegacyExpense(t, legacyDB, legacyExpense(t, "legacy-zero", 0, 0))
	insertLegacyExpense(t, legacyDB, legacyExpense(t, "legacy-nonzero", 10000, 700))
	if err := legacyDB.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	zero, err := store.Expense(context.Background(), "company-a", "legacy-zero")
	if err != nil {
		t.Fatal(err)
	}
	if zero.Lines[0].UnitPriceSet || zero.Lines[0].VATRateSet {
		t.Fatal("legacy zeroes were incorrectly confirmed by migration")
	}
	if err := zero.Submit(testPreparer, 1, testTime); !errors.Is(err, expense.ErrInvalid) {
		t.Fatalf("legacy zero submission error = %v", err)
	}
	if err := zero.Approve(testApprover, 1, testTime); !errors.Is(err, expense.ErrInvalidTransition) {
		t.Fatalf("legacy zero approval error = %v", err)
	}
	nonzero, err := store.Expense(context.Background(), "company-a", "legacy-nonzero")
	if err != nil {
		t.Fatal(err)
	}
	if !nonzero.Lines[0].UnitPriceSet || !nonzero.Lines[0].VATRateSet {
		t.Fatal("nonzero legacy values lost presence")
	}
	if err := nonzero.Submit(testPreparer, 1, testTime); err != nil {
		t.Fatalf("nonzero legacy submission: %v", err)
	}
	updateWithEvent(t, store, nonzero)

	confirmed := sqliteDraft()
	confirmed.Lines[0].UnitPrice = 0
	confirmed.Lines[0].UnitPriceSet = true
	confirmed.Lines[0].VATRate = 0
	confirmed.Lines[0].VATRateSet = true
	if err := zero.Edit(testPreparer, 1, confirmed, testTime); err != nil {
		t.Fatal(err)
	}
	updateWithEvent(t, store, zero)
	if err := zero.Submit(testPreparer, 2, testTime); err != nil {
		t.Fatalf("explicitly reconfirmed zero submission: %v", err)
	}

	newZero := makeExpense(t, "new-explicit-zero", testPreparer)
	newZero.Lines[0].UnitPrice = 0
	newZero.Lines[0].UnitPriceSet = true
	newZero.Lines[0].VATRate = 0
	newZero.Lines[0].VATRateSet = true
	createRecord(t, store, newZero, accounting.Idempotency{})
	persisted, err := store.Expense(context.Background(), newZero.CompanyID, newZero.ID)
	if err != nil || !persisted.Lines[0].UnitPriceSet || !persisted.Lines[0].VATRateSet {
		t.Fatalf("new explicit zero presence was not preserved: %+v, %v", persisted.Lines[0], err)
	}
}

func legacyExpense(t *testing.T, id string, unitPrice int64, vatRate int64) expense.Expense {
	t.Helper()
	input := sqliteDraft()
	input.Lines[0].UnitPrice = money.THB(unitPrice)
	input.Lines[0].VATRate = tax.Rate(vatRate)
	input.Lines[1].VATTreatment = tax.VATExcluded
	input.Lines[1].VATRate = tax.MustRate("7")
	record, err := expense.New(id, testPreparer, input, testTime)
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func insertLegacyExpense(t *testing.T, db *sql.DB, record expense.Expense) {
	t.Helper()
	totals, err := record.Totals()
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO expenses (id, company_id, version, status, supplier_id, supplier_legal_name,
		supplier_tax_id, supplier_branch, supplier_address, document_date, supplier_document_number, project, reference, remarks,
		internal_notes, withholding_rate_bp, rounding_policy, subtotal_satang, discount_satang, taxable_base_satang, vat_satang,
		gross_satang, withholding_satang, net_satang, created_by, created_at, updated_at, submitted_by, submitted_at,
		approved_by, approved_at, rejected_by, rejected_at, rejection_reason) VALUES
		(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		record.ID, record.CompanyID, record.Version, record.Status, record.Supplier.SupplierID, record.Supplier.LegalName,
		record.Supplier.TaxID, record.Supplier.Branch, record.Supplier.Address, dateString(record.DocumentDate), record.SupplierDocumentNumber,
		record.Project, record.Reference, record.Remarks, record.InternalNotes, record.WithholdingRate.BasisPoints(), record.RoundingPolicy,
		totals.Subtotal.Satang(), totals.Discount.Satang(), totals.TaxableBase.Satang(), totals.VAT.Satang(), totals.Gross.Satang(),
		totals.Withholding.Satang(), totals.Net.Satang(), record.CreatedBy, timeString(record.CreatedAt), timeString(record.UpdatedAt),
		"", nil, "", nil, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range record.Lines {
		lineTotals, _ := line.Calculate()
		_, err = db.Exec(`INSERT INTO expense_lines (company_id, expense_id, line_number, description, category_code, category_name,
			quantity, unit, unit_price_satang, discount_satang, vat_treatment, vat_rate_bp, subtotal_satang, base_satang, vat_satang, gross_satang)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, record.CompanyID, record.ID, line.Number, line.Description,
			line.CategoryCode, line.CategoryName, line.Quantity.String(), line.Unit, line.UnitPrice.Satang(), line.Discount.Satang(),
			line.VATTreatment, line.VATRate.BasisPoints(), lineTotals.Subtotal.Satang(), lineTotals.Base.Satang(), lineTotals.VAT.Satang(), lineTotals.Gross.Satang())
		if err != nil {
			t.Fatal(err)
		}
	}
}
