package purchase

import (
	"strings"
	"time"

	"agentaccount/money"
	"agentaccount/party"
)

type ReceiptStatus string

const ReceiptStatusReceived ReceiptStatus = "received"

type GoodsReceiptLine struct {
	LineNumber int
	Quantity   money.Decimal
	Warehouse  string
}

type ReceiptInput struct {
	ID          string
	ReceiptDate time.Time
	Warehouse   string
	Note        string
	Lines       []GoodsReceiptLine
}

type GoodsReceipt struct {
	ID              string
	CompanyID       string
	PurchaseOrderID string
	Version         uint64
	Status          ReceiptStatus
	Supplier        party.SupplierSnapshot
	ReceiptDate     time.Time
	Warehouse       string
	Note            string
	Lines           []GoodsReceiptLine
	CreatedBy       string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func (o *Order) Receive(actor party.Actor, expectedVersion uint64, input ReceiptInput, now time.Time) (GoodsReceipt, error) {
	if !actor.CanPrepare() || actor.CompanyID != o.CompanyID {
		return GoodsReceipt{}, ErrPermission
	}
	if err := o.checkVersion(expectedVersion); err != nil {
		return GoodsReceipt{}, err
	}
	if o.Status != StatusIssued {
		return GoodsReceipt{}, ErrInvalidTransition
	}
	receipt := GoodsReceipt{
		ID: strings.TrimSpace(input.ID), CompanyID: o.CompanyID, PurchaseOrderID: o.ID,
		Version: 1, Status: ReceiptStatusReceived, Supplier: o.Supplier,
		ReceiptDate: dateOnly(input.ReceiptDate), Warehouse: strings.TrimSpace(input.Warehouse), Note: input.Note,
		Lines:     append([]GoodsReceiptLine(nil), input.Lines...),
		CreatedBy: actor.UserID, CreatedAt: now.UTC(), UpdatedAt: now.UTC(),
	}
	switch {
	case receipt.ID == "":
		return GoodsReceipt{}, validationError(-1, "id", "goods receipt ID is required")
	case receipt.ReceiptDate.IsZero():
		return GoodsReceipt{}, validationError(-1, "receipt_date", "receipt date is required")
	case len(receipt.Lines) == 0:
		return GoodsReceipt{}, validationError(-1, "lines", "at least one receipt line is required")
	}
	for _, existing := range o.Receipts {
		if existing.ID == receipt.ID {
			return GoodsReceipt{}, validationError(-1, "id", "goods receipt ID already exists")
		}
	}

	seen := make(map[int]bool)
	for i := range receipt.Lines {
		line := &receipt.Lines[i]
		line.Warehouse = strings.TrimSpace(line.Warehouse)
		ordered, ok := o.line(line.LineNumber)
		switch {
		case !ok:
			return GoodsReceipt{}, validationError(i, "line_number", "purchase order line does not exist")
		case seen[line.LineNumber]:
			return GoodsReceipt{}, validationError(i, "line_number", "purchase order line must appear only once per receipt")
		case line.Quantity.Sign() <= 0:
			return GoodsReceipt{}, validationError(i, "quantity", "received quantity must be greater than zero")
		}
		seen[line.LineNumber] = true

		received, err := o.receivedQuantity(line.LineNumber)
		if err != nil {
			return GoodsReceipt{}, err
		}
		cumulative, err := received.Add(line.Quantity)
		if err != nil {
			return GoodsReceipt{}, NewValidationError(i, "quantity", err)
		}
		comparison, err := cumulative.Cmp(ordered.Quantity)
		if err != nil {
			return GoodsReceipt{}, NewValidationError(i, "quantity", err)
		}
		if comparison > 0 {
			remaining, err := ordered.Quantity.Sub(received)
			if err != nil {
				return GoodsReceipt{}, NewValidationError(i, "quantity", err)
			}
			return GoodsReceipt{}, validationError(i, "quantity", "received quantity exceeds remaining quantity %s", remaining)
		}
	}

	o.Receipts = append(o.Receipts, receipt)
	o.Version++
	o.UpdatedAt = now.UTC()
	return cloneReceipt(receipt), nil
}

func (o Order) CanReceive() bool {
	if o.Status != StatusIssued || len(o.Lines) == 0 {
		return false
	}
	remaining, err := o.RemainingQuantities()
	if err != nil || len(remaining) != len(o.Lines) {
		return false
	}
	available := false
	for _, line := range o.Lines {
		quantity, ok := remaining[line.Number]
		if !ok || quantity.Sign() < 0 {
			return false
		}
		if quantity.Sign() > 0 {
			available = true
		}
	}
	return available
}

func (o Order) Remaining(lineNumber int) (money.Decimal, error) {
	ordered, ok := o.line(lineNumber)
	if !ok {
		return money.Decimal{}, validationError(-1, "line_number", "purchase order line does not exist")
	}
	received, err := o.receivedQuantity(lineNumber)
	if err != nil {
		return money.Decimal{}, err
	}
	remaining, err := ordered.Quantity.Sub(received)
	if err != nil {
		return money.Decimal{}, NewValidationError(-1, "quantity", err)
	}
	return remaining, nil
}

func (o Order) RemainingQuantities() (map[int]money.Decimal, error) {
	remaining := make(map[int]money.Decimal, len(o.Lines))
	for _, line := range o.Lines {
		quantity, err := o.Remaining(line.Number)
		if err != nil {
			return nil, err
		}
		remaining[line.Number] = quantity
	}
	return remaining, nil
}

func (o Order) line(number int) (Line, bool) {
	for _, line := range o.Lines {
		if line.Number == number {
			return line, true
		}
	}
	return Line{}, false
}

func (o Order) receivedQuantity(lineNumber int) (money.Decimal, error) {
	received := money.Decimal{}
	for _, receipt := range o.Receipts {
		for _, line := range receipt.Lines {
			if line.LineNumber != lineNumber {
				continue
			}
			var err error
			received, err = received.Add(line.Quantity)
			if err != nil {
				return money.Decimal{}, NewValidationError(-1, "quantity", err)
			}
		}
	}
	return received, nil
}

func cloneReceipt(receipt GoodsReceipt) GoodsReceipt {
	receipt.Lines = append([]GoodsReceiptLine(nil), receipt.Lines...)
	return receipt
}

func cloneReceipts(receipts []GoodsReceipt) []GoodsReceipt {
	result := make([]GoodsReceipt, len(receipts))
	for i, receipt := range receipts {
		result[i] = cloneReceipt(receipt)
	}
	return result
}
