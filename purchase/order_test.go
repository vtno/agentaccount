package purchase_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/purchase"
	"agentaccount/tax"
)

var (
	preparer   = party.Actor{UserID: "user-preparer", CompanyID: "company-demo", Role: party.RolePreparer}
	approver   = party.Actor{UserID: "user-approver", CompanyID: "company-demo", Role: party.RoleApprover}
	fixedNow   = time.Date(2026, 11, 16, 9, 30, 0, 0, time.UTC)
	fixedDocOn = time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)
)

func completeDraft(t *testing.T) purchase.Draft {
	t.Helper()
	return purchase.Draft{
		Supplier: party.SupplierSnapshot{
			SupplierID: "sup-001", LegalName: "บริษัท ตัวอย่าง จำกัด", TaxID: "0105550000000", Branch: "00000",
		},
		Buyer: "Purchasing staff", DocumentDate: fixedDocOn, DueDate: fixedDocOn.AddDate(0, 0, 30), CreditDays: 30,
		Project: "Office renovation", Reference: "REF-042", Remarks: "Deliver to reception", InternalNotes: "Preferred supplier",
		Warehouse: "Bangkok", WithholdingRate: tax.MustRate("3"),
		Lines: []purchase.Line{
			{Number: 1, Description: "Software subscription", Quantity: decimal(t, "2"), Unit: "month", UnitPrice: money.THB(50000), VATTreatment: tax.VATExcluded, VATRate: tax.MustRate("7")},
			{Number: 2, Description: "ค่าจัดส่ง", Quantity: decimal(t, "1"), Unit: "trip", UnitPrice: money.THB(10000), Discount: money.THB(1000), VATTreatment: tax.VATNone, VATRateSet: true},
		},
	}
}

func newOrder(t *testing.T) purchase.Order {
	t.Helper()
	order, err := purchase.New("po-001", preparer, completeDraft(t), fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	return order
}

func issuerSnapshot() purchase.IssuerSnapshot {
	return purchase.IssuerSnapshot{
		LegalName: "บริษัท คิมิ จำกัด", Address: "123 ถนนสุขุมวิท กรุงเทพฯ", TaxID: "0105559999999", Branch: "00000",
		Language: "th", IncludeSignature: true, IncludeStamp: true,
	}
}

func issuedOrder(t *testing.T) purchase.Order {
	t.Helper()
	order := newOrder(t)
	if err := order.Issue(preparer, 1, "PO-202611-001", issuerSnapshot(), fixedNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	return order
}

func decimal(t *testing.T, value string) money.Decimal {
	t.Helper()
	result, err := money.ParseDecimal(value)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestPartialDraftsSaveAndPreview(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		input purchase.Draft
	}{
		{name: "empty"},
		{name: "party and terms only", input: purchase.Draft{Supplier: party.SupplierSnapshot{SupplierID: "sup-partial"}, Buyer: "Buyer", CreditDays: 30}},
		{name: "incomplete line", input: purchase.Draft{Lines: []purchase.Line{{Number: 1, Description: "Incomplete line"}}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			order, err := purchase.New("po-partial", preparer, test.input, fixedNow)
			if err != nil {
				t.Fatal(err)
			}
			if order.Status != purchase.StatusDraft || order.Version != 1 || !order.DocumentDate.IsZero() && test.input.DocumentDate.IsZero() {
				t.Fatalf("partial order metadata = %+v", order)
			}
			totals, err := order.Totals()
			if err != nil || totals != (purchase.Totals{}) {
				t.Fatalf("partial totals = %+v, %v", totals, err)
			}
		})
	}
}

func TestDraftStableLineNumbersTotalsIssueAndReceiving(t *testing.T) {
	t.Parallel()
	input := completeDraft(t)
	input.Lines[0].Number = 2
	input.Lines[1].Number = 3
	order, err := purchase.New("po-stable-lines", preparer, input, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if order.Lines[0].Number != 2 || order.Lines[1].Number != 3 {
		t.Fatalf("stable line order = %+v", order.Lines)
	}
	totals, err := order.Totals()
	if err != nil || totals.Gross.String() != "1160.00" || totals.Withholding.String() != "32.70" || totals.Net.String() != "1127.30" {
		t.Fatalf("nonconsecutive draft totals = %+v, %v", totals, err)
	}
	if !order.CanIssue() {
		t.Fatal("complete nonconsecutive draft should be issueable")
	}
	if err := order.Issue(preparer, 1, "PO-STABLE-LINES", issuerSnapshot(), fixedNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	receipt, err := order.Receive(preparer, 2, purchase.ReceiptInput{
		ID: "gr-stable-line", ReceiptDate: fixedDocOn.AddDate(0, 0, 1),
		Lines: []purchase.GoodsReceiptLine{{LineNumber: 2, Quantity: decimal(t, "1")}},
	}, fixedNow.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Lines[0].LineNumber != 2 || order.Lines[0].Number != 2 || order.Lines[0].Description != input.Lines[0].Description {
		t.Fatalf("receipt did not retain original line identity: receipt=%+v order=%+v", receipt.Lines, order.Lines)
	}
	remaining, err := order.Remaining(2)
	if err != nil {
		t.Fatal(err)
	}
	assertDecimal(t, remaining, "1")
}

func TestDraftValidationAndOptimisticEditing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		change    func(*purchase.Draft)
		wantLine  int
		wantField string
	}{
		{name: "negative quantity", change: func(d *purchase.Draft) { d.Lines[0].Quantity = decimal(t, "-1") }, wantLine: 0, wantField: "quantity"},
		{name: "duplicate line numbers", change: func(d *purchase.Draft) { d.Lines[1].Number = 1 }, wantLine: 1, wantField: "number"},
		{name: "zero line number", change: func(d *purchase.Draft) { d.Lines[1].Number = 0 }, wantLine: 1, wantField: "number"},
		{name: "negative credit days", change: func(d *purchase.Draft) { d.CreditDays = -1 }, wantLine: -1, wantField: "credit_days"},
		{name: "due before document", change: func(d *purchase.Draft) { d.DueDate = fixedDocOn.AddDate(0, 0, -1) }, wantLine: -1, wantField: "due_date"},
		{name: "inconsistent credit terms", change: func(d *purchase.Draft) { d.DueDate = fixedDocOn.AddDate(0, 0, 29) }, wantLine: -1, wantField: "due_date"},
		{name: "withholding rate", change: func(d *purchase.Draft) { d.WithholdingRate = tax.Rate(10001) }, wantLine: -1, wantField: "withholding_rate"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := completeDraft(t)
			test.change(&input)
			_, err := purchase.New("po-invalid", preparer, input, fixedNow)
			assertValidationError(t, err, test.wantLine, test.wantField)
		})
	}

	order, err := purchase.New("po-edit", preparer, purchase.Draft{}, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := order.Edit(preparer, 1, completeDraft(t), fixedNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if order.Version != 2 || len(order.Lines) != 2 || !order.UpdatedAt.Equal(fixedNow.Add(time.Minute)) {
		t.Fatalf("edited order = %+v", order)
	}
	before := order.Clone()
	if err := order.Edit(preparer, 1, purchase.Draft{}, fixedNow); !errors.Is(err, purchase.ErrStaleVersion) {
		t.Fatalf("stale edit error = %v", err)
	}
	if !reflect.DeepEqual(order, before) {
		t.Fatal("stale edit mutated the order")
	}
}

func TestCanIssueRequiresCompleteDraftWithoutIssuerSnapshot(t *testing.T) {
	t.Parallel()
	ready := newOrder(t)
	if ready.Number != "" || ready.Issuer != (purchase.IssuerSnapshot{}) {
		t.Fatal("new draft fixture unexpectedly has issued identity")
	}
	if !ready.CanIssue() {
		t.Fatal("commercially complete draft without number or issuer snapshot should be issueable")
	}
	ready.Status = purchase.StatusIssued
	if ready.CanIssue() {
		t.Fatal("issued order should not be issueable")
	}
	for _, test := range []struct {
		name   string
		change func(*purchase.Order)
	}{
		{name: "supplier", change: func(o *purchase.Order) { o.Supplier.LegalName = " " }},
		{name: "buyer", change: func(o *purchase.Order) { o.Buyer = "" }},
		{name: "document date", change: func(o *purchase.Order) { o.DocumentDate = time.Time{} }},
		{name: "lines", change: func(o *purchase.Order) { o.Lines = nil }},
		{name: "incomplete line", change: func(o *purchase.Order) { o.Lines[0].Description = "" }},
		{name: "terms", change: func(o *purchase.Order) { o.DueDate = o.DocumentDate.AddDate(0, 0, -1) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			order := newOrder(t)
			test.change(&order)
			if order.CanIssue() {
				t.Fatal("incomplete draft should not be issueable")
			}
		})
	}
}

func TestCanIssueRejectsAggregateTotalOverflow(t *testing.T) {
	t.Parallel()
	maximum := money.THB(9223372036854775807)
	lines := []purchase.Line{
		{Number: 1, Description: "Maximum valid line A", Quantity: decimal(t, "1"), Unit: "job", UnitPrice: maximum, UnitPriceSet: true, VATTreatment: tax.VATNone, VATRateSet: true},
		{Number: 2, Description: "Maximum valid line B", Quantity: decimal(t, "1"), Unit: "job", UnitPrice: maximum, UnitPriceSet: true, VATTreatment: tax.VATNone, VATRateSet: true},
	}
	for i := range lines {
		input := completeDraft(t)
		input.WithholdingRate = 0
		line := lines[i]
		line.Number = 1
		input.Lines = []purchase.Line{line}
		order, err := purchase.New("po-issue-single-maximum", preparer, input, fixedNow)
		if err != nil {
			t.Fatal(err)
		}
		if !order.CanIssue() {
			t.Fatalf("individually valid maximum line %d should be issueable", i)
		}
	}
	input := completeDraft(t)
	input.WithholdingRate = 0
	input.Lines = lines
	order, err := purchase.New("po-issue-aggregate-overflow", preparer, input, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	before := order.Clone()
	if order.CanIssue() {
		t.Fatal("draft whose aggregate totals overflow should not be issueable")
	}
	if !reflect.DeepEqual(order, before) {
		t.Fatal("issue availability check mutated the order")
	}
	if err := order.Issue(preparer, 1, "PO-OVERFLOW", issuerSnapshot(), fixedNow); err == nil {
		t.Fatal("actual issuance unexpectedly accepted overflowing aggregate totals")
	}
	if !reflect.DeepEqual(order, before) {
		t.Fatal("failed issuance mutated the order")
	}
}

func TestIssueRequiresCompleteCommercialData(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		change       func(*purchase.Draft)
		changeIssuer func(*purchase.IssuerSnapshot)
		number       string
		wantLine     int
		wantField    string
	}{
		{name: "issuer legal name", changeIssuer: func(i *purchase.IssuerSnapshot) { i.LegalName = " " }, wantLine: -1, wantField: "issuer_legal_name"},
		{name: "issuer address", changeIssuer: func(i *purchase.IssuerSnapshot) { i.Address = "" }, wantLine: -1, wantField: "issuer_address"},
		{name: "issuer tax ID", changeIssuer: func(i *purchase.IssuerSnapshot) { i.TaxID = "" }, wantLine: -1, wantField: "issuer_tax_id"},
		{name: "issuer branch", changeIssuer: func(i *purchase.IssuerSnapshot) { i.Branch = "" }, wantLine: -1, wantField: "issuer_branch"},
		{name: "issuer language", changeIssuer: func(i *purchase.IssuerSnapshot) { i.Language = " " }, wantLine: -1, wantField: "issuer_language"},
		{name: "supplier ID", change: func(d *purchase.Draft) { d.Supplier.SupplierID = "" }, wantLine: -1, wantField: "supplier_id"},
		{name: "supplier name", change: func(d *purchase.Draft) { d.Supplier.LegalName = " " }, wantLine: -1, wantField: "supplier_name"},
		{name: "buyer", change: func(d *purchase.Draft) { d.Buyer = "" }, wantLine: -1, wantField: "buyer"},
		{name: "document date", change: func(d *purchase.Draft) { d.DocumentDate = time.Time{}; d.DueDate = time.Time{}; d.CreditDays = 0 }, wantLine: -1, wantField: "document_date"},
		{name: "lines", change: func(d *purchase.Draft) { d.Lines = nil }, wantLine: -1, wantField: "lines"},
		{name: "complete line", change: func(d *purchase.Draft) { d.Lines[0].Description = "" }, wantLine: 0, wantField: "description"},
		{name: "unit price presence", change: func(d *purchase.Draft) { d.Lines[0].UnitPrice = 0; d.Lines[0].UnitPriceSet = false }, wantLine: 0, wantField: "unit_price"},
		{name: "VAT rate presence", change: func(d *purchase.Draft) { d.Lines[0].VATRate = 0; d.Lines[0].VATRateSet = false }, wantLine: 0, wantField: "vat_rate"},
		{name: "document number", number: " ", wantLine: -1, wantField: "number"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := completeDraft(t)
			if test.change != nil {
				test.change(&input)
			}
			issuer := issuerSnapshot()
			if test.changeIssuer != nil {
				test.changeIssuer(&issuer)
			}
			order, err := purchase.New("po-incomplete", preparer, input, fixedNow)
			if err != nil {
				t.Fatal(err)
			}
			number := test.number
			if number == "" {
				number = "PO-INCOMPLETE"
			}
			before := order.Clone()
			err = order.Issue(preparer, 1, number, issuer, fixedNow)
			assertValidationError(t, err, test.wantLine, test.wantField)
			if !reflect.DeepEqual(order, before) {
				t.Fatal("failed issue mutated the order")
			}
		})
	}
}

func TestExactTotalsAndIssueSnapshotImmutability(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(*purchase.Draft)
		want   purchase.Totals
	}{
		{
			name:   "multiple VAT and non VAT lines",
			change: func(d *purchase.Draft) {},
			want:   purchase.Totals{Subtotal: money.THB(110000), Discount: money.THB(1000), TaxableBase: money.THB(109000), VAT: money.THB(7000), Gross: money.THB(116000), Withholding: money.THB(3270), Net: money.THB(112730)},
		},
		{
			name: "VAT included without withholding",
			change: func(d *purchase.Draft) {
				d.WithholdingRate = 0
				d.Lines = []purchase.Line{{Number: 1, Description: "Included VAT", Quantity: decimal(t, "1"), Unit: "job", UnitPrice: money.THB(10700), VATTreatment: tax.VATIncluded, VATRate: tax.MustRate("7")}}
			},
			want: purchase.Totals{Subtotal: money.THB(10700), TaxableBase: money.THB(10000), VAT: money.THB(700), Gross: money.THB(10700), Net: money.THB(10700)},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := completeDraft(t)
			test.change(&input)
			order, err := purchase.New("po-totals", preparer, input, fixedNow)
			if err != nil {
				t.Fatal(err)
			}
			draftTotals, err := order.Totals()
			if err != nil || draftTotals != test.want {
				t.Fatalf("draft totals = %+v, %v, want %+v", draftTotals, err, test.want)
			}
			if err := order.Issue(preparer, 1, "PO-EXACT", issuerSnapshot(), fixedNow.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			issuedTotals, err := order.Totals()
			if err != nil || issuedTotals != test.want || order.TotalSnapshot != test.want {
				t.Fatalf("issued totals = %+v, snapshot = %+v, %v", issuedTotals, order.TotalSnapshot, err)
			}
		})
	}

	input := completeDraft(t)
	order, err := purchase.New("po-snapshot", preparer, input, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	input.Supplier.LegalName = "Changed supplier"
	input.Lines[0].Description = "Changed source line"
	if order.Supplier.LegalName == input.Supplier.LegalName || order.Lines[0].Description == input.Lines[0].Description {
		t.Fatal("draft retained mutable input aliases")
	}
	issuer := issuerSnapshot()
	if err := order.Issue(preparer, 1, "PO-SNAPSHOT", issuer, fixedNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	frozenIssuer := issuerSnapshot()
	if order.Status != purchase.StatusIssued || order.Number != "PO-SNAPSHOT" || order.Version != 2 ||
		order.IssuedBy != preparer.UserID || !order.IssuedAt.Equal(fixedNow.Add(time.Minute)) ||
		order.RoundingPolicy != tax.RoundingPolicyTHBHalfUpV1 || len(order.LineTotalSnapshots) != 2 ||
		order.Issuer != frozenIssuer || order.Buyer != "Purchasing staff" {
		t.Fatalf("issued metadata = %+v", order)
	}
	issuer.LegalName = "Changed company"
	issuer.Address = "Changed address"
	issuer.TaxID = "changed-tax-id"
	issuer.Branch = "changed-branch"
	issuer.Language = "en"
	issuer.IncludeSignature = false
	issuer.IncludeStamp = false
	if order.Issuer != frozenIssuer {
		t.Fatalf("issuer snapshot changed with source data: %+v", order.Issuer)
	}
	clone := order.Clone()
	clone.Issuer = issuer
	if order.Issuer != frozenIssuer {
		t.Fatal("issuer snapshot changed through an order clone")
	}
	before := order.Clone()
	if err := order.Edit(preparer, 2, completeDraft(t), fixedNow); !errors.Is(err, purchase.ErrInvalidTransition) {
		t.Fatalf("issued edit error = %v", err)
	}
	if !reflect.DeepEqual(order, before) {
		t.Fatal("rejected issued edit mutated the order")
	}
	lineTotals, err := order.LineTotals()
	if err != nil {
		t.Fatal(err)
	}
	lineTotals[0].Gross = 0
	again, err := order.LineTotals()
	if err != nil || again[0].Gross == 0 {
		t.Fatal("line total snapshot was not returned as a copy")
	}
}

func TestIssueAllowsExplicitZeroPricedLine(t *testing.T) {
	t.Parallel()
	input := completeDraft(t)
	input.WithholdingRate = 0
	input.Lines = []purchase.Line{{Number: 1, Description: "Included service", Quantity: decimal(t, "1"), Unit: "job", UnitPriceSet: true, VATTreatment: tax.VATNone, VATRateSet: true}}
	order, err := purchase.New("po-zero", preparer, input, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := order.Issue(preparer, 1, "PO-ZERO", issuerSnapshot(), fixedNow); err != nil {
		t.Fatalf("explicit zero-priced line could not be issued: %v", err)
	}
	if order.TotalSnapshot.Gross != 0 {
		t.Fatalf("zero-priced gross = %s", order.TotalSnapshot.Gross)
	}
}

func TestCloseAndVoidPreserveHistory(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		action     func(*purchase.Order) error
		wantStatus purchase.Status
	}{
		{name: "close without receiving", action: func(o *purchase.Order) error {
			return o.Close(approver, 2, "All services delivered", fixedNow.Add(2*time.Minute))
		}, wantStatus: purchase.StatusClosed},
		{name: "void", action: func(o *purchase.Order) error {
			return o.Void(approver, 2, "Entered in error", fixedNow.Add(2*time.Minute))
		}, wantStatus: purchase.StatusVoid},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			order := issuedOrder(t)
			totals := order.TotalSnapshot
			if err := test.action(&order); err != nil {
				t.Fatal(err)
			}
			if order.Status != test.wantStatus || order.Version != 3 || order.TotalSnapshot != totals || order.Number != "PO-202611-001" {
				t.Fatalf("finalized order = %+v", order)
			}
			switch test.wantStatus {
			case purchase.StatusClosed:
				if order.ClosedBy != approver.UserID || order.CloseReason != "All services delivered" || order.ClosedAt.IsZero() {
					t.Fatalf("closing metadata = %+v", order)
				}
				if err := order.Void(approver, 3, "Too late", fixedNow); !errors.Is(err, purchase.ErrInvalidTransition) {
					t.Fatalf("closed void error = %v", err)
				}
			case purchase.StatusVoid:
				if order.VoidedBy != approver.UserID || order.VoidReason != "Entered in error" || order.VoidedAt.IsZero() {
					t.Fatalf("void metadata = %+v", order)
				}
				if err := order.Close(approver, 3, "Too late", fixedNow); !errors.Is(err, purchase.ErrInvalidTransition) {
					t.Fatalf("void close error = %v", err)
				}
			}
		})
	}
}

func TestLifecycleAuthorizationAndVersions(t *testing.T) {
	t.Parallel()
	if _, err := purchase.New("po-denied", approver, purchase.Draft{}, fixedNow); !errors.Is(err, purchase.ErrPermission) {
		t.Fatalf("approver create error = %v", err)
	}
	tests := []struct {
		name      string
		actor     party.Actor
		version   uint64
		reason    string
		action    string
		wantError error
		wantField string
	}{
		{name: "issue role", actor: approver, version: 1, action: "issue", wantError: purchase.ErrPermission},
		{name: "close role", actor: preparer, version: 2, reason: "Done", action: "close", wantError: purchase.ErrPermission},
		{name: "void company", actor: party.Actor{UserID: "owner-other", CompanyID: "company-other", Role: party.RoleOwner}, version: 2, reason: "Cancel", action: "void", wantError: purchase.ErrPermission},
		{name: "close version", actor: approver, version: 1, reason: "Done", action: "close", wantError: purchase.ErrStaleVersion},
		{name: "close reason", actor: approver, version: 2, reason: " ", action: "close", wantError: purchase.ErrInvalid, wantField: "reason"},
		{name: "void reason", actor: approver, version: 2, action: "void", wantError: purchase.ErrInvalid, wantField: "reason"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			order := newOrder(t)
			if test.action != "issue" {
				if err := order.Issue(preparer, 1, "PO-AUTH", issuerSnapshot(), fixedNow); err != nil {
					t.Fatal(err)
				}
			}
			before := order.Clone()
			var err error
			switch test.action {
			case "issue":
				err = order.Issue(test.actor, test.version, "PO-DENIED", issuerSnapshot(), fixedNow)
			case "close":
				err = order.Close(test.actor, test.version, test.reason, fixedNow)
			case "void":
				err = order.Void(test.actor, test.version, test.reason, fixedNow)
			}
			if !errors.Is(err, test.wantError) {
				t.Fatalf("error = %v, want %v", err, test.wantError)
			}
			if test.wantField != "" {
				assertValidationError(t, err, -1, test.wantField)
			}
			if !reflect.DeepEqual(order, before) {
				t.Fatal("rejected lifecycle action mutated the order")
			}
		})
	}

	draft := newOrder(t)
	if err := draft.Close(approver, 1, "Not issued", fixedNow); !errors.Is(err, purchase.ErrInvalidTransition) {
		t.Fatalf("draft close error = %v", err)
	}
	if err := draft.Void(approver, 1, "Not issued", fixedNow); !errors.Is(err, purchase.ErrInvalidTransition) {
		t.Fatalf("draft void error = %v", err)
	}
	crossCompany := preparer
	crossCompany.CompanyID = "company-other"
	before := draft.Clone()
	if err := draft.Edit(crossCompany, 1, purchase.Draft{}, fixedNow); !errors.Is(err, purchase.ErrPermission) {
		t.Fatalf("cross-company edit error = %v", err)
	}
	if !reflect.DeepEqual(draft, before) {
		t.Fatal("cross-company edit mutated the draft")
	}
}

func assertValidationError(t *testing.T, err error, line int, field string) {
	t.Helper()
	if !errors.Is(err, purchase.ErrInvalid) {
		t.Fatalf("error = %v, want invalid purchase order", err)
	}
	var validation *purchase.ValidationError
	if !errors.As(err, &validation) {
		t.Fatalf("error = %T %v, want ValidationError", err, err)
	}
	if validation.Line != line || validation.Field != field {
		t.Fatalf("validation = line %d field %q, want line %d field %q", validation.Line, validation.Field, line, field)
	}
}
