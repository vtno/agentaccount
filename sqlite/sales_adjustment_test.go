package sqlite

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	"agentaccount/accounting"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/payment"
	"agentaccount/sales"
	"agentaccount/tax"
)

func salesAdjustmentDraft(t *testing.T, documentType sales.Type, source sales.Document, amount money.Money) sales.AdjustmentDraft {
	t.Helper()
	quantity, err := money.ParseDecimal("1")
	if err != nil {
		t.Fatal(err)
	}
	return sales.AdjustmentDraft{
		Type: documentType, SourceDocumentID: source.ID, DocumentDate: testTime, TaxDate: testTime,
		Reference: "adjustment-reference", Remarks: "Adjustment remarks", Reason: "Fictional service correction",
		Lines: []sales.AdjustmentLineDraft{{SourceLineNumber: 1, Line: sales.Line{
			Number: 1, Description: "Service adjustment", Quantity: quantity, Unit: "job", UnitPrice: amount, UnitPriceSet: true,
			VATTreatment: tax.VATExcluded, VATRate: 700, VATRateSet: true,
		}}},
	}
}

func TestSalesAdjustmentPersistenceRecognitionAndSettlementIsolation(t *testing.T) {
	ctx := context.Background()
	store, service, preparer, approver, input := salesLifecycleFixture(t)
	input.Type = sales.TypeInvoice
	invoice, err := service.Create(ctx, preparer, input, "adjustment-invoice-create")
	if err != nil {
		t.Fatal(err)
	}
	invoice, err = service.Issue(ctx, preparer, invoice.ID, 1, "", "", "adjustment-invoice-issue")
	if err != nil {
		t.Fatal(err)
	}
	invoiceBefore := invoice.Clone()
	payments := accounting.NewIncomingPayments(store, paymentTestClock{testTime}, &paymentTestIDs{})
	if _, err := payments.Record(ctx, approver, incomingInput(invoice.ID, 5000, 0), "adjustment-payment"); err != nil {
		t.Fatal(err)
	}
	balanceBefore, err := payments.InvoiceBalance(ctx, approver, invoice.ID)
	if err != nil {
		t.Fatal(err)
	}
	creditInput := salesAdjustmentDraft(t, sales.TypeCreditNote, invoice, money.THB(100000))
	credit, err := service.CreateAdjustment(ctx, preparer, creditInput, "credit-create")
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := service.CreateAdjustment(ctx, preparer, creditInput, "credit-create")
	if err != nil || !reflect.DeepEqual(replayed, credit) {
		t.Fatalf("credit create replay = %+v, %v", replayed, err)
	}
	loaded, err := service.Get(ctx, preparer, credit.ID)
	if err != nil || !reflect.DeepEqual(loaded.Lines, credit.Lines) || !reflect.DeepEqual(loaded.AdjustmentLines, credit.AdjustmentLines) ||
		loaded.AdjustmentOriginalTotals != credit.AdjustmentOriginalTotals || loaded.AdjustmentRevisedTotals != credit.AdjustmentRevisedTotals ||
		loaded.SourceDocumentIssuedAt != credit.SourceDocumentIssuedAt {
		t.Fatalf("credit draft round trip = %+v, %v", loaded, err)
	}
	credit, err = service.Issue(ctx, preparer, credit.ID, 1, "", "", "credit-issue")
	if err != nil || credit.Number != "CN-202611-0001" || credit.TotalSnapshot.Gross != money.THB(107000) ||
		credit.AdjustmentOriginalTotals != invoice.TotalSnapshot || credit.AdjustmentRevisedTotals.Gross != money.THB(107000) ||
		credit.TotalSnapshot.Withholding != money.THB(3000) || credit.TotalSnapshot.Net != money.THB(104000) {
		t.Fatalf("issued credit = %+v, %v", credit, err)
	}
	replayed, err = service.Issue(ctx, preparer, credit.ID, 1, "", "", "credit-issue")
	if err != nil || !reflect.DeepEqual(replayed, credit) {
		t.Fatalf("credit issue replay = %+v, %v", replayed, err)
	}
	loaded, err = service.Get(ctx, preparer, credit.ID)
	if err != nil || !reflect.DeepEqual(loaded, credit) {
		t.Fatalf("issued credit round trip = %+v, %v", loaded, err)
	}
	unchangedSource, err := service.Get(ctx, preparer, invoice.ID)
	if err != nil || !reflect.DeepEqual(unchangedSource, invoiceBefore) {
		t.Fatalf("adjustment mutated invoice = %+v, %v", unchangedSource, err)
	}
	relations, err := service.Relations(ctx, preparer, credit.ID)
	if err != nil || len(relations) != 1 || relations[0].RelationType != sales.RelationAdjusts || relations[0].TargetDocumentID != invoice.ID {
		t.Fatalf("credit relations = %+v, %v", relations, err)
	}
	taxInvoice, err := service.CreateTaxInvoice(ctx, approver, sales.TaxInvoiceDraft{SourceInvoiceID: invoice.ID, DocumentDate: testTime, TaxDate: testTime}, "adjustment-tax-create")
	if err != nil {
		t.Fatal(err)
	}
	owner := party.Actor{UserID: "owner", CompanyID: approver.CompanyID, Role: party.RoleOwner}
	taxInvoice, err = service.Issue(ctx, owner, taxInvoice.ID, 1, "", "", "adjustment-tax-issue")
	if err != nil {
		t.Fatal(err)
	}
	debit, err := service.CreateAdjustment(ctx, preparer, salesAdjustmentDraft(t, sales.TypeDebitNote, taxInvoice, money.THB(50000)), "debit-create")
	if err != nil {
		t.Fatal(err)
	}
	debit, err = service.Issue(ctx, preparer, debit.ID, 1, "", "", "debit-issue")
	if err != nil || debit.Number != "DN-202611-0001" || debit.SourceDocumentType != sales.TypeTaxInvoice ||
		debit.AdjustmentRevisedTotals.Gross != money.THB(267500) || debit.TotalSnapshot.Withholding != money.THB(1500) {
		t.Fatalf("issued debit = %+v, %v", debit, err)
	}
	if _, err := service.CreateAdjustment(ctx, preparer, salesAdjustmentDraft(t, sales.TypeCreditNote, invoice, money.THB(1000)), "draft-credit-create"); err != nil {
		t.Fatal(err)
	}
	report, err := service.IssuedTotal(ctx, preparer, nil, nil)
	wantReport := accounting.IssuedSalesReport{Count: 3, Totals: sales.Totals{
		Subtotal: money.THB(150000), TaxableBase: money.THB(150000), VAT: money.THB(10500), Gross: money.THB(160500),
		Withholding: money.THB(4500), Net: money.THB(156000),
	}}
	if err != nil || report != wantReport {
		t.Fatalf("signed issued sales = %+v, %v, want %+v", report, err, wantReport)
	}
	credit, err = service.Void(ctx, approver, credit.ID, 2, "Incorrect credit note", "credit-void")
	if err != nil || credit.Status != sales.StatusVoid {
		t.Fatalf("void credit = %+v, %v", credit, err)
	}
	loaded, err = service.Get(ctx, preparer, credit.ID)
	if err != nil || !reflect.DeepEqual(loaded, credit) || len(loaded.AdjustmentLines) != 1 {
		t.Fatalf("void credit round trip = %+v, %v", loaded, err)
	}
	report, err = service.IssuedTotal(ctx, preparer, nil, nil)
	wantAfterVoid := accounting.IssuedSalesReport{Count: 2, Totals: sales.Totals{
		Subtotal: money.THB(250000), TaxableBase: money.THB(250000), VAT: money.THB(17500), Gross: money.THB(267500),
		Withholding: money.THB(7500), Net: money.THB(260000),
	}}
	if err != nil || report != wantAfterVoid {
		t.Fatalf("issued sales after void = %+v, %v, want %+v", report, err, wantAfterVoid)
	}
	outside := invoice.DocumentDate.AddDate(0, 0, 1)
	report, err = service.IssuedTotal(ctx, preparer, &outside, nil)
	if err != nil || report.Count != 0 || report.Totals != (sales.Totals{}) {
		t.Fatalf("date-filtered issued sales = %+v, %v", report, err)
	}
	otherCompany := party.Actor{UserID: "reader", CompanyID: "company-other", Role: party.RolePreparer}
	report, err = service.IssuedTotal(ctx, otherCompany, nil, nil)
	if err != nil || report.Count != 0 {
		t.Fatalf("cross-company issued sales = %+v, %v", report, err)
	}
	balanceAfter, err := payments.InvoiceBalance(ctx, approver, invoice.ID)
	if err != nil || balanceAfter != balanceBefore {
		t.Fatalf("adjustments changed settlement: before=%+v after=%+v err=%v", balanceBefore, balanceAfter, err)
	}
	history, err := payments.History(ctx, approver, invoice.ID)
	if err != nil || len(history) != 1 || history[0].Reversal != nil {
		t.Fatalf("adjustments changed payment history = %+v, %v", history, err)
	}
	if _, err := payments.Record(ctx, approver, incomingInput(debit.ID, 1000, 0), "debit-payment"); !errors.Is(err, payment.ErrInvalid) {
		t.Fatalf("debit note accepted payment = %v", err)
	}
	events, err := service.Audit(ctx, approver, credit.ID)
	if err != nil || len(events) != 3 {
		t.Fatalf("credit audit = %+v, %v", events, err)
	}
	actions := map[string]accounting.AuditEvent{}
	for _, event := range events {
		actions[event.Action] = event
	}
	createdEvent, voidEvent := actions["sales.create_adjustment"], actions["sales.void"]
	if createdEvent.After.SourceDocumentID != invoice.ID || createdEvent.After.AdjustmentOriginalTotals.Gross != "2140.00" ||
		createdEvent.After.AdjustmentRevisedTotals.Gross != "1070.00" || createdEvent.After.AdjustmentSignedTotals.Gross != "-1070.00" ||
		len(createdEvent.After.AdjustmentLines) != 1 || voidEvent.After.Status != "void" || voidEvent.After.AdjustmentRevisedTotals.Net != "1040.00" {
		t.Fatalf("credit audit material = %+v", events)
	}
}

func TestAdjustmentIssueRevalidatesSourceWithoutAllocatingNumber(t *testing.T) {
	ctx := context.Background()
	store, service, preparer, approver, input := salesLifecycleFixture(t)
	input.Type = sales.TypeInvoice
	invoice, err := service.Create(ctx, preparer, input, "revalidate-adjustment-invoice-create")
	if err != nil {
		t.Fatal(err)
	}
	invoice, err = service.Issue(ctx, preparer, invoice.ID, 1, "", "", "revalidate-adjustment-invoice-issue")
	if err != nil {
		t.Fatal(err)
	}
	credit, err := service.CreateAdjustment(ctx, preparer, salesAdjustmentDraft(t, sales.TypeCreditNote, invoice, money.THB(1000)), "revalidate-credit-create")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Void(ctx, approver, invoice.ID, 2, "Source cancelled", "revalidate-source-void"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Issue(ctx, preparer, credit.ID, 1, "", "", "revalidate-credit-issue"); !errors.Is(err, sales.ErrInvalid) {
		t.Fatalf("issue with void source = %v", err)
	}
	unchanged, err := service.Get(ctx, preparer, credit.ID)
	if err != nil || unchanged.Status != sales.StatusDraft || unchanged.Number != "" || unchanged.Version != 1 {
		t.Fatalf("failed adjustment issue changed draft = %+v, %v", unchanged, err)
	}
	var sequences int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM numbering_sequences WHERE company_id = ? AND document_type = 'credit_note'`, preparer.CompanyID).Scan(&sequences); err != nil || sequences != 0 {
		t.Fatalf("failed adjustment issue allocated %d sequences, %v", sequences, err)
	}
}

func TestConcurrentSalesAdjustmentIssueNumbersAndSameKeyReplay(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir() + "/sales-adjustment-race.db"
	firstStore, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer firstStore.Close()
	secondStore, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer secondStore.Close()
	if err := firstStore.CreateCompanyProfile(ctx, companyProfileFixture(testPreparer.CompanyID)); err != nil {
		t.Fatal(err)
	}
	if _, err := firstStore.CreateContact(ctx, party.Contact{
		ID: "adjustment-race-customer", CompanyID: testPreparer.CompanyID, Role: party.ContactRoleCustomer, LegalName: "Race Customer",
		Version: 1, CreatedAt: testTime, UpdatedAt: testTime,
	}, party.ContactIdempotency{}); err != nil {
		t.Fatal(err)
	}
	quantity, err := money.ParseDecimal("1")
	if err != nil {
		t.Fatal(err)
	}
	stores := []*Store{firstStore, secondStore}
	services := []*accounting.Sales{
		accounting.NewSales(stores[0], salesLifecycleClock{now: testTime}, &prefixedPurchaseIDs{prefix: "adjustment-race-a"}),
		accounting.NewSales(stores[1], salesLifecycleClock{now: testTime}, &prefixedPurchaseIDs{prefix: "adjustment-race-b"}),
	}
	invoice, err := services[0].Create(ctx, testPreparer, sales.Draft{
		Type: sales.TypeInvoice, Customer: sales.Customer{CustomerID: "adjustment-race-customer", LegalName: "Race Customer"}, DocumentDate: testTime,
		Lines: []sales.Line{{Number: 1, Description: "Consulting", Quantity: quantity, Unit: "job", UnitPrice: money.THB(100000), UnitPriceSet: true, VATTreatment: tax.VATExcluded, VATRate: 700, VATRateSet: true}},
	}, "adjustment-race-invoice-create")
	if err != nil {
		t.Fatal(err)
	}
	invoice, err = services[0].Issue(ctx, testPreparer, invoice.ID, 1, "", "", "adjustment-race-invoice-issue")
	if err != nil {
		t.Fatal(err)
	}
	drafts := make([]sales.Document, 6)
	for i := range drafts {
		drafts[i], err = services[i%len(services)].CreateAdjustment(ctx, testPreparer, salesAdjustmentDraft(t, sales.TypeCreditNote, invoice, money.THB(1000)), fmt.Sprintf("adjustment-race-credit-create-%d", i))
		if err != nil {
			t.Fatal(err)
		}
	}
	type issueResult struct {
		record sales.Document
		err    error
	}
	start := make(chan struct{})
	results := make(chan issueResult, len(drafts))
	var wg sync.WaitGroup
	for i, draft := range drafts {
		service := accounting.NewSales(stores[i%len(stores)], salesLifecycleClock{now: testTime}, &prefixedPurchaseIDs{prefix: fmt.Sprintf("adjustment-race-issue-%d", i)})
		wg.Add(1)
		go func(service *accounting.Sales, draft sales.Document) {
			defer wg.Done()
			<-start
			record, err := service.Issue(ctx, testPreparer, draft.ID, 1, "", "", "adjustment-race-issue-"+draft.ID)
			results <- issueResult{record: record, err: err}
		}(service, draft)
	}
	close(start)
	wg.Wait()
	close(results)
	numbers := make(map[string]bool, len(drafts))
	for result := range results {
		if result.err != nil {
			t.Fatalf("concurrent adjustment issue = %v", result.err)
		}
		if numbers[result.record.Number] {
			t.Fatalf("duplicate adjustment number %s", result.record.Number)
		}
		numbers[result.record.Number] = true
	}
	for i := range drafts {
		want := fmt.Sprintf("CN-202611-%04d", i+1)
		if !numbers[want] {
			t.Errorf("issued adjustment numbers %v do not contain %s", numbers, want)
		}
	}
	var nextBefore uint64
	if err := firstStore.db.QueryRow(`SELECT next_value FROM numbering_sequences WHERE company_id = ? AND document_type = 'credit_note' AND period = '202611'`, testPreparer.CompanyID).Scan(&nextBefore); err != nil || nextBefore != uint64(len(drafts)+1) {
		t.Fatalf("number sequence after concurrent issues = %d, %v", nextBefore, err)
	}
	shared, err := services[0].CreateAdjustment(ctx, testPreparer, salesAdjustmentDraft(t, sales.TypeCreditNote, invoice, money.THB(1000)), "adjustment-race-shared-create")
	if err != nil {
		t.Fatal(err)
	}
	start = make(chan struct{})
	replayResults := make(chan issueResult, 2)
	for i, store := range stores {
		service := accounting.NewSales(store, salesLifecycleClock{now: testTime}, &prefixedPurchaseIDs{prefix: fmt.Sprintf("adjustment-race-replay-%d", i)})
		wg.Add(1)
		go func(service *accounting.Sales) {
			defer wg.Done()
			<-start
			record, err := service.Issue(ctx, testPreparer, shared.ID, 1, "", "", "adjustment-race-shared-issue")
			replayResults <- issueResult{record: record, err: err}
		}(service)
	}
	close(start)
	wg.Wait()
	close(replayResults)
	var replays []sales.Document
	for result := range replayResults {
		if result.err != nil {
			t.Fatalf("same-key adjustment issue = %v", result.err)
		}
		replays = append(replays, result.record)
	}
	if len(replays) != 2 || !reflect.DeepEqual(replays[0], replays[1]) || replays[0].Number != "CN-202611-0007" {
		t.Fatalf("same-key adjustment replays = %+v", replays)
	}
	var nextAfter uint64
	if err := firstStore.db.QueryRow(`SELECT next_value FROM numbering_sequences WHERE company_id = ? AND document_type = 'credit_note' AND period = '202611'`, testPreparer.CompanyID).Scan(&nextAfter); err != nil || nextAfter != nextBefore+1 {
		t.Fatalf("same-key replay sequence = %d after %d, %v", nextAfter, nextBefore, err)
	}
	var issueEvents int
	if err := firstStore.db.QueryRow(`SELECT COUNT(*) FROM audit_events WHERE company_id = ? AND aggregate_id = ? AND action = 'sales.issue'`, testPreparer.CompanyID, shared.ID).Scan(&issueEvents); err != nil || issueEvents != 1 {
		t.Fatalf("same-key replay issue audits = %d, %v", issueEvents, err)
	}
}

func TestSalesAdjustmentSourceVoidRequiresVoidingActiveAdjustments(t *testing.T) {
	for _, test := range []struct {
		name           string
		adjustmentType sales.Type
		taxSource      bool
	}{
		{name: "credit invoice", adjustmentType: sales.TypeCreditNote},
		{name: "debit tax invoice", adjustmentType: sales.TypeDebitNote, taxSource: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			store, service, preparer, approver, input := salesLifecycleFixture(t)
			input.Type = sales.TypeInvoice
			invoice, err := service.Create(ctx, preparer, input, test.name+"-invoice-create")
			if err != nil {
				t.Fatal(err)
			}
			invoice, err = service.Issue(ctx, preparer, invoice.ID, 1, "", "", test.name+"-invoice-issue")
			if err != nil {
				t.Fatal(err)
			}
			source := invoice
			if test.taxSource {
				taxInvoice, err := service.CreateTaxInvoice(ctx, approver, sales.TaxInvoiceDraft{SourceInvoiceID: invoice.ID, DocumentDate: testTime, TaxDate: testTime}, test.name+"-tax-create")
				if err != nil {
					t.Fatal(err)
				}
				owner := party.Actor{UserID: "owner", CompanyID: approver.CompanyID, Role: party.RoleOwner}
				source, err = service.Issue(ctx, owner, taxInvoice.ID, 1, "", "", test.name+"-tax-issue")
				if err != nil {
					t.Fatal(err)
				}
			}
			adjustment, err := service.CreateAdjustment(ctx, preparer, salesAdjustmentDraft(t, test.adjustmentType, source, money.THB(1000)), test.name+"-adjustment-create")
			if err != nil {
				t.Fatal(err)
			}
			adjustment, err = service.Issue(ctx, preparer, adjustment.ID, 1, "", "", test.name+"-adjustment-issue")
			if err != nil {
				t.Fatal(err)
			}
			sourceVoidKey := test.name + "-source-void"
			if _, err := service.Void(ctx, approver, source.ID, 2, "Source cancelled", sourceVoidKey); !errors.Is(err, sales.ErrInvalidTransition) {
				t.Fatalf("source void with issued adjustment = %v", err)
			}
			unchanged, err := service.Get(ctx, preparer, source.ID)
			if err != nil || !reflect.DeepEqual(unchanged, source) {
				t.Fatalf("rejected source void changed source = %+v, %v", unchanged, err)
			}
			events, err := service.Audit(ctx, approver, source.ID)
			if err != nil || len(events) != 2 {
				t.Fatalf("rejected source void audit = %+v, %v", events, err)
			}
			var idempotencyKeys int
			if err := store.db.QueryRow(`SELECT COUNT(*) FROM idempotency_keys WHERE company_id = ? AND key = ?`, preparer.CompanyID, sourceVoidKey).Scan(&idempotencyKeys); err != nil || idempotencyKeys != 0 {
				t.Fatalf("rejected source void idempotency keys = %d, %v", idempotencyKeys, err)
			}
			signed, err := adjustment.SignedAdjustmentTotals()
			if err != nil {
				t.Fatal(err)
			}
			report, err := service.IssuedTotal(ctx, preparer, nil, nil)
			if err != nil || report.Count != 2 || report.Totals.Gross != invoice.TotalSnapshot.Gross+signed.Gross {
				t.Fatalf("recognition after rejected source void = %+v, %v", report, err)
			}
			if _, err := service.Void(ctx, approver, adjustment.ID, 2, "Incorrect adjustment", test.name+"-adjustment-void"); err != nil {
				t.Fatal(err)
			}
			voided, err := service.Void(ctx, approver, source.ID, 2, "Source cancelled", sourceVoidKey)
			if err != nil || voided.Status != sales.StatusVoid || voided.Number != source.Number {
				t.Fatalf("source void after adjustment void = %+v, %v", voided, err)
			}
			replayed, err := service.Void(ctx, approver, source.ID, 2, "Source cancelled", sourceVoidKey)
			if err != nil || !reflect.DeepEqual(replayed, voided) {
				t.Fatalf("source void replay = %+v, %v", replayed, err)
			}
			events, err = service.Audit(ctx, approver, source.ID)
			actions := map[string]accounting.AuditEvent{}
			for _, event := range events {
				actions[event.Action] = event
			}
			if err != nil || len(events) != 3 || actions["sales.void"].After.Status != "void" {
				t.Fatalf("source void audit and replay = %+v, %v", events, err)
			}
			wantCount := 0
			wantGross := money.Money(0)
			if test.taxSource {
				wantCount = 1
				wantGross = invoice.TotalSnapshot.Gross
			}
			report, err = service.IssuedTotal(ctx, preparer, nil, nil)
			if err != nil || report.Count != wantCount || report.Totals.Gross != wantGross {
				t.Fatalf("recognition after dependent and source voids = %+v, %v", report, err)
			}
		})
	}
}

func TestSalesAdjustmentAfterSourceDueDateRoundTrip(t *testing.T) {
	ctx := context.Background()
	_, service, preparer, _, input := salesLifecycleFixture(t)
	input.Type = sales.TypeInvoice
	input.DueDate = input.DocumentDate.AddDate(0, 0, 1)
	invoice, err := service.Create(ctx, preparer, input, "after-due-invoice-create")
	if err != nil {
		t.Fatal(err)
	}
	invoice, err = service.Issue(ctx, preparer, invoice.ID, 1, "", "", "after-due-invoice-issue")
	if err != nil {
		t.Fatal(err)
	}
	draft := salesAdjustmentDraft(t, sales.TypeCreditNote, invoice, money.THB(1000))
	draft.DocumentDate = invoice.DueDate.AddDate(0, 0, 1)
	draft.TaxDate = draft.DocumentDate
	credit, err := service.CreateAdjustment(ctx, preparer, draft, "after-due-credit-create")
	if err != nil {
		t.Fatal(err)
	}
	if !credit.DocumentDate.Equal(draft.DocumentDate) || !credit.DueDate.IsZero() {
		t.Fatalf("adjustment dates = document %s, due %s", credit.DocumentDate, credit.DueDate)
	}
	loaded, err := service.Get(ctx, preparer, credit.ID)
	if err != nil || !loaded.DocumentDate.Equal(credit.DocumentDate) || !loaded.TaxDate.Equal(credit.TaxDate) || !loaded.DueDate.IsZero() ||
		!reflect.DeepEqual(loaded.AdjustmentLines, credit.AdjustmentLines) {
		t.Fatalf("after-due draft round trip = %+v, %v", loaded, err)
	}
	credit, err = service.Issue(ctx, preparer, credit.ID, 1, "", "", "after-due-credit-issue")
	if err != nil || credit.Number != "CN-202611-0001" || !credit.DueDate.IsZero() {
		t.Fatalf("after-due issued credit = %+v, %v", credit, err)
	}
	loaded, err = service.Get(ctx, preparer, credit.ID)
	if err != nil || !reflect.DeepEqual(loaded, credit) {
		t.Fatalf("after-due issued round trip = %+v, %v", loaded, err)
	}
}

func salesAdjustmentTaxChain(t *testing.T, prefix string) (*Store, *accounting.Sales, party.Actor, party.Actor, sales.Document, sales.Document) {
	t.Helper()
	ctx := context.Background()
	store, service, preparer, approver, input := salesLifecycleFixture(t)
	input.Type = sales.TypeInvoice
	invoice, err := service.Create(ctx, preparer, input, prefix+"-invoice-create")
	if err != nil {
		t.Fatal(err)
	}
	invoice, err = service.Issue(ctx, preparer, invoice.ID, 1, "", "", prefix+"-invoice-issue")
	if err != nil {
		t.Fatal(err)
	}
	taxInvoice, err := service.CreateTaxInvoice(ctx, approver, sales.TaxInvoiceDraft{SourceInvoiceID: invoice.ID, DocumentDate: testTime, TaxDate: testTime}, prefix+"-tax-create")
	if err != nil {
		t.Fatal(err)
	}
	owner := party.Actor{UserID: "owner", CompanyID: approver.CompanyID, Role: party.RoleOwner}
	taxInvoice, err = service.Issue(ctx, owner, taxInvoice.ID, 1, "", "", prefix+"-tax-issue")
	if err != nil {
		t.Fatal(err)
	}
	return store, service, preparer, approver, invoice, taxInvoice
}

func TestSalesAdjustmentChainBlocksRootInvoiceVoid(t *testing.T) {
	ctx := context.Background()
	store, service, preparer, approver, invoice, taxInvoice := salesAdjustmentTaxChain(t, "chain-root-void")
	debit, err := service.CreateAdjustment(ctx, preparer, salesAdjustmentDraft(t, sales.TypeDebitNote, taxInvoice, money.THB(1000)), "chain-root-debit-create")
	if err != nil {
		t.Fatal(err)
	}
	debit, err = service.Issue(ctx, preparer, debit.ID, 1, "", "", "chain-root-debit-issue")
	if err != nil {
		t.Fatal(err)
	}
	rootVoidKey := "chain-root-invoice-void"
	if _, err := service.Void(ctx, approver, invoice.ID, 2, "Root invoice cancelled", rootVoidKey); !errors.Is(err, sales.ErrInvalidTransition) {
		t.Fatalf("root invoice void with downstream debit = %v", err)
	}
	unchanged, err := service.Get(ctx, preparer, invoice.ID)
	if err != nil || !reflect.DeepEqual(unchanged, invoice) {
		t.Fatalf("rejected root void changed invoice = %+v, %v", unchanged, err)
	}
	events, err := service.Audit(ctx, approver, invoice.ID)
	if err != nil || len(events) != 2 {
		t.Fatalf("rejected root void audit = %+v, %v", events, err)
	}
	var voidKeys int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM idempotency_keys WHERE company_id = ? AND key = ?`, preparer.CompanyID, rootVoidKey).Scan(&voidKeys); err != nil || voidKeys != 0 {
		t.Fatalf("rejected root void idempotency keys = %d, %v", voidKeys, err)
	}
	var registryStatus, registryNumber string
	var registryVersion uint64
	if err := store.db.QueryRow(`SELECT status, document_number, source_revision FROM registry_entries
		WHERE company_id = ? AND record_type = 'sales_document' AND record_id = ?`, preparer.CompanyID, invoice.ID).Scan(&registryStatus, &registryNumber, &registryVersion); err != nil ||
		registryStatus != string(sales.StatusIssued) || registryNumber != invoice.Number || registryVersion != 2 {
		t.Fatalf("rejected root void registry = %s/%s/%d, %v", registryStatus, registryNumber, registryVersion, err)
	}
	signed, err := debit.SignedAdjustmentTotals()
	if err != nil {
		t.Fatal(err)
	}
	report, err := service.IssuedTotal(ctx, preparer, nil, nil)
	if err != nil || report.Count != 2 || report.Totals.Gross != invoice.TotalSnapshot.Gross+signed.Gross {
		t.Fatalf("recognition after rejected root void = %+v, %v", report, err)
	}
	if _, err := service.Void(ctx, approver, debit.ID, 2, "Incorrect debit", "chain-root-debit-void"); err != nil {
		t.Fatal(err)
	}
	voided, err := service.Void(ctx, approver, invoice.ID, 2, "Root invoice cancelled", rootVoidKey)
	if err != nil || voided.Status != sales.StatusVoid || voided.Number != invoice.Number {
		t.Fatalf("root invoice void after debit void = %+v, %v", voided, err)
	}
	report, err = service.IssuedTotal(ctx, preparer, nil, nil)
	if err != nil || report.Count != 0 || report.Totals != (sales.Totals{}) {
		t.Fatalf("recognition after debit and root voids = %+v, %v", report, err)
	}
}

func TestSalesAdjustmentTaxSourceRevalidatesRootInvoice(t *testing.T) {
	ctx := context.Background()
	store, service, preparer, approver, invoice, taxInvoice := salesAdjustmentTaxChain(t, "chain-root-revalidate")
	credit, err := service.CreateAdjustment(ctx, preparer, salesAdjustmentDraft(t, sales.TypeCreditNote, taxInvoice, money.THB(1000)), "chain-root-credit-create")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Void(ctx, approver, invoice.ID, 2, "Root invoice cancelled", "chain-root-revalidate-invoice-void"); err != nil {
		t.Fatal(err)
	}
	createKey := "chain-root-after-void-create"
	if _, err := service.CreateAdjustment(ctx, preparer, salesAdjustmentDraft(t, sales.TypeDebitNote, taxInvoice, money.THB(1000)), createKey); !errors.Is(err, sales.ErrInvalid) {
		t.Fatalf("create adjustment with void root invoice = %v", err)
	}
	var adjustmentDocuments, createEvents, createKeys int
	if err := store.db.QueryRow(`SELECT
		(SELECT COUNT(*) FROM sales_documents WHERE company_id = ? AND type IN ('credit_note', 'debit_note')),
		(SELECT COUNT(*) FROM audit_events WHERE company_id = ? AND action = 'sales.create_adjustment'),
		(SELECT COUNT(*) FROM idempotency_keys WHERE company_id = ? AND key = ?)`,
		preparer.CompanyID, preparer.CompanyID, preparer.CompanyID, createKey).Scan(&adjustmentDocuments, &createEvents, &createKeys); err != nil ||
		adjustmentDocuments != 1 || createEvents != 1 || createKeys != 0 {
		t.Fatalf("failed create effects = documents %d, audits %d, keys %d, %v", adjustmentDocuments, createEvents, createKeys, err)
	}
	issueKey := "chain-root-after-void-issue"
	if _, err := service.Issue(ctx, preparer, credit.ID, 1, "", "", issueKey); !errors.Is(err, sales.ErrInvalid) {
		t.Fatalf("issue adjustment with void root invoice = %v", err)
	}
	unchanged, err := service.Get(ctx, preparer, credit.ID)
	if err != nil || unchanged.Status != sales.StatusDraft || unchanged.Version != 1 || unchanged.Number != "" {
		t.Fatalf("failed issue changed adjustment = %+v, %v", unchanged, err)
	}
	var registryStatus, registryNumber string
	var registryVersion uint64
	if err := store.db.QueryRow(`SELECT status, document_number, source_revision FROM registry_entries
		WHERE company_id = ? AND record_type = 'sales_document' AND record_id = ?`, preparer.CompanyID, credit.ID).Scan(&registryStatus, &registryNumber, &registryVersion); err != nil ||
		registryStatus != string(sales.StatusDraft) || registryNumber != "" || registryVersion != 1 {
		t.Fatalf("failed issue registry = %s/%s/%d, %v", registryStatus, registryNumber, registryVersion, err)
	}
	var issueEvents, issueKeys, sequences int
	if err := store.db.QueryRow(`SELECT
		(SELECT COUNT(*) FROM audit_events WHERE company_id = ? AND aggregate_id = ? AND action = 'sales.issue'),
		(SELECT COUNT(*) FROM idempotency_keys WHERE company_id = ? AND key = ?),
		(SELECT COUNT(*) FROM numbering_sequences WHERE company_id = ? AND document_type = 'credit_note')`,
		preparer.CompanyID, credit.ID, preparer.CompanyID, issueKey, preparer.CompanyID).Scan(&issueEvents, &issueKeys, &sequences); err != nil ||
		issueEvents != 0 || issueKeys != 0 || sequences != 0 {
		t.Fatalf("failed issue effects = audits %d, keys %d, sequences %d, %v", issueEvents, issueKeys, sequences, err)
	}
	report, err := service.IssuedTotal(ctx, preparer, nil, nil)
	if err != nil || report.Count != 0 || report.Totals != (sales.Totals{}) {
		t.Fatalf("recognition with void root and draft adjustment = %+v, %v", report, err)
	}
}
