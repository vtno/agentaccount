package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"agentaccount/accounting"
	"agentaccount/document"
	"agentaccount/expense"
	"agentaccount/party"
	"agentaccount/payment"
)

func (s *Server) webPayables(w http.ResponseWriter, r *http.Request, current session, outstandingOnly bool) {
	filter, err := parsePayableFilter(r)
	if err != nil {
		templateName := "payables"
		status := http.StatusBadRequest
		if isHTMX(r) {
			status = http.StatusOK
			if r.Header.Get("HX-Target") == "payable-results" || r.Header.Get("HX-Target") == "#payable-results" {
				templateName = "payable-results"
			}
		}
		s.render(w, status, templateName, pageData{Actor: current.actor, CSRF: current.csrf, Section: "payables",
			Error: err.Error(), FieldErrors: payableFilterFieldErrors(err), OutstandingOnly: outstandingOnly,
			PayablePagination: accounting.PayablePage{Page: 1, PageSize: 20}, Status: r.URL.Query().Get("status"),
			Party: r.URL.Query().Get("party"), From: r.URL.Query().Get("from"), To: r.URL.Query().Get("to"), Sort: r.URL.Query().Get("sort")})
		return
	}
	var page accounting.PayablePage
	if outstandingOnly {
		page, err = s.payments.Outstanding(r.Context(), current.actor, filter)
	} else {
		page, err = s.payments.Payables(r.Context(), current.actor, filter)
	}
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	result := make([]payableJSON, len(page.Payables))
	for i, payable := range page.Payables {
		result[i] = fromPayable(payable, current.actor)
	}
	data := pageData{Actor: current.actor, CSRF: current.csrf, Section: "payables", Payables: result,
		PayableTotals: fromPayableTotals(page.Totals), PayablePagination: page, OutstandingOnly: outstandingOnly,
		Status: r.URL.Query().Get("status"), Party: filter.Party, From: r.URL.Query().Get("from"), To: r.URL.Query().Get("to"), Sort: filter.Sort}
	if page.Page > 1 {
		data.PrevURL = payablePageURL(r, page.Page-1)
	}
	if page.Page < page.TotalPages {
		data.NextURL = payablePageURL(r, page.Page+1)
	}
	templateName := "payables"
	if isHTMX(r) && (r.Header.Get("HX-Target") == "payable-results" || r.Header.Get("HX-Target") == "#payable-results") {
		templateName = "payable-results"
	}
	s.render(w, http.StatusOK, templateName, data)
}

func (s *Server) webPaymentHistory(w http.ResponseWriter, r *http.Request, current session, expenseID string) {
	record, err := s.expenses.Get(r.Context(), current.actor, expenseID)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	history, err := s.payments.History(r.Context(), current.actor, expenseID)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	result := make([]paymentJSON, len(history))
	for i, item := range history {
		result[i] = fromPayment(item, current.actor)
	}
	var payable *payableJSON
	if record.Status == expense.StatusApproved {
		payable, err = s.expensePayable(r.Context(), current.actor, record)
		if err != nil {
			s.webError(w, r, current, err)
			return
		}
	}
	s.render(w, http.StatusOK, "payment-history", pageData{Actor: current.actor, CSRF: current.csrf, Section: "payables",
		Expense: fromExpense(record, current.actor), Payments: result, Payable: payable})
}

func (s *Server) expensePayable(ctx context.Context, actor party.Actor, record expense.Expense) (*payableJSON, error) {
	if record.Status != expense.StatusApproved {
		return nil, nil
	}
	history, err := s.payments.History(ctx, actor, record.ID)
	if err != nil {
		return nil, err
	}
	totals, err := record.Totals()
	if err != nil {
		return nil, err
	}
	target := payment.Target{Document: document.Ref{ID: record.ID, CompanyID: record.CompanyID, Type: document.TypeExpense},
		Approved: true, Gross: totals.Gross, ExpectedWithholding: totals.Withholding}
	allocations := make([]payment.Allocation, 0)
	for _, item := range history {
		allocations = append(allocations, item.Allocations...)
		if item.Reversal != nil {
			allocations = append(allocations, item.Reversal.Allocations...)
		}
	}
	balance, err := payment.Settlement(target, allocations...)
	if err != nil {
		return nil, err
	}
	outstandingTotal, err := balance.OutstandingCash.Add(balance.OutstandingWithholding)
	if err != nil {
		return nil, err
	}
	value := fromPayable(accounting.Payable{ExpenseID: record.ID, DocumentDate: record.DocumentDate,
		SupplierID: record.Supplier.SupplierID, SupplierName: record.Supplier.LegalName, Gross: totals.Gross,
		ExpectedWithholding: totals.Withholding, CashPaid: balance.Cash, ConfirmedWithholding: balance.ConfirmedWithholding,
		OutstandingCash: balance.OutstandingCash, OutstandingWithholding: balance.OutstandingWithholding,
		OutstandingTotal: outstandingTotal, Status: balance.Status}, actor)
	return &value, nil
}

func payableFilterFieldErrors(err error) map[string]string {
	var validation *payment.ValidationError
	if !errors.As(err, &validation) {
		return nil
	}
	return map[string]string{validation.Field: err.Error()}
}

func payablePageURL(r *http.Request, page int) string {
	query := r.URL.Query()
	query.Set("page", strconv.Itoa(page))
	return r.URL.Path + "?" + query.Encode()
}
