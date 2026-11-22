package sqlite_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/sales"
	"agentaccount/sqlite"
	"agentaccount/tax"
)

type salesClock struct{ now time.Time }

func (c salesClock) Now() time.Time { return c.now }

type salesIDs struct{ next int }

func (g *salesIDs) NewID() (string, error) {
	g.next++
	return fmt.Sprintf("sales-test-%d", g.next), nil
}

func TestSalesDraftSQLiteRoundTrip(t *testing.T) {
	store, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service := accounting.NewSales(store, salesClock{time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)}, &salesIDs{})
	actor := party.Actor{UserID: "preparer", CompanyID: "company-1", Role: party.RolePreparer}
	quantity, err := money.ParseDecimal("1.5")
	if err != nil {
		t.Fatal(err)
	}
	input := sales.Draft{
		Type: sales.TypeInvoice, Customer: sales.Customer{CustomerID: "customer-1", LegalName: "Example Customer", TaxID: "0105558000000", Branch: "00000", Address: "Bangkok", Email: "customer@example.test", Phone: "020000000"},
		DocumentDate: time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC), DueDate: time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC),
		ProjectID: "project-1", Reference: "customer-ref", Remarks: "Remark", InternalNotes: "Internal", WithholdingRate: tax.Rate(300),
		Lines: []sales.Line{{Number: 1, Description: "Service", Quantity: quantity, Unit: "job", UnitPrice: money.THB(10000), UnitPriceSet: true, VATTreatment: tax.VATExcluded, VATRate: tax.Rate(700), VATRateSet: true}},
	}
	created, err := service.Create(context.Background(), actor, input, "create-sale")
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := service.Create(context.Background(), actor, input, "create-sale")
	if err != nil || replayed.ID != created.ID {
		t.Fatalf("create replay = %+v, %v", replayed, err)
	}
	loaded, err := service.Get(context.Background(), actor, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Type != sales.TypeInvoice || loaded.Customer != input.Customer || !loaded.DocumentDate.Equal(input.DocumentDate) ||
		!loaded.DueDate.Equal(input.DueDate) || loaded.ProjectID != input.ProjectID || loaded.InternalNotes != input.InternalNotes || len(loaded.Lines) != 1 {
		t.Fatalf("round trip = %+v", loaded)
	}
	totals, err := loaded.Totals()
	if err != nil || totals.Subtotal != money.THB(15000) || totals.VAT != money.THB(1050) || totals.Gross != money.THB(16050) || totals.Net != money.THB(15600) {
		t.Fatalf("stored totals = %+v, %v", totals, err)
	}
	other := party.Actor{UserID: "reader", CompanyID: "company-2"}
	if _, err := service.Get(context.Background(), other, created.ID); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("cross-company read = %v", err)
	}
	updatedInput := input
	updatedInput.Reference = "updated-ref"
	updatedInput.Lines = nil
	updated, err := service.Update(context.Background(), actor, created.ID, 1, updatedInput, "update-sale")
	if err != nil || updated.Version != 2 || updated.Reference != "updated-ref" || len(updated.Lines) != 0 {
		t.Fatalf("update = %+v, %v", updated, err)
	}
	if _, err := service.Update(context.Background(), actor, created.ID, 1, updatedInput, ""); !errors.Is(err, sales.ErrStaleVersion) {
		t.Fatalf("stale update = %v", err)
	}
	quoteInput := input
	quoteInput.Type = sales.TypeQuotation
	quoteInput.DocumentDate = input.DocumentDate.AddDate(0, 0, 1)
	if _, err := service.Create(context.Background(), actor, quoteInput, ""); err != nil {
		t.Fatal(err)
	}
	invoice := sales.TypeInvoice
	invoices, err := service.List(context.Background(), actor, &invoice)
	if err != nil || len(invoices) != 1 || invoices[0].ID != created.ID {
		t.Fatalf("invoice list = %+v, %v", invoices, err)
	}
	all, err := service.List(context.Background(), actor, nil)
	if err != nil || len(all) != 2 || all[0].Type != sales.TypeQuotation {
		t.Fatalf("all sales = %+v, %v", all, err)
	}
	events, err := store.AuditEvents(context.Background(), actor.CompanyID, created.ID)
	if err != nil || len(events) != 2 {
		t.Fatalf("audit events = %+v, %v", events, err)
	}
}
