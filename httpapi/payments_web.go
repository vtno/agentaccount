package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"agentaccount/accounting"
	"agentaccount/document"
	"agentaccount/expense"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/payment"
)

type paymentForm struct {
	Kind        payment.Kind
	PaymentDate string
	Method      string
	Reference   string
	Cash        string
	Allocations []paymentAllocationInput
}

type paymentPreview struct {
	Cash                 string
	AllocatedCash        string
	CashDifference       string
	ConfirmedWithholding string
}

func (f paymentForm) CashPayment() bool { return f.Kind == payment.KindCashPayment }

type payablesPage struct {
	basePage
	Payables          []payableJSON
	PayablePagination accounting.PayablePage
	OutstandingOnly   bool
	Status            string
	Party             string
	From              string
	To                string
	Sort              string
	PrevURL           string
	NextURL           string
}

type paymentFormPage struct {
	basePage
	PaymentInput paymentForm
	Preview      paymentPreview
	Key          string
}

type paymentDetailPage struct {
	basePage
	evidencePage
	Payment paymentJSON
	Reason  string
	Key     string
}

type paymentHistoryPage struct {
	basePage
	Expense  expenseJSON
	Payments []paymentJSON
	Payable  *payableJSON
}

func (s *Server) paymentWebRoutes(r *webRouter) {
	if s.payments != nil {
		r.Get("/payables", func(w http.ResponseWriter, req *http.Request, current session) {
			s.webPayables(w, req, current, false)
		}).Get("/payables/outstanding", func(w http.ResponseWriter, req *http.Request, current session) {
			s.webPayables(w, req, current, true)
		}).Group("/payments", func(r *webRouter) {
			r.Get("/new", s.webPaymentNew).
				Post("", s.webPaymentCreate).
				Post("/preview", s.webPaymentPreview).
				Post("/allocations/add", s.webPaymentAllocationAdd).
				Post("/allocations/remove", s.webPaymentAllocationRemove).
				Get("/{id}", s.webPaymentDetail).
				Post("/{id}/reverse", s.webPaymentReverse)
			if s.attachments != nil {
				r.PostMultipart("/{id}/attachments", document.EvidenceMaxBytes+(64<<10), func(w http.ResponseWriter, req *http.Request, current session) {
					s.webPaymentAttachmentUpload(w, req, current, req.PathValue("id"), payment.DirectionOutgoing)
				})
			}
		})
	}
	if s.incomingPayments != nil {
		r.Group("/payments/incoming", func(r *webRouter) {
			r.Get("/new", s.webIncomingPaymentNew).
				Post("", s.webIncomingPaymentCreate).
				Post("/preview", s.webIncomingPaymentPreview).
				Post("/allocations/add", s.webIncomingPaymentAllocationAdd).
				Post("/allocations/remove", s.webIncomingPaymentAllocationRemove).
				Get("/{id}", s.webIncomingPaymentDetail).
				Post("/{id}/reverse", s.webIncomingPaymentReverse)
			if s.attachments != nil {
				r.PostMultipart("/{id}/attachments", document.EvidenceMaxBytes+(64<<10), func(w http.ResponseWriter, req *http.Request, current session) {
					s.webPaymentAttachmentUpload(w, req, current, req.PathValue("id"), payment.DirectionIncoming)
				})
			}
		})
	}
}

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
		s.render(w, status, templateName, payablesPage{
			basePage:          basePage{Actor: current.actor, CSRF: current.csrf, Section: "payables", Error: err.Error(), FieldErrors: paymentFieldErrors(err)},
			OutstandingOnly:   outstandingOnly,
			PayablePagination: accounting.PayablePage{Page: 1, PageSize: 20},
			Status:            r.URL.Query().Get("status"),
			Party:             r.URL.Query().Get("party"),
			From:              r.URL.Query().Get("from"),
			To:                r.URL.Query().Get("to"),
			Sort:              r.URL.Query().Get("sort"),
		})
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
	data := payablesPage{
		basePage:          basePage{Actor: current.actor, CSRF: current.csrf, Section: "payables"},
		Payables:          result,
		PayablePagination: page,
		OutstandingOnly:   outstandingOnly,
		Status:            r.URL.Query().Get("status"),
		Party:             filter.Party,
		From:              r.URL.Query().Get("from"),
		To:                r.URL.Query().Get("to"),
		Sort:              filter.Sort,
	}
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

func (s *Server) webPaymentNew(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanPay() {
		http.Error(w, "An approver or owner role is required to record supplier payments.", http.StatusForbidden)
		return
	}
	kind := payment.Kind(r.URL.Query().Get("kind"))
	if kind == "" {
		kind = payment.KindCashPayment
	}
	if kind != payment.KindCashPayment && kind != payment.KindWithholdingSettlement {
		http.Error(w, "Unknown payment kind.", http.StatusBadRequest)
		return
	}
	input := paymentForm{Kind: kind, PaymentDate: s.now().UTC().Format("2006-01-02"), Method: "bank_transfer", Cash: "0.00"}
	if kind == payment.KindWithholdingSettlement {
		input.Method = ""
	}
	allocation := paymentAllocationInput{Cash: "0.00", ConfirmedWithholding: "0.00"}
	if expenseID := r.URL.Query().Get("expense_id"); expenseID != "" {
		record, err := s.expenses.Get(r.Context(), current.actor, expenseID)
		if err != nil {
			s.webError(w, r, current, err)
			return
		}
		payable, err := s.expensePayable(r.Context(), current.actor, record)
		if err != nil {
			s.webError(w, r, current, err)
			return
		}
		if payable == nil {
			s.renderPaymentForm(w, r, http.StatusConflict, current, input, paymentPreview{}, errors.New("only an approved expense can accept supplier payment allocations"))
			return
		}
		allocation.ExpenseID = expenseID
		if kind == payment.KindCashPayment {
			allocation.Cash = payable.OutstandingCash
			input.Cash = payable.OutstandingCash
		} else {
			allocation.ConfirmedWithholding = payable.OutstandingWithholding
		}
	}
	input.Allocations = []paymentAllocationInput{allocation}
	s.renderPaymentForm(w, r, http.StatusOK, current, input, paymentPreview{}, nil)
}

func (s *Server) webPaymentPreview(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanPay() {
		http.Error(w, "An approver or owner role is required to preview supplier payments.", http.StatusForbidden)
		return
	}
	input := paymentFormFromRequest(r)
	command, err := paymentCommand(input)
	preview := paymentPreview{}
	if err == nil {
		preview, err = exactPaymentPreview(command)
	}
	s.renderPaymentForm(w, r, http.StatusOK, current, input, preview, err)
}

func (s *Server) webPaymentCreate(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanPay() {
		http.Error(w, "An approver or owner role is required to record supplier payments.", http.StatusForbidden)
		return
	}
	input := paymentFormFromRequest(r)
	command, err := paymentCommand(input)
	var record payment.Payment
	if err == nil {
		if input.Kind == payment.KindCashPayment {
			record, err = s.payments.RecordCash(r.Context(), current.actor, command, r.Form.Get("idempotency_key"))
		} else {
			record, err = s.payments.RecordWithholding(r.Context(), current.actor, command, r.Form.Get("idempotency_key"))
		}
		if err == nil {
			redirectWeb(w, r, "/payments/"+record.ID)
			return
		}
	}
	preview, previewErr := exactPaymentPreview(command)
	if previewErr != nil {
		preview = paymentPreview{}
	}
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, accounting.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, accounting.ErrConflict), errors.Is(err, accounting.ErrIdempotencyConflict), errors.Is(err, payment.ErrAlreadyReversed):
		status = http.StatusConflict
	}
	s.renderPaymentForm(w, r, status, current, input, preview, err)
}

func (s *Server) webPaymentAllocationAdd(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanPay() {
		http.Error(w, "An approver or owner role is required to edit supplier payments.", http.StatusForbidden)
		return
	}
	input := paymentFormFromRequest(r)
	input.Allocations = append(input.Allocations, paymentAllocationInput{Cash: "0.00", ConfirmedWithholding: "0.00"})
	s.renderPaymentForm(w, r, http.StatusOK, current, input, paymentPreview{}, nil)
}

func (s *Server) webPaymentAllocationRemove(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanPay() {
		http.Error(w, "An approver or owner role is required to edit supplier payments.", http.StatusForbidden)
		return
	}
	input := paymentFormFromRequest(r)
	index, err := strconv.Atoi(r.URL.Query().Get("index"))
	if err == nil && index >= 0 && index < len(input.Allocations) {
		input.Allocations = append(input.Allocations[:index], input.Allocations[index+1:]...)
	}
	s.renderPaymentForm(w, r, http.StatusOK, current, input, paymentPreview{}, nil)
}

func (s *Server) renderPaymentForm(w http.ResponseWriter, r *http.Request, status int, current session, input paymentForm, preview paymentPreview, validation error) {
	if len(input.Allocations) == 0 {
		input.Allocations = []paymentAllocationInput{{Cash: "0.00", ConfirmedWithholding: "0.00"}}
	}
	message := ""
	if validation != nil {
		message = validation.Error()
	}
	key := r.Form.Get("idempotency_key")
	if key == "" {
		key = mustToken()
	}
	data := paymentFormPage{
		basePage:     basePage{Actor: current.actor, CSRF: current.csrf, Section: "payables", Error: message, FieldErrors: paymentFieldErrors(validation)},
		PaymentInput: input,
		Preview:      preview,
		Key:          key,
	}
	templateName := "payment-new"
	if isHTMX(r) && r.Method != http.MethodGet {
		status = http.StatusOK
		if r.Header.Get("HX-Target") == "payment-form" || r.Header.Get("HX-Target") == "#payment-form" {
			templateName = "payment-form"
		}
	}
	s.render(w, status, templateName, data)
}

func (s *Server) webPaymentDetail(w http.ResponseWriter, r *http.Request, current session) {
	s.renderPaymentDetail(w, r, http.StatusOK, current, r.PathValue("id"), "", nil)
}

func (s *Server) webPaymentReverse(w http.ResponseWriter, r *http.Request, current session) {
	id := r.PathValue("id")
	if !current.actor.CanPay() {
		http.Error(w, "An approver or owner role is required to reverse supplier payments.", http.StatusForbidden)
		return
	}
	var err error
	if r.Form.Get("confirm") != "yes" {
		err = payment.NewValidationError(-1, "confirm", errors.New("confirm the negative reversal effects before reversing this payment"))
	}
	if err == nil {
		_, err = s.payments.Reverse(r.Context(), current.actor, id, r.Form.Get("reason"), r.Form.Get("idempotency_key"))
	}
	if err == nil {
		redirectWeb(w, r, "/payments/"+id)
		return
	}
	status := http.StatusBadRequest
	if errors.Is(err, payment.ErrAlreadyReversed) || errors.Is(err, accounting.ErrConflict) || errors.Is(err, accounting.ErrIdempotencyConflict) {
		status = http.StatusConflict
	}
	s.renderPaymentDetail(w, r, status, current, id, r.Form.Get("reason"), err)
}

func (s *Server) renderPaymentDetail(w http.ResponseWriter, r *http.Request, status int, current session, id, reason string, validation error) {
	record, err := s.payments.Get(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	key := r.Form.Get("idempotency_key")
	if key == "" {
		key = mustToken()
	}
	message := ""
	fieldErrors := map[string]string{}
	if validation != nil {
		message = validation.Error()
		var field *payment.ValidationError
		if errors.As(validation, &field) {
			fieldErrors[field.Field] = message
		}
	}
	data := paymentDetailPage{
		basePage: basePage{Actor: current.actor, CSRF: current.csrf, Section: "payables", Error: message, FieldErrors: fieldErrors},
		Payment:  fromPayment(record, current.actor),
		Reason:   reason,
		Key:      key,
	}
	if s.attachments != nil {
		attachments, listErr := s.attachments.ListPayment(r.Context(), current.actor, id, payment.DirectionOutgoing)
		if listErr != nil {
			s.webError(w, r, current, listErr)
			return
		}
		data.EvidenceEnabled = true
		data.Attachments = attachmentViews(attachments)
		data.CanUploadAttachments = current.actor.CanPay()
		data.AttachmentUploadURL = "/payments/" + url.PathEscape(id) + "/attachments"
	}
	templateName := "payment-detail-page"
	if isHTMX(r) && r.Method != http.MethodGet {
		status = http.StatusOK
		if r.Header.Get("HX-Target") == "payment-detail" || r.Header.Get("HX-Target") == "#payment-detail" {
			templateName = "payment-detail"
		}
	}
	s.render(w, status, templateName, data)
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
	s.render(w, http.StatusOK, "payment-history", paymentHistoryPage{
		basePage: basePage{Actor: current.actor, CSRF: current.csrf, Section: "payables"},
		Expense:  fromExpense(record, current.actor),
		Payments: result,
		Payable:  payable,
	})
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
	value := fromPayable(accounting.Payable{ExpenseID: record.ID, DocumentNumber: record.SupplierDocumentNumber, DocumentDate: record.DocumentDate,
		SupplierID: record.Supplier.SupplierID, SupplierName: record.Supplier.LegalName, Gross: totals.Gross,
		ExpectedWithholding: totals.Withholding, CashPaid: balance.Cash, ConfirmedWithholding: balance.ConfirmedWithholding,
		OutstandingCash: balance.OutstandingCash, OutstandingWithholding: balance.OutstandingWithholding,
		OutstandingTotal: outstandingTotal, Status: balance.Status}, actor)
	return &value, nil
}

func paymentFormFromRequest(r *http.Request) paymentForm {
	kind := payment.Kind(r.Form.Get("kind"))
	if kind != payment.KindWithholdingSettlement {
		kind = payment.KindCashPayment
	}
	input := paymentForm{Kind: kind, PaymentDate: r.Form.Get("payment_date"), Method: r.Form.Get("method"),
		Reference: r.Form.Get("reference"), Cash: r.Form.Get("cash")}
	if kind == payment.KindWithholdingSettlement {
		input.Method, input.Cash = "", "0.00"
	}
	indices := map[int]bool{}
	for name := range r.Form {
		if !strings.HasPrefix(name, "allocation_") {
			continue
		}
		indexText, _, _ := strings.Cut(strings.TrimPrefix(name, "allocation_"), "_")
		if index, err := strconv.Atoi(indexText); err == nil && index >= 0 {
			indices[index] = true
		}
	}
	ordered := make([]int, 0, len(indices))
	for index := range indices {
		ordered = append(ordered, index)
	}
	sort.Ints(ordered)
	for _, index := range ordered {
		prefix := "allocation_" + strconv.Itoa(index) + "_"
		if r.Form.Get(prefix+"present") == "" && r.Form.Get(prefix+"expense_id") == "" && r.Form.Get(prefix+"cash") == "" && r.Form.Get(prefix+"confirmed_withholding") == "" {
			continue
		}
		allocation := paymentAllocationInput{ExpenseID: r.Form.Get(prefix + "expense_id"), Cash: r.Form.Get(prefix + "cash"),
			ConfirmedWithholding: r.Form.Get(prefix + "confirmed_withholding"), WithholdingReference: r.Form.Get(prefix + "withholding_reference")}
		if kind == payment.KindWithholdingSettlement {
			allocation.Cash = "0.00"
		}
		input.Allocations = append(input.Allocations, allocation)
	}
	return input
}

func paymentCommand(input paymentForm) (accounting.RecordPaymentInput, error) {
	return toPaymentInput(paymentInputJSON{PaymentDate: input.PaymentDate, Method: input.Method, Reference: input.Reference,
		Cash: input.Cash, Allocations: input.Allocations})
}

func exactPaymentPreview(input accounting.RecordPaymentInput) (paymentPreview, error) {
	allocatedCash, confirmed := money.THB(0), money.THB(0)
	var err error
	for _, allocation := range input.Allocations {
		allocatedCash, err = allocatedCash.Add(allocation.Cash)
		if err != nil {
			return paymentPreview{}, payment.NewValidationError(-1, "cash", err)
		}
		confirmed, err = confirmed.Add(allocation.ConfirmedWithholding)
		if err != nil {
			return paymentPreview{}, payment.NewValidationError(-1, "confirmed_withholding", err)
		}
	}
	difference, err := input.Cash.Sub(allocatedCash)
	if err != nil {
		return paymentPreview{}, payment.NewValidationError(-1, "cash", err)
	}
	return paymentPreview{Cash: input.Cash.String(), AllocatedCash: allocatedCash.String(), CashDifference: difference.String(),
		ConfirmedWithholding: confirmed.String()}, nil
}

func paymentFieldErrors(err error) map[string]string {
	var validation *payment.ValidationError
	if !errors.As(err, &validation) {
		return nil
	}
	field := validation.Field
	if validation.Allocation < 0 {
		return map[string]string{field: err.Error()}
	}
	result := map[string]string{}
	switch field {
	case "id", "target.id":
		field = "expense_id"
	case "cash", "confirmed_withholding", "withholding_reference", "expense_id":
	default:
		result[fmt.Sprintf("allocation_%d", validation.Allocation)] = err.Error()
	}
	result[fmt.Sprintf("allocation_%d_%s", validation.Allocation, field)] = err.Error()
	return result
}

func payablePageURL(r *http.Request, page int) string {
	query := r.URL.Query()
	query.Set("page", strconv.Itoa(page))
	return r.URL.Path + "?" + query.Encode()
}

func formatPayableAmount(amount string) string {
	whole, fraction, ok := strings.Cut(amount, ".")
	if !ok {
		return amount
	}
	whole, negative := strings.CutPrefix(whole, "-")
	for index := len(whole) - 3; index > 0; index -= 3 {
		whole = whole[:index] + "," + whole[index:]
	}
	if negative {
		whole = "-" + whole
	}
	return whole + "." + fraction
}
