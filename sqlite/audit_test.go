package sqlite

import (
	"context"
	"strings"
	"testing"

	"agentaccount/accounting"
)

func TestAuditMaterialJSONRoundTripAndRedaction(t *testing.T) {
	store := openTestStore(t)
	record := makeExpense(t, "exp-audit-material", testPreparer)
	record.InternalNotes = "do not persist this note in audit"
	record.Supplier.Address = "Private supplier address"
	createRecord(t, store, record, accounting.Idempotency{})
	events, err := store.AuditEvents(context.Background(), record.CompanyID, record.ID)
	if err != nil || len(events) != 1 {
		t.Fatalf("audit events = %+v, %v", events, err)
	}
	material := events[0].After
	if material.Supplier.LegalName != record.Supplier.LegalName || len(material.Lines) != 2 || material.Lines[0].CategoryCode != "SOFTWARE" || material.Totals.Gross != "371.00" {
		t.Fatalf("material JSON did not round trip: %+v", material)
	}
	if material.InternalNotes != "[redacted]" {
		t.Fatalf("notes not redacted: %+v", material)
	}
	var stored string
	if err := store.db.QueryRow(`SELECT after_json FROM audit_events WHERE aggregate_id = ?`, record.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, record.InternalNotes) || strings.Contains(stored, record.Supplier.Address) {
		t.Fatal("sensitive fields leaked into stored audit JSON")
	}
}
