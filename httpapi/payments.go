package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"agentaccount/accounting"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/payment"
)

type paymentInputJSON struct {
	PaymentDate string                   `json:"payment_date"`
	Method      string                   `json:"method"`
	Reference   string                   `json:"reference"`
	Cash        string                   `json:"cash"`
	Allocations []paymentAllocationInput `json:"allocations"`
}

type paymentAllocationInput struct {
	ExpenseID            string `json:"expense_id"`
	Cash                 string `json:"cash"`
	ConfirmedWithholding string `json:"confirmed_withholding"`
	WithholdingReference string `json:"withholding_reference"`
}

type paymentAllocationJSON struct {
	ID                   string `json:"id"`
	ExpenseID            string `json:"expense_id"`
	AllocatedAt          string `json:"allocated_at"`
	Cash                 string `json:"cash"`
	ConfirmedWithholding string `json:"confirmed_withholding"`
	WithholdingReference string `json:"withholding_reference,omitempty"`
	WebURL               string `json:"web_url"`
}

type paymentReversalJSON struct {
	ID          string                  `json:"id"`
	ActorUserID string                  `json:"actor_user_id"`
	ReversedAt  string                  `json:"reversed_at"`
	Reason      string                  `json:"reason"`
	Allocations []paymentAllocationJSON `json:"allocations"`
}

type paymentJSON struct {
	ID          string                  `json:"id"`
	Version     uint64                  `json:"version"`
	WebURL      string                  `json:"web_url"`
	Status      string                  `json:"status"`
	Kind        payment.Kind            `json:"kind"`
	Direction   payment.Direction       `json:"direction,omitempty"`
	PaymentDate string                  `json:"payment_date"`
	Method      string                  `json:"method,omitempty"`
	Reference   string                  `json:"reference"`
	Cash        string                  `json:"cash"`
	Currency    string                  `json:"currency"`
	Allocations []paymentAllocationJSON `json:"allocations"`
	CreatedBy   string                  `json:"created_by"`
	CreatedAt   string                  `json:"created_at"`
	Reversal    *paymentReversalJSON    `json:"reversal,omitempty"`
	NextActions []actionJSON            `json:"next_actions"`
}

type payableJSON struct {
	ExpenseID              string       `json:"expense_id"`
	DocumentNumber         string       `json:"-"`
	DocumentDate           string       `json:"document_date"`
	SupplierID             string       `json:"supplier_id"`
	SupplierName           string       `json:"supplier_name"`
	Status                 string       `json:"status"`
	Gross                  string       `json:"gross"`
	ExpectedWithholding    string       `json:"expected_withholding"`
	CashPaid               string       `json:"cash_paid"`
	ConfirmedWithholding   string       `json:"confirmed_withholding"`
	OutstandingCash        string       `json:"outstanding_cash"`
	OutstandingWithholding string       `json:"outstanding_withholding"`
	OutstandingTotal       string       `json:"outstanding_total"`
	Currency               string       `json:"currency"`
	WebURL                 string       `json:"web_url"`
	NextActions            []actionJSON `json:"next_actions"`
}

type payableTotalsJSON struct {
	Count                  int    `json:"count"`
	Gross                  string `json:"gross"`
	ExpectedWithholding    string `json:"expected_withholding"`
	CashPaid               string `json:"cash_paid"`
	ConfirmedWithholding   string `json:"confirmed_withholding"`
	OutstandingCash        string `json:"outstanding_cash"`
	OutstandingWithholding string `json:"outstanding_withholding"`
	OutstandingTotal       string `json:"outstanding_total"`
	Currency               string `json:"currency"`
}

func (s *Server) apiPayments(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	if r.Method == http.MethodGet && s.dashboard != nil {
		s.apiPaymentActivity(w, r, actor)
		return
	}
	if s.payments == nil {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
		return
	}
	if r.Method != http.MethodPost {
		allow := http.MethodPost
		if s.dashboard != nil {
			allow = "GET, POST"
		}
		w.Header().Set("Allow", allow)
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
		return
	}
	s.apiRecordPayment(w, r, actor, payment.KindCashPayment)
}

func (s *Server) apiWithholdingSettlements(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
		return
	}
	s.apiRecordPayment(w, r, actor, payment.KindWithholdingSettlement)
}

func (s *Server) apiRecordPayment(w http.ResponseWriter, r *http.Request, actor party.Actor, kind payment.Kind) {
	var input paymentInputJSON
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_json", err.Error(), nil)
		return
	}
	command, err := toPaymentInput(input)
	if err == nil {
		var record payment.Payment
		if kind == payment.KindCashPayment {
			record, err = s.payments.RecordCash(r.Context(), actor, command, r.Header.Get("Idempotency-Key"))
		} else {
			record, err = s.payments.RecordWithholding(r.Context(), actor, command, r.Header.Get("Idempotency-Key"))
		}
		if err == nil {
			writeJSON(w, http.StatusCreated, map[string]any{"payment": fromPayment(record, actor)})
			return
		}
	}
	s.writeServiceError(w, r, actor, "", err)
}

func (s *Server) apiPayment(w http.ResponseWriter, r *http.Request, actor party.Actor, remainder string) {
	parts := strings.Split(strings.Trim(remainder, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, r, http.StatusNotFound, "not_found", "Payment not found.", nil)
		return
	}
	id := parts[0]
	if len(parts) == 2 && parts[1] == "attachments" && s.attachments != nil {
		s.apiPaymentAttachments(w, r, actor, id, payment.DirectionOutgoing)
		return
	}
	if len(parts) == 1 && r.Method == http.MethodGet {
		record, err := s.payments.Get(r.Context(), actor, id)
		if err != nil {
			s.writeServiceError(w, r, actor, id, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"payment": fromPayment(record, actor)})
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
		record, err := s.payments.Reverse(r.Context(), actor, id, input.Reason, r.Header.Get("Idempotency-Key"))
		if err != nil {
			s.writeServiceError(w, r, actor, id, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"payment": fromPayment(record, actor)})
		return
	}
	if len(parts) == 1 {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
		return
	}
	writeError(w, r, http.StatusNotFound, "not_found", "API endpoint not found.", nil)
}

func (s *Server) apiPaymentHistory(w http.ResponseWriter, r *http.Request, actor party.Actor, expenseID string) {
	records, err := s.payments.History(r.Context(), actor, expenseID)
	if err != nil {
		s.writeServiceError(w, r, actor, expenseID, err)
		return
	}
	result := make([]paymentJSON, len(records))
	for i, record := range records {
		result[i] = fromPayment(record, actor)
	}
	writeJSON(w, http.StatusOK, map[string]any{"payments": result, "count": len(result)})
}

func (s *Server) apiPayables(w http.ResponseWriter, r *http.Request, actor party.Actor, outstandingOnly bool) {
	filter, err := parsePayableFilter(r)
	if err != nil {
		s.writeServiceError(w, r, actor, "", err)
		return
	}
	var page accounting.PayablePage
	if outstandingOnly {
		page, err = s.payments.Outstanding(r.Context(), actor, filter)
	} else {
		page, err = s.payments.Payables(r.Context(), actor, filter)
	}
	if err != nil {
		s.writeServiceError(w, r, actor, "", err)
		return
	}
	result := make([]payableJSON, len(page.Payables))
	for i, payable := range page.Payables {
		result[i] = fromPayable(payable, actor)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"payables": result, "totals": fromPayableTotals(page.Totals), "count": len(result), "total": page.Total,
		"page": page.Page, "page_size": page.PageSize, "total_pages": page.TotalPages, "sort": filter.Sort,
		"outstanding_only": outstandingOnly,
	})
}

func toPaymentInput(input paymentInputJSON) (accounting.RecordPaymentInput, error) {
	paymentDate, err := time.Parse("2006-01-02", input.PaymentDate)
	if input.PaymentDate != "" && err != nil {
		return accounting.RecordPaymentInput{}, payment.NewValidationError(-1, "payment_date", fmt.Errorf("%w: must be YYYY-MM-DD", payment.ErrInvalid))
	}
	cash, err := parsePaymentMoney(-1, "cash", input.Cash)
	if err != nil {
		return accounting.RecordPaymentInput{}, err
	}
	result := accounting.RecordPaymentInput{
		PaymentDate: paymentDate, Method: input.Method, Reference: input.Reference, Cash: cash,
		Allocations: make([]accounting.PaymentAllocationInput, len(input.Allocations)),
	}
	for i, allocation := range input.Allocations {
		allocationCash, err := parsePaymentMoney(i, "cash", allocation.Cash)
		if err != nil {
			return accounting.RecordPaymentInput{}, err
		}
		withholding, err := parsePaymentMoney(i, "confirmed_withholding", allocation.ConfirmedWithholding)
		if err != nil {
			return accounting.RecordPaymentInput{}, err
		}
		result.Allocations[i] = accounting.PaymentAllocationInput{
			ExpenseID: allocation.ExpenseID, Cash: allocationCash, ConfirmedWithholding: withholding,
			WithholdingReference: allocation.WithholdingReference,
		}
	}
	return result, nil
}

func parsePaymentMoney(allocation int, field, value string) (money.Money, error) {
	if value == "" {
		return money.THB(0), nil
	}
	result, err := money.Parse(value)
	if err != nil {
		return 0, payment.NewValidationError(allocation, field, err)
	}
	return result, nil
}

func fromPayment(record payment.Payment, actor party.Actor) paymentJSON {
	status, version := "recorded", uint64(1)
	if record.Reversal != nil {
		status, version = "reversed", 2
	}
	result := paymentJSON{
		ID: record.ID, Version: version, WebURL: "/payments/" + record.ID, Status: status, Kind: record.Kind, Direction: record.Direction,
		PaymentDate: localDate(record.PaymentDate), Method: record.Method, Reference: record.Reference,
		Cash: record.Cash.String(), Currency: "THB", Allocations: fromPaymentAllocations(record.Allocations),
		CreatedBy: record.CreatedBy, CreatedAt: timestamp(record.CreatedAt), NextActions: []actionJSON{},
	}
	if actor.CanPay() && record.Reversal == nil {
		result.NextActions = append(result.NextActions, actionJSON{Action: "reverse", Method: http.MethodPost, Href: "/api/v1/payments/" + record.ID + "/reverse"})
	}
	if record.Reversal != nil {
		result.Reversal = &paymentReversalJSON{
			ID: record.Reversal.ID, ActorUserID: record.Reversal.ActorID, ReversedAt: timestamp(record.Reversal.ReversedAt),
			Reason: record.Reversal.Reason, Allocations: fromPaymentAllocations(record.Reversal.Allocations),
		}
	}
	return result
}

func fromPaymentAllocations(allocations []payment.Allocation) []paymentAllocationJSON {
	result := make([]paymentAllocationJSON, len(allocations))
	for i, allocation := range allocations {
		result[i] = paymentAllocationJSON{
			ID: allocation.ID, ExpenseID: allocation.Document.ID, AllocatedAt: timestamp(allocation.AllocatedAt),
			Cash: allocation.Cash.String(), ConfirmedWithholding: allocation.ConfirmedWithholding.String(),
			WithholdingReference: allocation.WithholdingReference, WebURL: "/expenses/" + allocation.Document.ID,
		}
	}
	return result
}

func fromPayable(payable accounting.Payable, actor party.Actor) payableJSON {
	result := payableJSON{
		ExpenseID: payable.ExpenseID, DocumentNumber: payable.DocumentNumber, DocumentDate: localDate(payable.DocumentDate), SupplierID: payable.SupplierID,
		SupplierName: payable.SupplierName, Status: string(payable.Status), Gross: payable.Gross.String(),
		ExpectedWithholding: payable.ExpectedWithholding.String(), CashPaid: payable.CashPaid.String(),
		ConfirmedWithholding: payable.ConfirmedWithholding.String(), OutstandingCash: payable.OutstandingCash.String(),
		OutstandingWithholding: payable.OutstandingWithholding.String(), OutstandingTotal: payable.OutstandingTotal.String(),
		Currency: "THB", WebURL: "/expenses/" + payable.ExpenseID, NextActions: []actionJSON{},
	}
	if actor.CanPay() {
		if payable.OutstandingCash > 0 {
			result.NextActions = append(result.NextActions, actionJSON{Action: "record_cash", Method: http.MethodPost, Href: "/api/v1/payments"})
		} else if payable.OutstandingWithholding > 0 {
			result.NextActions = append(result.NextActions, actionJSON{Action: "record_withholding", Method: http.MethodPost, Href: "/api/v1/payments/withholding-settlements"})
		}
	}
	return result
}

func fromPayableTotals(totals accounting.PayableTotals) payableTotalsJSON {
	return payableTotalsJSON{
		Count: totals.Count, Gross: totals.Gross.String(), ExpectedWithholding: totals.ExpectedWithholding.String(),
		CashPaid: totals.CashPaid.String(), ConfirmedWithholding: totals.ConfirmedWithholding.String(),
		OutstandingCash: totals.OutstandingCash.String(), OutstandingWithholding: totals.OutstandingWithholding.String(),
		OutstandingTotal: totals.OutstandingTotal.String(), Currency: "THB",
	}
}

func parsePayableFilter(r *http.Request) (accounting.PayableFilter, error) {
	from, to, err := parseDates(r)
	if err != nil {
		field := "from"
		if strings.Contains(err.Error(), "to must") {
			field = "to"
		}
		return accounting.PayableFilter{}, payment.NewValidationError(-1, field, fmt.Errorf("%w: %v", payment.ErrInvalid, err))
	}
	filter := accounting.PayableFilter{
		From: from, To: to, Party: r.URL.Query().Get("party"), Sort: r.URL.Query().Get("sort"), Page: 1, PageSize: 20,
	}
	if filter.Sort == "" {
		filter.Sort = "document_date_desc"
	}
	validSorts := map[string]bool{
		"document_date_desc": true, "document_date_asc": true, "supplier_asc": true, "gross_asc": true,
		"gross_desc": true, "outstanding_total_asc": true, "outstanding_total_desc": true,
	}
	if !validSorts[filter.Sort] {
		return accounting.PayableFilter{}, payment.NewValidationError(-1, "sort", errors.New("invalid payable sort"))
	}
	for name, destination := range map[string]*int{"page": &filter.Page, "page_size": &filter.PageSize} {
		if value := r.URL.Query().Get(name); value != "" {
			parsed, err := strconv.Atoi(value)
			if err != nil || parsed < 1 {
				return accounting.PayableFilter{}, payment.NewValidationError(-1, name, errors.New("must be a positive integer"))
			}
			*destination = parsed
		}
	}
	if filter.PageSize > 100 {
		return accounting.PayableFilter{}, payment.NewValidationError(-1, "page_size", errors.New("must not exceed 100"))
	}
	if value := r.URL.Query().Get("status"); value != "" {
		status := payment.SettlementStatus(value)
		switch status {
		case payment.SettlementUnpaid, payment.SettlementPartiallyPaid, payment.SettlementSettled:
			filter.Status = &status
		default:
			return accounting.PayableFilter{}, payment.NewValidationError(-1, "status", errors.New("must be unpaid, partially_paid, or settled"))
		}
	}
	return filter, nil
}
