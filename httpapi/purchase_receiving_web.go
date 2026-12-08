package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"agentaccount/accounting"
	"agentaccount/money"
	"agentaccount/purchase"
)

type purchaseReceivingLineForm struct {
	purchaseLineView
	Ordered  string
	Quantity string
}

type purchaseReceivingForm struct {
	ReceiptDate string
	Warehouse   string
	Note        string
	Lines       []purchaseReceivingLineForm
}

func (s *Server) loadPurchaseForReceiving(w http.ResponseWriter, r *http.Request, current session, id string) (purchase.Order, bool) {
	if !current.actor.CanPrepare() {
		http.Error(w, "A preparer or owner role is required to record goods receipts.", http.StatusForbidden)
		return purchase.Order{}, false
	}
	record, err := s.purchases.Get(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return purchase.Order{}, false
	}
	return record, true
}

func (s *Server) webPurchaseReceiveForm(w http.ResponseWriter, r *http.Request, current session, id string) {
	record, ok := s.loadPurchaseForReceiving(w, r, current, id)
	if !ok {
		return
	}
	if !record.CanReceive() {
		s.renderPurchaseReceiving(w, r, http.StatusConflict, current, record, purchaseReceivingForm{},
			fmt.Errorf("only an issued purchase order with a positive remaining quantity can receive goods; current status is %s at version %d", record.Status, record.Version))
		return
	}
	s.renderPurchaseReceiving(w, r, http.StatusOK, current, record, purchaseReceivingForm{}, nil)
}

func (s *Server) webPurchaseReceiveSubmit(w http.ResponseWriter, r *http.Request, current session, id string) {
	record, ok := s.loadPurchaseForReceiving(w, r, current, id)
	if !ok {
		return
	}
	input, receipt, selectedLines, err := purchaseReceivingInput(r, record)
	if err == nil {
		var version uint64
		version, err = expectedVersion(r.Form.Get("version"))
		if err != nil {
			err = purchase.NewValidationError(-1, "version", fmt.Errorf("%w: %v", purchase.ErrInvalid, err))
		}
		if err == nil && strings.TrimSpace(r.Form.Get("idempotency_key")) == "" {
			err = purchase.NewValidationError(-1, "idempotency_key", errors.New("an idempotency key is required"))
		}
		if err == nil && len(receipt.Lines) == 0 {
			err = purchase.NewValidationError(-1, "quantities", errors.New("at least one received quantity is required"))
		}
		if err == nil {
			var result accounting.ReceiveResult
			result, err = s.purchases.Receive(r.Context(), current.actor, id, version, receipt, r.Form.Get("idempotency_key"))
			if err == nil {
				redirectWeb(w, r, "/purchases/"+result.Order.ID)
				return
			}
		}
	}
	if errors.Is(err, accounting.ErrNotFound) {
		s.webError(w, r, current, err)
		return
	}
	actionErr := err
	record, err = s.purchases.Get(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	err = actionErr
	status := purchaseEditorStatus(err)
	message := err.Error()
	if errors.Is(err, purchase.ErrStaleVersion) || errors.Is(err, purchase.ErrInvalidTransition) ||
		errors.Is(err, accounting.ErrConflict) || errors.Is(err, accounting.ErrIdempotencyConflict) {
		message = fmt.Sprintf("the goods receipt was not recorded; current status is %s at version %d", record.Status, record.Version)
		if record.CanReceive() {
			r.Form.Set("idempotency_key", mustToken())
			message += "; your receipt date, warehouse, note, and quantities are preserved for review with the current version and a new idempotency key"
		} else {
			message += "; no further receiving action is available"
		}
		err = errors.New(message)
	}
	s.renderPurchaseReceiving(w, r, status, current, record, input, purchaseReceivingValidationError(err, selectedLines))
}

func purchaseReceivingInput(r *http.Request, record purchase.Order) (purchaseReceivingForm, purchase.ReceiptInput, []int, error) {
	input := purchaseReceivingForm{ReceiptDate: r.Form.Get("receipt_date"), Warehouse: r.Form.Get("warehouse"), Note: r.Form.Get("note"), Lines: make([]purchaseReceivingLineForm, len(record.Lines))}
	receipt := purchase.ReceiptInput{Warehouse: input.Warehouse, Note: input.Note}
	receiptDate, err := time.Parse("2006-01-02", input.ReceiptDate)
	var validation error
	if input.ReceiptDate != "" && err != nil {
		validation = purchase.NewValidationError(-1, "receipt_date", fmt.Errorf("%w: must be YYYY-MM-DD", purchase.ErrInvalid))
	}
	receipt.ReceiptDate = receiptDate
	remaining, err := record.RemainingQuantities()
	if err != nil {
		return input, receipt, nil, err
	}
	selectedLines := []int{}
	for i, line := range record.Lines {
		quantity := r.Form.Get(fmt.Sprintf("quantity_%d", line.Number))
		input.Lines[i] = purchaseReceivingLineForm{purchaseLineView: purchaseLineView{Remaining: remaining[line.Number].String()}, Quantity: quantity}
		if strings.TrimSpace(quantity) == "" {
			continue
		}
		parsed, parseErr := money.ParseDecimal(quantity)
		if parseErr != nil {
			if validation == nil {
				validation = purchase.NewValidationError(i, "quantity", parseErr)
			}
			continue
		}
		selectedLines = append(selectedLines, i)
		receipt.Lines = append(receipt.Lines, purchase.GoodsReceiptLine{LineNumber: line.Number, Quantity: parsed})
	}
	return input, receipt, selectedLines, validation
}

func purchaseReceivingValidationError(err error, selectedLines []int) error {
	var validation *purchase.ValidationError
	if !errors.As(err, &validation) || validation.Line < 0 || validation.Line >= len(selectedLines) {
		return err
	}
	return purchase.NewValidationError(selectedLines[validation.Line], validation.Field, validation.Cause)
}

type purchaseReceivingPage struct {
	basePage
	Purchase               purchaseOrderJSON
	PurchaseCanReceive     bool
	PurchaseReceivingInput purchaseReceivingForm
	Key                    string
}

func (s *Server) renderPurchaseReceiving(w http.ResponseWriter, r *http.Request, status int, current session, record purchase.Order, input purchaseReceivingForm, validation error) {
	_, lines, err := purchaseDetailView(record, current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	if len(input.Lines) != len(lines) {
		input.Lines = make([]purchaseReceivingLineForm, len(lines))
	}
	for i := range lines {
		input.Lines[i].purchaseLineView = lines[i]
		input.Lines[i].Ordered = lines[i].Quantity
	}
	message := ""
	if validation != nil {
		message = validation.Error()
		if status >= http.StatusInternalServerError {
			message = "The goods receipt could not be recorded. Try again."
		}
	}
	key := r.Form.Get("idempotency_key")
	if key == "" {
		key = mustToken()
	}
	view := fromPurchase(record, current.actor)
	s.render(w, status, "purchase-receiving", purchaseReceivingPage{
		basePage:               basePage{Actor: current.actor, CSRF: current.csrf, Section: "purchases", Error: message, FieldErrors: purchaseEditorFieldErrors(validation)},
		Purchase:               view,
		PurchaseCanReceive:     record.CanReceive(),
		PurchaseReceivingInput: input,
		Key:                    key,
	})
}
