package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/document"
	"agentaccount/masterdata"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/sales"
	"agentaccount/tax"
)

type salesLifecycleClock struct{ now time.Time }

func (c salesLifecycleClock) Now() time.Time { return c.now }

type salesLifecycleIDs struct{ next int }

func (g *salesLifecycleIDs) NewID() (string, error) {
	g.next++
	return fmt.Sprintf("sale-lifecycle-%d", g.next), nil
}

func salesLifecycleFixture(t *testing.T) (*Store, *accounting.Sales, party.Actor, party.Actor, sales.Draft) {
	t.Helper()
	store := openTestStore(t)
	companyID := testPreparer.CompanyID
	now := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)
	if _, err := store.db.Exec(`UPDATE company_profiles SET legal_name = 'Original Issuer', contact_email = 'original@example.test', website = 'https://original.example.test' WHERE company_id = ?`, companyID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateContact(context.Background(), party.Contact{
		ID: "customer-1", CompanyID: companyID, Role: party.ContactRoleCustomer, LegalName: "Master Customer",
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}, party.ContactIdempotency{}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateProject(context.Background(), masterdata.Project{
		ID: "project-1", CompanyID: companyID, Name: "Project", Code: "P1", Active: true,
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}, masterdata.CreateIdempotency{}); err != nil {
		t.Fatal(err)
	}
	quantity, err := money.ParseDecimal("2")
	if err != nil {
		t.Fatal(err)
	}
	draft := sales.Draft{
		Type:         sales.TypeQuotation,
		Customer:     sales.Customer{CustomerID: "customer-1", LegalName: "Snapshot Customer", TaxID: "0105558000000", Branch: "00000", Address: "Original address", Email: "buyer@example.test", Phone: "020000000"},
		DocumentDate: now, DueDate: now.AddDate(0, 0, 30), ProjectID: "project-1", Reference: "Q-REF", Remarks: "Visible", InternalNotes: "Private",
		WithholdingRate: tax.Rate(300),
		Lines:           []sales.Line{{Number: 1, Description: "Consulting", Quantity: quantity, Unit: "job", UnitPrice: money.THB(100000), UnitPriceSet: true, VATTreatment: tax.VATExcluded, VATRate: tax.Rate(700), VATRateSet: true}},
	}
	service := accounting.NewSales(store, salesLifecycleClock{now: now}, &salesLifecycleIDs{})
	return store, service, testPreparer, testApprover, draft
}

func TestSalesIssueNumberingSnapshotsRegistryAndOriginalReplay(t *testing.T) {
	store, service, preparer, approver, input := salesLifecycleFixture(t)
	created, err := service.Create(context.Background(), preparer, input, "quote-create")
	if err != nil {
		t.Fatal(err)
	}
	issued, err := service.Issue(context.Background(), preparer, created.ID, 1, "", "Ready", "quote-issue")
	if err != nil {
		t.Fatal(err)
	}
	if issued.Status != sales.StatusSent || issued.Number != "QT-202611-0001" || issued.Version != 2 || issued.Issuer.LegalName != "Original Issuer" || issued.Issuer.ContactEmail != "original@example.test" || issued.Issuer.Website != "https://original.example.test" || issued.TotalSnapshot.Gross != money.THB(214000) || len(issued.LineTotalSnapshots) != 1 {
		t.Fatalf("issued quotation = %+v", issued)
	}
	if _, err := store.db.Exec(`UPDATE company_profiles SET legal_name = 'Changed Issuer', contact_email = 'changed@example.test', website = 'https://changed.example.test' WHERE company_id = ?`, preparer.CompanyID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`UPDATE contacts SET legal_name = 'Changed Master Customer', address = 'Changed address' WHERE company_id = ? AND id = 'customer-1'`, preparer.CompanyID); err != nil {
		t.Fatal(err)
	}
	frozen, err := service.Get(context.Background(), preparer, issued.ID)
	if err != nil || !reflect.DeepEqual(frozen, issued) {
		t.Fatalf("master-data edits changed snapshot: %+v, %v", frozen, err)
	}
	if _, err := service.Update(context.Background(), preparer, issued.ID, 2, input, "issued-edit"); !errors.Is(err, sales.ErrInvalidTransition) {
		t.Fatalf("issued edit = %v", err)
	}
	var status, number string
	var version uint64
	if err := store.db.QueryRow(`SELECT status, document_number, source_revision FROM registry_entries WHERE company_id = ? AND record_type = 'sales_document' AND record_id = ?`, preparer.CompanyID, issued.ID).Scan(&status, &number, &version); err != nil || status != "sent" || number != issued.Number || version != 2 {
		t.Fatalf("registry = %s/%s/%d, %v", status, number, version, err)
	}
	accepted, err := service.Accept(context.Background(), approver, issued.ID, 2, "quote-accept")
	if err != nil || accepted.Status != sales.StatusAccepted || accepted.AcceptedBy != approver.UserID || accepted.TotalSnapshot != issued.TotalSnapshot {
		t.Fatalf("accepted = %+v, %v", accepted, err)
	}
	replayed, err := service.Issue(context.Background(), preparer, created.ID, 1, "", "Ready", "quote-issue")
	if err != nil {
		t.Fatal(err)
	}
	left, _ := json.Marshal(issued)
	right, _ := json.Marshal(replayed)
	if string(left) != string(right) {
		t.Fatalf("issue replay = %+v, want original %+v", replayed, issued)
	}
	if _, err := service.Issue(context.Background(), preparer, created.ID, 1, "QT-CHANGED", "Ready", "quote-issue"); !errors.Is(err, accounting.ErrIdempotencyConflict) {
		t.Fatalf("changed replay = %v", err)
	}
	if _, err := service.Issue(context.Background(), approver, created.ID, 1, "", "Ready", "quote-issue"); !errors.Is(err, sales.ErrPermission) {
		t.Fatalf("unauthorized replay = %v", err)
	}
	if _, err := service.Issue(context.Background(), preparer, created.ID, 2, "", "", "stale-issue"); !errors.Is(err, sales.ErrStaleVersion) {
		t.Fatalf("stale issue = %v", err)
	}
	events, err := store.AuditEvents(context.Background(), preparer.CompanyID, issued.ID)
	if err != nil || len(events) != 3 || events[1].Action != "sales.issue" || events[1].Reason != "Ready" || events[2].Action != "sales.accept" {
		t.Fatalf("audit = %+v, %v", events, err)
	}
}

func TestSalesRejectDecisionAuditAndOriginalReplay(t *testing.T) {
	store, service, preparer, approver, input := salesLifecycleFixture(t)
	created, err := service.Create(context.Background(), preparer, input, "reject-create")
	if err != nil {
		t.Fatal(err)
	}
	sent, err := service.Issue(context.Background(), preparer, created.ID, 1, "", "", "reject-issue")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Reject(context.Background(), preparer, sent.ID, 2, "Denied", "reject-denied"); !errors.Is(err, sales.ErrPermission) {
		t.Fatalf("preparer reject = %v", err)
	}
	rejected, err := service.Reject(context.Background(), approver, sent.ID, 2, "Customer declined", "reject-original")
	if err != nil || rejected.Status != sales.StatusRejected || rejected.RejectedBy != approver.UserID || rejected.RejectionReason != "Customer declined" || rejected.RejectedAt.IsZero() {
		t.Fatalf("rejected = %+v, %v", rejected, err)
	}
	replayed, err := service.Reject(context.Background(), approver, sent.ID, 2, "Customer declined", "reject-original")
	if err != nil || !reflect.DeepEqual(replayed, rejected) {
		t.Fatalf("reject replay = %+v, %v", replayed, err)
	}
	if _, err := service.Convert(context.Background(), preparer, rejected.ID, 3, "rejected-convert"); !errors.Is(err, sales.ErrInvalidTransition) {
		t.Fatalf("rejected conversion = %v", err)
	}
	if _, err := service.Accept(context.Background(), approver, rejected.ID, 3, "rejected-accept"); !errors.Is(err, sales.ErrInvalidTransition) {
		t.Fatalf("rejected accept = %v", err)
	}
	events, err := store.AuditEvents(context.Background(), preparer.CompanyID, rejected.ID)
	if err != nil || len(events) != 3 || events[2].Action != "sales.reject" || events[2].Reason != "Customer declined" || events[2].After.Status != "rejected" || events[2].After.RejectedBy != approver.UserID {
		t.Fatalf("reject audit = %+v, %v", events, err)
	}
}

func TestSalesConversionIndependentLinkedInvoiceAndNumbering(t *testing.T) {
	store, service, preparer, approver, input := salesLifecycleFixture(t)
	created, err := service.Create(context.Background(), preparer, input, "convert-create")
	if err != nil {
		t.Fatal(err)
	}
	issued, err := service.Issue(context.Background(), preparer, created.ID, 1, "", "", "convert-issue")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Convert(context.Background(), preparer, issued.ID, 2, "sent-convert"); !errors.Is(err, sales.ErrInvalidTransition) {
		t.Fatalf("sent quotation conversion = %v", err)
	}
	accepted, err := service.Accept(context.Background(), approver, issued.ID, 2, "convert-accept")
	if err != nil {
		t.Fatal(err)
	}
	invoice, err := service.Convert(context.Background(), preparer, accepted.ID, 3, "convert-invoice")
	if err != nil {
		t.Fatal(err)
	}
	if invoice.Type != sales.TypeInvoice || invoice.Status != sales.StatusDraft || invoice.ID == accepted.ID || invoice.SourceQuotationID != accepted.ID || !reflect.DeepEqual(invoice.Lines, accepted.Lines) || invoice.Customer != accepted.Customer {
		t.Fatalf("converted invoice = %+v", invoice)
	}
	relations, err := service.Relations(context.Background(), preparer, invoice.ID)
	if err != nil || len(relations) != 1 || relations[0].TargetDocumentID != accepted.ID || relations[0].RelationType != sales.RelationConvertedFrom {
		t.Fatalf("relations = %+v, %v", relations, err)
	}
	events, err := store.AuditEvents(context.Background(), preparer.CompanyID, invoice.ID)
	if err != nil || len(events) != 1 || events[0].Action != "sales.convert" || events[0].After.SourceQuotationID != accepted.ID {
		t.Fatalf("conversion audit = %+v, %v", events, err)
	}
	changed := input
	changed.Type = sales.TypeInvoice
	changed.Customer.LegalName = "Independent Customer"
	changed.Lines = append([]sales.Line(nil), input.Lines...)
	changed.Lines[0].Description = "Independent line"
	updated, err := service.Update(context.Background(), preparer, invoice.ID, 1, changed, "convert-edit")
	if err != nil || updated.Customer.LegalName != "Independent Customer" {
		t.Fatal(err)
	}
	source, err := service.Get(context.Background(), preparer, accepted.ID)
	if err != nil || source.Customer != accepted.Customer || !reflect.DeepEqual(source.Lines, accepted.Lines) {
		t.Fatalf("conversion edit mutated quotation: %+v, %v", source, err)
	}
	issuedInvoice, err := service.Issue(context.Background(), preparer, invoice.ID, 2, "", "", "invoice-issue")
	if err != nil || issuedInvoice.Number != "INV-202611-0001" {
		t.Fatalf("issued invoice = %+v, %v", issuedInvoice, err)
	}
	replayed, err := service.Convert(context.Background(), preparer, accepted.ID, 3, "convert-invoice")
	if err != nil || replayed.ID != invoice.ID || replayed.Version != 1 || replayed.Customer.LegalName != invoice.Customer.LegalName {
		t.Fatalf("conversion replay = %+v, %v, want original %+v", replayed, err, invoice)
	}
}

func TestSalesVoidPreservesFinancialSnapshotAndRejectsInvalidTransitions(t *testing.T) {
	_, service, preparer, approver, input := salesLifecycleFixture(t)
	input.Type = sales.TypeInvoice
	created, err := service.Create(context.Background(), preparer, input, "void-create")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Convert(context.Background(), preparer, created.ID, 1, "draft-convert"); !errors.Is(err, sales.ErrInvalidTransition) {
		t.Fatalf("invoice conversion = %v", err)
	}
	if _, err := service.Void(context.Background(), approver, created.ID, 1, "Too early", "draft-void"); !errors.Is(err, sales.ErrInvalidTransition) {
		t.Fatalf("draft void = %v", err)
	}
	issued, err := service.Issue(context.Background(), preparer, created.ID, 1, "", "", "void-issue")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Void(context.Background(), preparer, issued.ID, 2, "Denied", "void-denied"); !errors.Is(err, sales.ErrPermission) {
		t.Fatalf("preparer void = %v", err)
	}
	if _, err := service.Void(context.Background(), approver, issued.ID, 2, "", "empty-void"); !errors.Is(err, sales.ErrInvalid) {
		t.Fatalf("empty void = %v", err)
	}
	voided, err := service.Void(context.Background(), approver, issued.ID, 2, "Customer cancelled", "void-original")
	if err != nil || voided.Status != sales.StatusVoid || voided.VoidReason != "Customer cancelled" || voided.VoidedBy != approver.UserID {
		t.Fatalf("voided = %+v, %v", voided, err)
	}
	if voided.TotalSnapshot != issued.TotalSnapshot || !reflect.DeepEqual(voided.LineTotalSnapshots, issued.LineTotalSnapshots) || !reflect.DeepEqual(voided.Lines, issued.Lines) || voided.Issuer != issued.Issuer || voided.Customer != issued.Customer {
		t.Fatalf("void changed financial snapshot: %+v", voided)
	}
	replayed, err := service.Void(context.Background(), approver, issued.ID, 2, "Customer cancelled", "void-original")
	if err != nil || !reflect.DeepEqual(replayed, voided) {
		t.Fatalf("void replay = %+v, %v", replayed, err)
	}
	if _, err := service.Void(context.Background(), approver, issued.ID, 3, "Again", "void-again"); !errors.Is(err, sales.ErrInvalidTransition) {
		t.Fatalf("second void = %v", err)
	}
}

func TestSalesNumberingPoliciesAndIncompleteIssue(t *testing.T) {
	store, service, preparer, _, input := salesLifecycleFixture(t)
	policy := document.DefaultNumberingPolicy(preparer.CompanyID, document.TypeQuotation)
	policy.Prefix = "EST"
	policy.PeriodRule = document.NumberingPeriodYearly
	policy.NextValue = 7
	if err := store.SaveNumberingPolicy(context.Background(), policy); err != nil {
		t.Fatal(err)
	}
	created, err := service.Create(context.Background(), preparer, input, "number-create")
	if err != nil {
		t.Fatal(err)
	}
	issued, err := service.Issue(context.Background(), preparer, created.ID, 1, "", "", "number-issue")
	if err != nil || issued.Number != "EST-2026-0007" {
		t.Fatalf("policy issue = %+v, %v", issued, err)
	}
	incomplete, err := service.Create(context.Background(), preparer, sales.Draft{Type: sales.TypeInvoice}, "incomplete-create")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Issue(context.Background(), preparer, incomplete.ID, 1, "", "", "incomplete-issue"); !errors.Is(err, sales.ErrInvalid) {
		t.Fatalf("incomplete issue = %v", err)
	}
	unchanged, err := service.Get(context.Background(), preparer, incomplete.ID)
	if err != nil || unchanged.Version != 1 || unchanged.Status != sales.StatusDraft || unchanged.Number != "" {
		t.Fatalf("failed issue changed draft = %+v, %v", unchanged, err)
	}
	var sequences int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM numbering_sequences WHERE company_id = ? AND document_type = 'invoice'`, preparer.CompanyID).Scan(&sequences); err != nil || sequences != 0 {
		t.Fatalf("failed issue allocated %d invoice sequences, %v", sequences, err)
	}
}
