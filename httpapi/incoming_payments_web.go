package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"agentaccount/accounting"
	"agentaccount/payment"
	"agentaccount/sales"
)

type incomingPaymentForm struct {
	PaymentDate      string
	Method           string
	PaymentAccountID string
	Reference        string
	Cash             string
	Allocations      []incomingPaymentAllocationInputJSON
}

func (s *Server) webIncomingPaymentNew(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanPay() {
		http.Error(w, "An approver or owner role is required to record incoming payments.", http.StatusForbidden)
		return
	}
	input := incomingPaymentForm{PaymentDate: s.now().UTC().Format("2006-01-02"), Method: "bank_transfer", Cash: "0.00"}
	allocation := incomingPaymentAllocationInputJSON{Cash: "0.00", ConfirmedWithholding: "0.00"}
	if invoiceID := r.URL.Query().Get("invoice_id"); invoiceID != "" {
		record, err := s.sales.Get(r.Context(), current.actor, invoiceID)
		if err != nil {
			s.webError(w, r, current, err)
			return
		}
		if record.Type != sales.TypeInvoice || record.Status != sales.StatusIssued {
			s.renderIncomingPaymentForm(w, r, http.StatusConflict, current, input, paymentPreview{}, errors.New("only an issued invoice can accept incoming payment allocations"))
			return
		}
		balance, err := s.incomingPayments.InvoiceBalance(r.Context(), current.actor, invoiceID)
		if err != nil {
			s.webError(w, r, current, err)
			return
		}
		allocation.InvoiceID = invoiceID
		allocation.Cash = balance.OutstandingCash.String()
		allocation.ConfirmedWithholding = balance.OutstandingWithholding.String()
		input.Cash = allocation.Cash
	}
	input.Allocations = []incomingPaymentAllocationInputJSON{allocation}
	s.renderIncomingPaymentForm(w, r, http.StatusOK, current, input, paymentPreview{}, nil)
}

func (s *Server) webIncomingPaymentPreview(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanPay() {
		http.Error(w, "An approver or owner role is required to preview incoming payments.", http.StatusForbidden)
		return
	}
	input := incomingPaymentFormFromRequest(r)
	command, err := incomingPaymentCommand(input)
	preview := paymentPreview{}
	if err == nil {
		preview, err = exactIncomingPaymentPreview(command)
	}
	if err == nil {
		for _, allocation := range command.Allocations {
			if _, err = s.incomingPayments.PreviewAllocation(r.Context(), current.actor, allocation); err != nil {
				break
			}
		}
	}
	s.renderIncomingPaymentForm(w, r, http.StatusOK, current, input, preview, err)
}

func (s *Server) webIncomingPaymentCreate(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanPay() {
		http.Error(w, "An approver or owner role is required to record incoming payments.", http.StatusForbidden)
		return
	}
	input := incomingPaymentFormFromRequest(r)
	command, err := incomingPaymentCommand(input)
	if err == nil && r.Form.Get("confirm") != "yes" {
		err = payment.NewValidationError(-1, "confirm", errors.New("confirm the actual cash and allocations before recording this incoming payment"))
	}
	var record payment.Payment
	if err == nil {
		record, err = s.incomingPayments.Record(r.Context(), current.actor, command, r.Form.Get("idempotency_key"))
		if err == nil {
			redirectWeb(w, r, "/payments/incoming/"+record.ID)
			return
		}
	}
	preview, previewErr := exactIncomingPaymentPreview(command)
	if previewErr != nil {
		preview = paymentPreview{}
	}
	status := incomingPaymentWebStatus(err)
	if errors.Is(err, accounting.ErrConflict) || errors.Is(err, accounting.ErrIdempotencyConflict) {
		r.Form.Set("idempotency_key", mustToken())
	}
	s.renderIncomingPaymentForm(w, r, status, current, input, preview, err)
}

func (s *Server) webIncomingPaymentAllocationAdd(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanPay() {
		http.Error(w, "An approver or owner role is required to edit incoming payments.", http.StatusForbidden)
		return
	}
	input := incomingPaymentFormFromRequest(r)
	input.Allocations = append(input.Allocations, incomingPaymentAllocationInputJSON{Cash: "0.00", ConfirmedWithholding: "0.00"})
	s.renderIncomingPaymentForm(w, r, http.StatusOK, current, input, paymentPreview{}, nil)
}

func (s *Server) webIncomingPaymentAllocationRemove(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanPay() {
		http.Error(w, "An approver or owner role is required to edit incoming payments.", http.StatusForbidden)
		return
	}
	input := incomingPaymentFormFromRequest(r)
	index, err := strconv.Atoi(r.URL.Query().Get("index"))
	if err == nil && index >= 0 && index < len(input.Allocations) {
		input.Allocations = append(input.Allocations[:index], input.Allocations[index+1:]...)
	}
	s.renderIncomingPaymentForm(w, r, http.StatusOK, current, input, paymentPreview{}, nil)
}

type incomingPaymentFormPage struct {
	basePage
	IncomingPaymentInput incomingPaymentForm
	Preview              paymentPreview
	PaymentAccounts      []paymentAccountJSON
	Key                  string
}

type incomingPaymentDetailPage struct {
	basePage
	evidencePage
	IncomingPayment incomingPaymentJSON
	Reason          string
	Key             string
}

type incomingPaymentHistoryPage struct {
	basePage
	Sale             salesDocumentJSON
	InvoiceBalance   *invoiceBalanceJSON
	IncomingPayments []incomingPaymentJSON
}

func (s *Server) renderIncomingPaymentForm(w http.ResponseWriter, r *http.Request, status int, current session, input incomingPaymentForm, preview paymentPreview, validation error) {
	if len(input.Allocations) == 0 {
		input.Allocations = []incomingPaymentAllocationInputJSON{{Cash: "0.00", ConfirmedWithholding: "0.00"}}
	}
	var accounts []paymentAccountJSON
	if s.paymentAccounts != nil {
		records, err := s.paymentAccounts.List(r.Context(), current.actor)
		if err != nil {
			s.webError(w, r, current, err)
			return
		}
		accounts = make([]paymentAccountJSON, len(records))
		for i, account := range records {
			accounts[i] = fromPaymentAccount(account)
		}
	}
	message := ""
	if validation != nil {
		message = validation.Error()
	}
	key := r.Form.Get("idempotency_key")
	if key == "" {
		key = mustToken()
	}
	data := incomingPaymentFormPage{
		basePage:             basePage{Actor: current.actor, CSRF: current.csrf, Section: "sales", Error: message, FieldErrors: incomingPaymentFieldErrors(validation)},
		IncomingPaymentInput: input,
		Preview:              preview,
		PaymentAccounts:      accounts,
		Key:                  key,
	}
	templateName := "incoming-payment-new"
	if isHTMX(r) && r.Method != http.MethodGet {
		status = http.StatusOK
		if r.Header.Get("HX-Target") == "incoming-payment-form" || r.Header.Get("HX-Target") == "#incoming-payment-form" {
			templateName = "incoming-payment-form"
		}
	}
	s.render(w, status, templateName, data)
}

func (s *Server) webIncomingPayment(w http.ResponseWriter, r *http.Request, current session, remainder string) {
	parts := strings.Split(strings.Trim(remainder, "/"), "/")
	if len(parts) == 2 && parts[0] != "" && parts[1] == "attachments" && s.attachments != nil {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		s.webPaymentAttachmentUpload(w, r, current, parts[0], payment.DirectionIncoming)
		return
	}
	if len(parts) != 1 && !(len(parts) == 2 && parts[1] == "reverse" && r.Method == http.MethodPost) || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	id := parts[0]
	if len(parts) == 1 && r.Method == http.MethodGet {
		s.renderIncomingPaymentDetail(w, r, http.StatusOK, current, id, "", nil)
		return
	}
	if len(parts) == 1 {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !current.actor.CanPay() {
		http.Error(w, "An approver or owner role is required to reverse incoming payments.", http.StatusForbidden)
		return
	}
	var err error
	if r.Form.Get("confirm") != "yes" {
		err = payment.NewValidationError(-1, "confirm", errors.New("confirm the negative reversal effects before reversing this payment"))
	}
	if err == nil {
		_, err = s.incomingPayments.Reverse(r.Context(), current.actor, id, r.Form.Get("reason"), r.Form.Get("idempotency_key"))
	}
	if err == nil {
		redirectWeb(w, r, "/payments/incoming/"+id)
		return
	}
	s.renderIncomingPaymentDetail(w, r, incomingPaymentWebStatus(err), current, id, r.Form.Get("reason"), err)
}

func (s *Server) renderIncomingPaymentDetail(w http.ResponseWriter, r *http.Request, status int, current session, id, reason string, validation error) {
	record, err := s.incomingPayments.Get(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	key := r.Form.Get("idempotency_key")
	if key == "" {
		key = mustToken()
	}
	message := ""
	if validation != nil {
		message = validation.Error()
	}
	data := incomingPaymentDetailPage{
		basePage:        basePage{Actor: current.actor, CSRF: current.csrf, Section: "sales", Error: message, FieldErrors: incomingPaymentFieldErrors(validation)},
		IncomingPayment: fromIncomingPayment(record, current.actor),
		Reason:          reason,
		Key:             key,
	}
	if s.attachments != nil {
		attachments, listErr := s.attachments.ListPayment(r.Context(), current.actor, id, payment.DirectionIncoming)
		if listErr != nil {
			s.webError(w, r, current, listErr)
			return
		}
		data.EvidenceEnabled = true
		data.Attachments = attachmentViews(attachments)
		data.CanUploadAttachments = current.actor.CanPay()
		data.AttachmentUploadURL = "/payments/incoming/" + url.PathEscape(id) + "/attachments"
	}
	templateName := "incoming-payment-detail-page"
	if isHTMX(r) && r.Method != http.MethodGet {
		status = http.StatusOK
		if r.Header.Get("HX-Target") == "incoming-payment-detail" || r.Header.Get("HX-Target") == "#incoming-payment-detail" {
			templateName = "incoming-payment-detail"
		}
	}
	s.render(w, status, templateName, data)
}

func (s *Server) webIncomingPaymentHistory(w http.ResponseWriter, r *http.Request, current session, invoiceID string) {
	record, balance, history, err := s.incomingInvoiceView(r, current, invoiceID)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	s.render(w, http.StatusOK, "incoming-payment-history", incomingPaymentHistoryPage{
		basePage:         basePage{Actor: current.actor, CSRF: current.csrf, Section: "sales"},
		Sale:             record,
		InvoiceBalance:   balance,
		IncomingPayments: history,
	})
}

func (s *Server) incomingInvoiceView(r *http.Request, current session, invoiceID string) (salesDocumentJSON, *invoiceBalanceJSON, []incomingPaymentJSON, error) {
	record, err := s.sales.Get(r.Context(), current.actor, invoiceID)
	if err != nil {
		return salesDocumentJSON{}, nil, nil, err
	}
	view, err := s.fromSales(r.Context(), record, current.actor)
	if err != nil {
		return salesDocumentJSON{}, nil, nil, err
	}
	if record.Type != sales.TypeInvoice || record.IssuedAt.IsZero() {
		return view, nil, nil, nil
	}
	balance, err := s.incomingPayments.InvoiceBalance(r.Context(), current.actor, invoiceID)
	if err != nil {
		return salesDocumentJSON{}, nil, nil, err
	}
	balanceView := fromInvoiceBalance(invoiceID, balance, current.actor)
	history, err := s.incomingPayments.History(r.Context(), current.actor, invoiceID)
	if err != nil {
		return salesDocumentJSON{}, nil, nil, err
	}
	result := make([]incomingPaymentJSON, len(history))
	for i, item := range history {
		result[i] = fromIncomingPayment(item, current.actor)
	}
	return view, &balanceView, result, nil
}

func incomingPaymentFormFromRequest(r *http.Request) incomingPaymentForm {
	input := incomingPaymentForm{PaymentDate: r.Form.Get("payment_date"), Method: r.Form.Get("method"),
		PaymentAccountID: r.Form.Get("payment_account_id"), Reference: r.Form.Get("reference"), Cash: r.Form.Get("cash")}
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
		if r.Form.Get(prefix+"present") == "" && r.Form.Get(prefix+"invoice_id") == "" && r.Form.Get(prefix+"cash") == "" && r.Form.Get(prefix+"confirmed_withholding") == "" {
			continue
		}
		input.Allocations = append(input.Allocations, incomingPaymentAllocationInputJSON{InvoiceID: r.Form.Get(prefix + "invoice_id"), Cash: r.Form.Get(prefix + "cash"),
			ConfirmedWithholding: r.Form.Get(prefix + "confirmed_withholding"), WithholdingReference: r.Form.Get(prefix + "withholding_reference")})
	}
	return input
}

func incomingPaymentCommand(input incomingPaymentForm) (accounting.RecordIncomingPaymentInput, error) {
	return toIncomingPaymentInput(incomingPaymentInputJSON{PaymentDate: input.PaymentDate, Method: input.Method,
		PaymentAccountID: input.PaymentAccountID, Reference: input.Reference, Cash: input.Cash, Allocations: input.Allocations})
}

func exactIncomingPaymentPreview(input accounting.RecordIncomingPaymentInput) (paymentPreview, error) {
	converted := accounting.RecordPaymentInput{Cash: input.Cash, Allocations: make([]accounting.PaymentAllocationInput, len(input.Allocations))}
	for i, allocation := range input.Allocations {
		converted.Allocations[i] = accounting.PaymentAllocationInput{Cash: allocation.Cash, ConfirmedWithholding: allocation.ConfirmedWithholding}
	}
	return exactPaymentPreview(converted)
}

func incomingPaymentFieldErrors(err error) map[string]string {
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
		field = "invoice_id"
	case "cash", "confirmed_withholding", "withholding_reference", "invoice_id":
	default:
		result[fmt.Sprintf("allocation_%d", validation.Allocation)] = err.Error()
	}
	result[fmt.Sprintf("allocation_%d_%s", validation.Allocation, field)] = err.Error()
	return result
}

func incomingPaymentWebStatus(err error) int {
	switch {
	case errors.Is(err, accounting.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, accounting.ErrPaymentPermission):
		return http.StatusForbidden
	case errors.Is(err, accounting.ErrConflict), errors.Is(err, accounting.ErrIdempotencyConflict), errors.Is(err, payment.ErrAlreadyReversed):
		return http.StatusConflict
	default:
		return http.StatusBadRequest
	}
}
