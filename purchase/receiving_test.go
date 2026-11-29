package purchase_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/purchase"
)

func receivingOrder(t *testing.T) purchase.Order {
	t.Helper()
	input := completeDraft(t)
	input.Lines[0].Quantity = decimal(t, "10")
	input.Lines[1].Quantity = decimal(t, "2.5")
	order, err := purchase.New("po-receiving", preparer, input, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := order.Issue(preparer, 1, "PO-RECEIVING", issuerSnapshot(), fixedNow); err != nil {
		t.Fatal(err)
	}
	return order
}

func TestMultiplePartialReceiptsAndRemainingQuantities(t *testing.T) {
	t.Parallel()
	order := receivingOrder(t)
	issuer := order.Issuer
	supplier := order.Supplier
	lines := append([]purchase.Line(nil), order.Lines...)
	totals := order.TotalSnapshot
	lineTotals := append([]purchase.LineTotals(nil), order.LineTotalSnapshots...)
	firstInput := purchase.ReceiptInput{
		ID: "gr-001", ReceiptDate: fixedDocOn.AddDate(0, 0, 1), Warehouse: "Bangkok", Note: "First delivery",
		Lines: []purchase.GoodsReceiptLine{{LineNumber: 1, Quantity: decimal(t, "2.25"), Warehouse: "A-01"}, {LineNumber: 2, Quantity: decimal(t, "0.5")}},
	}
	first, err := order.Receive(preparer, 2, firstInput, fixedNow.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != "gr-001" || first.CompanyID != order.CompanyID || first.PurchaseOrderID != order.ID ||
		first.Version != 1 || first.Status != purchase.ReceiptStatusReceived || first.Supplier != supplier ||
		first.Warehouse != "Bangkok" || first.CreatedBy != preparer.UserID || !first.CreatedAt.Equal(fixedNow.Add(time.Minute)) {
		t.Fatalf("first receipt = %+v", first)
	}
	firstInput.Lines[0].Quantity = decimal(t, "99")
	first.Lines[0].Quantity = decimal(t, "88")
	if order.Receipts[0].Lines[0].Quantity.String() != "2.25" {
		t.Fatal("receipt retained mutable input or result aliases")
	}
	second, err := order.Receive(preparer, 3, purchase.ReceiptInput{
		ID: "gr-002", ReceiptDate: fixedDocOn.AddDate(0, 0, 2), Warehouse: "Bangkok",
		Lines: []purchase.GoodsReceiptLine{{LineNumber: 1, Quantity: decimal(t, "3.75")}},
	}, fixedNow.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != "gr-002" || order.Version != 4 || len(order.Receipts) != 2 {
		t.Fatalf("second receipt = %+v, order version %d", second, order.Version)
	}
	remaining, err := order.RemainingQuantities()
	if err != nil {
		t.Fatal(err)
	}
	assertDecimal(t, remaining[1], "4")
	assertDecimal(t, remaining[2], "2")
	if order.Issuer != issuer || order.Supplier != supplier || !reflect.DeepEqual(order.Lines, lines) || order.TotalSnapshot != totals ||
		!reflect.DeepEqual(order.LineTotalSnapshots, lineTotals) || order.WithholdingRate != completeDraft(t).WithholdingRate {
		t.Fatal("receiving changed financial or party snapshots")
	}

	_, err = order.Receive(preparer, 4, purchase.ReceiptInput{
		ID: "gr-003", ReceiptDate: fixedDocOn.AddDate(0, 0, 3), Warehouse: "Chiang Mai",
		Lines: []purchase.GoodsReceiptLine{{LineNumber: 1, Quantity: remaining[1]}, {LineNumber: 2, Quantity: remaining[2]}},
	}, fixedNow.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	remaining, err = order.RemainingQuantities()
	if err != nil {
		t.Fatal(err)
	}
	assertDecimal(t, remaining[1], "0")
	assertDecimal(t, remaining[2], "0")

	before := order.Clone()
	clone := order.Clone()
	clone.Receipts[0].Lines[0].Quantity = decimal(t, "100")
	if !reflect.DeepEqual(order, before) {
		t.Fatal("order clone retained receipt line aliases")
	}
	if err := order.Close(approver, 5, "Received in full", fixedNow.Add(4*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(order.Receipts) != 3 || order.TotalSnapshot != totals {
		t.Fatal("closing deleted receiving or financial history")
	}
}

func TestCanReceiveRequiresPositiveRemainingQuantity(t *testing.T) {
	t.Parallel()
	draft := newOrder(t)
	if draft.CanReceive() {
		t.Fatal("draft order should not accept receiving")
	}
	order := receivingOrder(t)
	if !order.CanReceive() {
		t.Fatal("issued order with unreceived quantities should accept receiving")
	}
	if _, err := order.Receive(preparer, 2, purchase.ReceiptInput{
		ID: "gr-availability-partial", ReceiptDate: fixedDocOn,
		Lines: []purchase.GoodsReceiptLine{{LineNumber: 1, Quantity: decimal(t, "10")}},
	}, fixedNow); err != nil {
		t.Fatal(err)
	}
	if !order.CanReceive() {
		t.Fatal("partially received order should accept receiving against another line")
	}
	if _, err := order.Receive(preparer, 3, purchase.ReceiptInput{
		ID: "gr-availability-final", ReceiptDate: fixedDocOn,
		Lines: []purchase.GoodsReceiptLine{{LineNumber: 2, Quantity: decimal(t, "2.5")}},
	}, fixedNow); err != nil {
		t.Fatal(err)
	}
	if order.CanReceive() {
		t.Fatal("fully received order should not accept another receipt")
	}
}

func TestCanReceiveRejectsInvalidStatesAndCalculations(t *testing.T) {
	t.Parallel()
	closed := issuedOrder(t)
	if err := closed.Close(approver, 2, "Complete", fixedNow); err != nil {
		t.Fatal(err)
	}
	if closed.CanReceive() {
		t.Fatal("closed order should not accept receiving")
	}
	voided := issuedOrder(t)
	if err := voided.Void(approver, 2, "Cancelled", fixedNow); err != nil {
		t.Fatal(err)
	}
	if voided.CanReceive() {
		t.Fatal("void order should not accept receiving")
	}
	negative := receivingOrder(t)
	negative.Receipts = []purchase.GoodsReceipt{{Lines: []purchase.GoodsReceiptLine{{LineNumber: 1, Quantity: decimal(t, "11")}}}}
	if negative.CanReceive() {
		t.Fatal("negative remaining state should not accept receiving")
	}
	overflow := receivingOrder(t)
	maximum := decimal(t, "9223372036854775807")
	overflow.Lines[0].Quantity = maximum
	overflow.Receipts = []purchase.GoodsReceipt{
		{Lines: []purchase.GoodsReceiptLine{{LineNumber: 1, Quantity: maximum}}},
		{Lines: []purchase.GoodsReceiptLine{{LineNumber: 1, Quantity: maximum}}},
	}
	if overflow.CanReceive() {
		t.Fatal("invalid remaining calculation should not accept receiving")
	}
}

func TestReceivingValidation(t *testing.T) {
	t.Parallel()
	valid := func(t *testing.T) purchase.ReceiptInput {
		return purchase.ReceiptInput{ID: "gr-valid", ReceiptDate: fixedDocOn, Warehouse: "Bangkok", Lines: []purchase.GoodsReceiptLine{{LineNumber: 1, Quantity: decimal(t, "1")}}}
	}
	tests := []struct {
		name      string
		change    func(*purchase.ReceiptInput)
		wantLine  int
		wantField string
	}{
		{name: "ID", change: func(r *purchase.ReceiptInput) { r.ID = " " }, wantLine: -1, wantField: "id"},
		{name: "date", change: func(r *purchase.ReceiptInput) { r.ReceiptDate = time.Time{} }, wantLine: -1, wantField: "receipt_date"},
		{name: "lines", change: func(r *purchase.ReceiptInput) { r.Lines = nil }, wantLine: -1, wantField: "lines"},
		{name: "unknown line", change: func(r *purchase.ReceiptInput) { r.Lines[0].LineNumber = 99 }, wantLine: 0, wantField: "line_number"},
		{name: "zero quantity", change: func(r *purchase.ReceiptInput) { r.Lines[0].Quantity = money.Decimal{} }, wantLine: 0, wantField: "quantity"},
		{name: "negative quantity", change: func(r *purchase.ReceiptInput) { r.Lines[0].Quantity = decimal(t, "-0.001") }, wantLine: 0, wantField: "quantity"},
		{name: "over receipt", change: func(r *purchase.ReceiptInput) { r.Lines[0].Quantity = decimal(t, "10.000001") }, wantLine: 0, wantField: "quantity"},
		{name: "duplicate line", change: func(r *purchase.ReceiptInput) { r.Lines = append(r.Lines, r.Lines[0]) }, wantLine: 1, wantField: "line_number"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			order := receivingOrder(t)
			input := valid(t)
			test.change(&input)
			before := order.Clone()
			_, err := order.Receive(preparer, 2, input, fixedNow)
			assertValidationError(t, err, test.wantLine, test.wantField)
			if !reflect.DeepEqual(order, before) {
				t.Fatal("failed receipt mutated the order")
			}
		})
	}
}

func TestCumulativeOverReceiptIsRejected(t *testing.T) {
	t.Parallel()
	order := receivingOrder(t)
	for _, receipt := range []struct {
		id       string
		quantity string
		version  uint64
	}{{"gr-part-1", "1.5", 2}, {"gr-part-2", "8.5", 3}} {
		_, err := order.Receive(preparer, receipt.version, purchase.ReceiptInput{
			ID: receipt.id, ReceiptDate: fixedDocOn, Warehouse: "Bangkok",
			Lines: []purchase.GoodsReceiptLine{{LineNumber: 1, Quantity: decimal(t, receipt.quantity)}},
		}, fixedNow)
		if err != nil {
			t.Fatal(err)
		}
	}
	before := order.Clone()
	_, err := order.Receive(preparer, 4, purchase.ReceiptInput{
		ID: "gr-over", ReceiptDate: fixedDocOn, Warehouse: "Bangkok",
		Lines: []purchase.GoodsReceiptLine{{LineNumber: 1, Quantity: decimal(t, "0.000001")}},
	}, fixedNow)
	assertValidationError(t, err, 0, "quantity")
	if !reflect.DeepEqual(order, before) {
		t.Fatal("cumulative over-receipt mutated the order")
	}
}

func TestReceivingStatusesActorsAndVersions(t *testing.T) {
	t.Parallel()
	input := func(t *testing.T) purchase.ReceiptInput {
		return purchase.ReceiptInput{ID: "gr-auth", ReceiptDate: fixedDocOn, Warehouse: "Bangkok", Lines: []purchase.GoodsReceiptLine{{LineNumber: 1, Quantity: decimal(t, "1")}}}
	}
	t.Run("draft", func(t *testing.T) {
		order := newOrder(t)
		if _, err := order.Receive(preparer, 1, input(t), fixedNow); !errors.Is(err, purchase.ErrInvalidTransition) {
			t.Fatalf("draft receiving error = %v", err)
		}
	})
	t.Run("closed", func(t *testing.T) {
		order := issuedOrder(t)
		if err := order.Close(approver, 2, "Complete", fixedNow); err != nil {
			t.Fatal(err)
		}
		if _, err := order.Receive(preparer, 3, input(t), fixedNow); !errors.Is(err, purchase.ErrInvalidTransition) {
			t.Fatalf("closed receiving error = %v", err)
		}
	})
	t.Run("void", func(t *testing.T) {
		order := issuedOrder(t)
		if err := order.Void(approver, 2, "Cancelled", fixedNow); err != nil {
			t.Fatal(err)
		}
		if _, err := order.Receive(preparer, 3, input(t), fixedNow); !errors.Is(err, purchase.ErrInvalidTransition) {
			t.Fatalf("void receiving error = %v", err)
		}
	})
	tests := []struct {
		name      string
		actor     party.Actor
		version   uint64
		wantError error
	}{
		{name: "approver cannot receive", actor: approver, version: 2, wantError: purchase.ErrPermission},
		{name: "cross company", actor: party.Actor{UserID: "owner-other", CompanyID: "company-other", Role: party.RoleOwner}, version: 2, wantError: purchase.ErrPermission},
		{name: "invalid actor", actor: party.Actor{Role: party.RoleOwner}, version: 2, wantError: purchase.ErrPermission},
		{name: "stale version", actor: preparer, version: 1, wantError: purchase.ErrStaleVersion},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			order := issuedOrder(t)
			before := order.Clone()
			_, err := order.Receive(test.actor, test.version, input(t), fixedNow)
			if !errors.Is(err, test.wantError) {
				t.Fatalf("receiving error = %v, want %v", err, test.wantError)
			}
			if !reflect.DeepEqual(order, before) {
				t.Fatal("rejected receiving mutated the order")
			}
		})
	}
}

func TestRemainingRejectsUnknownLine(t *testing.T) {
	t.Parallel()
	order := issuedOrder(t)
	_, err := order.Remaining(99)
	assertValidationError(t, err, -1, "line_number")
}

func assertDecimal(t *testing.T, got money.Decimal, want string) {
	t.Helper()
	if got.String() != want {
		t.Fatalf("quantity = %s, want %s", got, want)
	}
}

func TestReceivingAllowsOptionalWarehouse(t *testing.T) {
	t.Parallel()
	order := receivingOrder(t)
	receipt, err := order.Receive(preparer, 2, purchase.ReceiptInput{
		ID: "gr-no-warehouse", ReceiptDate: fixedDocOn,
		Lines: []purchase.GoodsReceiptLine{{LineNumber: 1, Quantity: decimal(t, "1.25")}},
	}, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Warehouse != "" || receipt.Lines[0].Warehouse != "" {
		t.Fatalf("optional warehouse was populated unexpectedly: %+v", receipt)
	}
	remaining, err := order.Remaining(1)
	if err != nil {
		t.Fatal(err)
	}
	assertDecimal(t, remaining, "8.75")
}

func TestReceivingRejectsDuplicateReceiptID(t *testing.T) {
	t.Parallel()
	order := receivingOrder(t)
	input := purchase.ReceiptInput{ID: "gr-unique", ReceiptDate: fixedDocOn, Lines: []purchase.GoodsReceiptLine{{LineNumber: 1, Quantity: decimal(t, "1")}}}
	if _, err := order.Receive(preparer, 2, input, fixedNow); err != nil {
		t.Fatal(err)
	}
	before := order.Clone()
	_, err := order.Receive(preparer, 3, input, fixedNow.Add(time.Minute))
	assertValidationError(t, err, -1, "id")
	if !reflect.DeepEqual(order, before) {
		t.Fatal("duplicate receipt ID mutated the order")
	}
}
