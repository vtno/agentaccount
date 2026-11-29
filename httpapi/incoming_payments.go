package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"agentaccount/accounting"
	"agentaccount/party"
	"agentaccount/payment"
)

type incomingPaymentInputJSON struct {
	PaymentDate      string                               `json:"payment_date"`
	Method           string                               `json:"method"`
	PaymentAccountID string                               `json:"payment_account_id"`
	Reference        string                               `json:"reference"`
	Cash             string                               `json:"cash"`
	Allocations      []incomingPaymentAllocationInputJSON `json:"allocations"`
}

type incomingPaymentAllocationInputJSON struct {
	InvoiceID            string `json:"invoice_id"`
	Cash                 string `json:"cash"`
	ConfirmedWithholding string `json:"confirmed_withholding"`
	WithholdingReference string `json:"withholding_reference"`
}

type incomingPaymentAllocationJSON struct {
	ID                   string `json:"id"`
	InvoiceID            string `json:"invoice_id"`
	WebURL               string `json:"web_url"`
	AllocatedAt          string `json:"allocated_at"`
	Cash                 string `json:"cash"`
	ConfirmedWithholding string `json:"confirmed_withholding"`
	WithholdingReference string `json:"withholding_reference,omitempty"`
}

type incomingPaymentReversalJSON struct {
	ID          string                          `json:"id"`
	ActorUserID string                          `json:"actor_user_id"`
	ReversedAt  string                          `json:"reversed_at"`
	Reason      string                          `json:"reason"`
	Allocations []incomingPaymentAllocationJSON `json:"allocations"`
}

type incomingPaymentJSON struct {
	ID               string                          `json:"id"`
	WebURL           string                          `json:"web_url"`
	Version          uint64                          `json:"version"`
	Status           string                          `json:"status"`
	Kind             payment.Kind                    `json:"kind"`
	Direction        payment.Direction               `json:"direction"`
	PaymentDate      string                          `json:"payment_date"`
	Method           string                          `json:"method"`
	PaymentAccountID string                          `json:"payment_account_id,omitempty"`
	Reference        string                          `json:"reference"`
	Cash             string                          `json:"cash"`
	Currency         string                          `json:"currency"`
	Allocations      []incomingPaymentAllocationJSON `json:"allocations"`
	CreatedBy        string                          `json:"created_by"`
	CreatedAt        string                          `json:"created_at"`
	Reversal         *incomingPaymentReversalJSON    `json:"reversal,omitempty"`
	NextActions      []actionJSON                    `json:"next_actions"`
}

type invoiceBalanceJSON struct {
	InvoiceID              string       `json:"invoice_id"`
	CashReceived           string       `json:"cash_received"`
	ConfirmedWithholding   string       `json:"confirmed_withholding"`
	OutstandingCash        string       `json:"outstanding_cash"`
	OutstandingWithholding string       `json:"outstanding_withholding"`
	Status                 string       `json:"status"`
	Currency               string       `json:"currency"`
	NextActions            []actionJSON `json:"next_actions"`
}

func (s *Server) apiIncomingPayments(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
		return
	}
	var input incomingPaymentInputJSON
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_json", err.Error(), nil)
		return
	}
	command, err := toIncomingPaymentInput(input)
	if err == nil {
		var record payment.Payment
		record, err = s.incomingPayments.Record(r.Context(), actor, command, r.Header.Get("Idempotency-Key"))
		if err == nil {
			writeJSON(w, http.StatusCreated, map[string]any{"payment": fromIncomingPayment(record, actor)})
			return
		}
	}
	s.writeServiceError(w, r, actor, "", err)
}

func (s *Server) apiIncomingPaymentPreview(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
		return
	}
	var input incomingPaymentAllocationInputJSON
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_json", err.Error(), nil)
		return
	}
	allocation, err := toIncomingPaymentAllocation(-1, input)
	if err == nil {
		var balance payment.Balance
		balance, err = s.incomingPayments.PreviewAllocation(r.Context(), actor, allocation)
		if err == nil {
			writeJSON(w, http.StatusOK, map[string]any{"preview": fromInvoiceBalance(input.InvoiceID, balance, actor)})
			return
		}
	}
	s.writeServiceError(w, r, actor, "", err)
}

func (s *Server) apiIncomingPayment(w http.ResponseWriter, r *http.Request, actor party.Actor, remainder string) {
	parts := strings.Split(strings.Trim(remainder, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, r, http.StatusNotFound, "not_found", "Payment not found.", nil)
		return
	}
	id := parts[0]
	if len(parts) == 2 && parts[1] == "attachments" && s.attachments != nil {
		s.apiPaymentAttachments(w, r, actor, id, payment.DirectionIncoming)
		return
	}
	if len(parts) == 1 && r.Method == http.MethodGet {
		record, err := s.incomingPayments.Get(r.Context(), actor, id)
		if err != nil {
			s.writeServiceError(w, r, actor, id, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"payment": fromIncomingPayment(record, actor)})
		return
	}
	if len(parts) == 2 && parts[1] == "reverse" && r.Method == http.MethodPost {
		var input struct {
			Reason string `json:"reason"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_json", err.Error(), nil)
			return
		}
		record, err := s.incomingPayments.Reverse(r.Context(), actor, id, input.Reason, r.Header.Get("Idempotency-Key"))
		if err != nil {
			s.writeServiceError(w, r, actor, id, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"payment": fromIncomingPayment(record, actor)})
		return
	}
	if len(parts) == 1 {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
		return
	}
	writeError(w, r, http.StatusNotFound, "not_found", "API endpoint not found.", nil)
}

func (s *Server) apiInvoiceIncomingPayments(w http.ResponseWriter, r *http.Request, actor party.Actor, remainder string) {
	parts := strings.Split(strings.Trim(remainder, "/"), "/")
	if len(parts) != 2 || parts[0] == "" || r.Method != http.MethodGet {
		writeError(w, r, http.StatusNotFound, "not_found", "API endpoint not found.", nil)
		return
	}
	switch parts[1] {
	case "payments":
		s.apiIncomingPaymentHistory(w, r, actor, parts[0])
	case "balance":
		s.apiInvoiceBalance(w, r, actor, parts[0])
	default:
		writeError(w, r, http.StatusNotFound, "not_found", "API endpoint not found.", nil)
	}
}

func (s *Server) apiIncomingPaymentHistory(w http.ResponseWriter, r *http.Request, actor party.Actor, invoiceID string) {
	records, err := s.incomingPayments.History(r.Context(), actor, invoiceID)
	if err != nil {
		s.writeServiceError(w, r, actor, invoiceID, err)
		return
	}
	result := make([]incomingPaymentJSON, len(records))
	for i, record := range records {
		result[i] = fromIncomingPayment(record, actor)
	}
	writeJSON(w, http.StatusOK, map[string]any{"payments": result, "count": len(result)})
}

func (s *Server) apiInvoiceBalance(w http.ResponseWriter, r *http.Request, actor party.Actor, invoiceID string) {
	balance, err := s.incomingPayments.InvoiceBalance(r.Context(), actor, invoiceID)
	if err != nil {
		s.writeServiceError(w, r, actor, invoiceID, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"balance": fromInvoiceBalance(invoiceID, balance, actor)})
}

func toIncomingPaymentInput(input incomingPaymentInputJSON) (accounting.RecordIncomingPaymentInput, error) {
	paymentDate, err := time.Parse("2006-01-02", input.PaymentDate)
	if input.PaymentDate != "" && err != nil {
		return accounting.RecordIncomingPaymentInput{}, payment.NewValidationError(-1, "payment_date", fmt.Errorf("%w: must be YYYY-MM-DD", payment.ErrInvalid))
	}
	cash, err := parsePaymentMoney(-1, "cash", input.Cash)
	if err != nil {
		return accounting.RecordIncomingPaymentInput{}, err
	}
	result := accounting.RecordIncomingPaymentInput{
		PaymentDate: paymentDate, Method: input.Method, PaymentAccountID: input.PaymentAccountID,
		Reference: input.Reference, Cash: cash, Allocations: make([]accounting.IncomingPaymentAllocationInput, len(input.Allocations)),
	}
	for i, allocation := range input.Allocations {
		result.Allocations[i], err = toIncomingPaymentAllocation(i, allocation)
		if err != nil {
			return accounting.RecordIncomingPaymentInput{}, err
		}
	}
	return result, nil
}

func toIncomingPaymentAllocation(index int, input incomingPaymentAllocationInputJSON) (accounting.IncomingPaymentAllocationInput, error) {
	cash, err := parsePaymentMoney(index, "cash", input.Cash)
	if err != nil {
		return accounting.IncomingPaymentAllocationInput{}, err
	}
	withholding, err := parsePaymentMoney(index, "confirmed_withholding", input.ConfirmedWithholding)
	if err != nil {
		return accounting.IncomingPaymentAllocationInput{}, err
	}
	return accounting.IncomingPaymentAllocationInput{
		InvoiceID: input.InvoiceID, Cash: cash, ConfirmedWithholding: withholding,
		WithholdingReference: input.WithholdingReference,
	}, nil
}

func fromIncomingPayment(record payment.Payment, actor party.Actor) incomingPaymentJSON {
	status, version := "recorded", uint64(1)
	if record.Reversal != nil {
		status, version = "reversed", 2
	}
	result := incomingPaymentJSON{
		ID: record.ID, WebURL: "/payments/incoming/" + record.ID, Version: version, Status: status, Kind: record.Kind, Direction: record.Direction,
		PaymentDate: localDate(record.PaymentDate), Method: record.Method, PaymentAccountID: record.PaymentAccountID,
		Reference: record.Reference, Cash: record.Cash.String(), Currency: "THB",
		Allocations: fromIncomingPaymentAllocations(record.Allocations), CreatedBy: record.CreatedBy,
		CreatedAt: timestamp(record.CreatedAt), NextActions: []actionJSON{},
	}
	if actor.CanPay() && record.Reversal == nil {
		result.NextActions = append(result.NextActions, actionJSON{Action: "reverse", Method: http.MethodPost, Href: "/api/v1/payments/incoming/" + record.ID + "/reverse"})
	}
	if record.Reversal != nil {
		result.Reversal = &incomingPaymentReversalJSON{
			ID: record.Reversal.ID, ActorUserID: record.Reversal.ActorID, ReversedAt: timestamp(record.Reversal.ReversedAt),
			Reason: record.Reversal.Reason, Allocations: fromIncomingPaymentAllocations(record.Reversal.Allocations),
		}
	}
	return result
}

func fromIncomingPaymentAllocations(allocations []payment.Allocation) []incomingPaymentAllocationJSON {
	result := make([]incomingPaymentAllocationJSON, len(allocations))
	for i, allocation := range allocations {
		result[i] = incomingPaymentAllocationJSON{
			ID: allocation.ID, InvoiceID: allocation.Document.ID, WebURL: "/sales/" + allocation.Document.ID, AllocatedAt: timestamp(allocation.AllocatedAt),
			Cash: allocation.Cash.String(), ConfirmedWithholding: allocation.ConfirmedWithholding.String(),
			WithholdingReference: allocation.WithholdingReference,
		}
	}
	return result
}

func fromInvoiceBalance(invoiceID string, balance payment.Balance, actor party.Actor) invoiceBalanceJSON {
	result := invoiceBalanceJSON{
		InvoiceID: invoiceID, CashReceived: balance.Cash.String(), ConfirmedWithholding: balance.ConfirmedWithholding.String(),
		OutstandingCash: balance.OutstandingCash.String(), OutstandingWithholding: balance.OutstandingWithholding.String(),
		Status: string(balance.Status), Currency: "THB", NextActions: []actionJSON{},
	}
	if actor.CanPay() && balance.Status != payment.SettlementSettled {
		result.NextActions = append(result.NextActions,
			actionJSON{Action: "preview", Method: http.MethodPost, Href: "/api/v1/payments/incoming/preview"},
			actionJSON{Action: "record", Method: http.MethodPost, Href: "/api/v1/payments/incoming"},
		)
	}
	return result
}
