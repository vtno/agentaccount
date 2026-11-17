package accounting_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/money"
	"agentaccount/party"
)

func TestAuditMaterialCapturesFinancialChangesAndRedactsNotes(t *testing.T) {
	store := newFakeStore()
	service := accounting.NewExpenses(store, fixedClock{time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)}, &sequenceIDs{})
	actor := party.Actor{UserID: "prep", CompanyID: "co", Role: party.RolePreparer}
	initial := testDraft()
	initial.InternalNotes = "confidential internal comment"
	initial.Remarks = "Original remarks"
	record, err := service.Create(context.Background(), actor, initial, "")
	if err != nil {
		t.Fatal(err)
	}
	changed := testDraft()
	changed.InternalNotes = "new confidential internal comment"
	changed.Remarks = "Corrected remarks"
	changed.Supplier.LegalName = "Corrected Supplier บริษัท ใหม่"
	changed.Lines[0].Description = "Corrected service"
	changed.Lines[0].CategoryCode = "CONSULTING"
	changed.Lines[0].CategoryName = "Consulting"
	changed.Lines[0].UnitPrice = money.THB(20000)
	if _, err := service.Update(context.Background(), actor, record.ID, 1, changed, ""); err != nil {
		t.Fatal(err)
	}
	event := store.events[len(store.events)-1]
	if event.Before.Supplier.LegalName == event.After.Supplier.LegalName || event.After.Supplier.LegalName != changed.Supplier.LegalName {
		t.Fatalf("supplier change not reconstructible: %+v", event)
	}
	if event.Before.Lines[0].UnitPrice != "100.00" || event.After.Lines[0].UnitPrice != "200.00" || event.After.Lines[0].CategoryCode != "CONSULTING" {
		t.Fatalf("line change not reconstructible: %+v", event)
	}
	if event.Before.Totals.Gross != "107.00" || event.After.Totals.Gross != "214.00" || event.After.Remarks != "Corrected remarks" {
		t.Fatalf("financial/material totals missing: %+v", event)
	}
	if event.Before.InternalNotes != "[redacted]" || event.After.InternalNotes != "[redacted]" {
		t.Fatalf("internal notes were not redacted: %+v", event)
	}
	encoded, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "confidential internal comment") || strings.Contains(string(encoded), "new confidential internal comment") {
		t.Fatal("sensitive notes leaked into audit JSON")
	}
	if strings.Contains(string(encoded), `"issuer":`) || strings.Contains(string(encoded), `"issued_at":`) {
		t.Fatalf("purchase-only issuer fields changed expense audit JSON: %s", encoded)
	}
}
