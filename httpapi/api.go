package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"agentaccount/accounting"
	"agentaccount/document"
	"agentaccount/expense"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/payment"
	"agentaccount/purchase"
	"agentaccount/sales"
	"agentaccount/tax"
)

type errorBody struct {
	Error errorDetail `json:"error"`
}
type errorDetail struct {
	Code            string `json:"code"`
	Message         string `json:"message"`
	CurrentStatus   string `json:"current_status,omitempty"`
	CurrentVersion  uint64 `json:"current_version,omitempty"`
	Field           string `json:"field,omitempty"`
	LineIndex       *int   `json:"line_index,omitempty"`
	AllocationIndex *int   `json:"allocation_index,omitempty"`
}

func (s *Server) handleAPI(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.auth.Actor(bearerToken(r.Header.Get("Authorization")))
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "authentication_required", "A valid bearer token is required.", nil)
		return
	}
	actor.AgentID = strings.TrimSpace(r.Header.Get("X-Agent-ID"))
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	switch {
	case path == "/dashboard" && s.dashboard != nil:
		s.apiDashboard(w, r, actor)
	case path == "/expenses" && r.Method == http.MethodPost:
		s.apiCreate(w, r, actor)
	case path == "/expenses" && r.Method == http.MethodGet:
		s.apiList(w, r, actor)
	case path == "/reports/approved-expenses" && r.Method == http.MethodGet:
		s.apiApprovedTotal(w, r, actor)
	case path == "/exports/preview" && r.Method == http.MethodPost && s.exports != nil:
		s.apiExportPreview(w, r, actor)
	case path == "/exports" && r.Method == http.MethodPost && s.exports != nil:
		s.apiExportCreate(w, r, actor)
	case strings.HasPrefix(path, "/exports/") && s.exports != nil:
		s.apiExport(w, r, actor, strings.TrimPrefix(path, "/exports/"))
	case strings.HasPrefix(path, "/attachments/") && s.attachments != nil:
		s.apiAttachment(w, r, actor, strings.TrimPrefix(path, "/attachments/"))
	case strings.HasPrefix(path, "/settings/company/assets") && s.attachments != nil:
		s.apiCompanyAssets(w, r, actor, strings.TrimPrefix(path, "/settings/company/assets"))
	case path == "/contacts" && s.contacts != nil:
		s.apiContacts(w, r, actor)
	case path == "/items" && s.items != nil:
		s.apiItems(w, r, actor)
	case path == "/projects" && s.projects != nil:
		s.apiProjects(w, r, actor)
	case path == "/categories" && s.categories != nil:
		s.apiCategories(w, r, actor)
	case path == "/payment-accounts" && s.paymentAccounts != nil:
		s.apiPaymentAccounts(w, r, actor)
	case path == "/settings/company" && s.settings != nil:
		s.apiSettingsCompany(w, r, actor)
	case strings.HasPrefix(path, "/settings/numbering/") && s.settings != nil:
		s.apiSettingsNumbering(w, r, actor, strings.TrimPrefix(path, "/settings/numbering/"))
	case path == "/purchase-orders" && s.purchases != nil:
		s.apiPurchaseOrders(w, r, actor)
	case strings.HasPrefix(path, "/purchase-orders/") && s.purchases != nil:
		s.apiPurchaseOrder(w, r, actor, strings.TrimPrefix(path, "/purchase-orders/"))
	case path == "/receipts" && s.sales != nil:
		s.apiCreateFiscal(w, r, actor, sales.TypeReceipt)
	case path == "/tax-invoices" && s.sales != nil:
		s.apiCreateFiscal(w, r, actor, sales.TypeTaxInvoice)
	case path == "/credit-notes" && s.sales != nil:
		s.apiCreateAdjustment(w, r, actor, sales.TypeCreditNote)
	case path == "/debit-notes" && s.sales != nil:
		s.apiCreateAdjustment(w, r, actor, sales.TypeDebitNote)
	case path == "/sales" && s.sales != nil:
		s.apiSales(w, r, actor)
	case strings.HasPrefix(path, "/sales/") && s.sales != nil:
		s.apiSale(w, r, actor, strings.TrimPrefix(path, "/sales/"))
	case path == "/payments/incoming" && s.incomingPayments != nil:
		s.apiIncomingPayments(w, r, actor)
	case path == "/payments/incoming/preview" && s.incomingPayments != nil:
		s.apiIncomingPaymentPreview(w, r, actor)
	case strings.HasPrefix(path, "/payments/incoming/") && s.incomingPayments != nil:
		s.apiIncomingPayment(w, r, actor, strings.TrimPrefix(path, "/payments/incoming/"))
	case strings.HasPrefix(path, "/invoices/") && s.incomingPayments != nil:
		s.apiInvoiceIncomingPayments(w, r, actor, strings.TrimPrefix(path, "/invoices/"))
	case path == "/payments" && (s.payments != nil || s.dashboard != nil):
		s.apiPayments(w, r, actor)
	case path == "/payments/withholding-settlements" && s.payments != nil:
		s.apiWithholdingSettlements(w, r, actor)
	case strings.HasPrefix(path, "/payments/") && s.payments != nil:
		s.apiPayment(w, r, actor, strings.TrimPrefix(path, "/payments/"))
	case path == "/payables" && r.Method == http.MethodGet && s.payments != nil:
		s.apiPayables(w, r, actor, false)
	case path == "/payables/outstanding" && r.Method == http.MethodGet && s.payments != nil:
		s.apiPayables(w, r, actor, true)
	case strings.HasPrefix(path, "/expenses/"):
		s.apiExpense(w, r, actor, strings.TrimPrefix(path, "/expenses/"))
	default:
		writeError(w, r, http.StatusNotFound, "not_found", "API endpoint not found.", nil)
	}
}

func (s *Server) apiCreate(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	var input draftJSON
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_json", err.Error(), nil)
		return
	}
	draft, err := toDraft(input)
	if err == nil {
		var record expense.Expense
		record, err = s.expenses.Create(r.Context(), actor, draft, r.Header.Get("Idempotency-Key"))
		if err == nil {
			writeJSON(w, http.StatusCreated, map[string]any{"expense": fromExpense(record, actor)})
			return
		}
	}
	s.writeServiceError(w, r, actor, "", err)
}

func (s *Server) apiList(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	filter, err := parseFilter(r)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "validation_failed", err.Error(), nil)
		return
	}
	page, err := s.expenses.List(r.Context(), actor, filter)
	if err != nil {
		s.writeServiceError(w, r, actor, "", err)
		return
	}
	result := make([]expenseJSON, len(page.Expenses))
	for i, record := range page.Expenses {
		result[i] = fromExpense(record, actor)
	}
	writeJSON(w, http.StatusOK, map[string]any{"expenses": result, "count": len(result), "total": page.Total,
		"page": page.Page, "page_size": page.PageSize, "total_pages": page.TotalPages, "sort": filter.Sort})
}

func (s *Server) apiExpense(w http.ResponseWriter, r *http.Request, actor party.Actor, remainder string) {
	parts := strings.Split(strings.Trim(remainder, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, r, http.StatusNotFound, "not_found", "Expense not found.", nil)
		return
	}
	id := parts[0]
	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			record, err := s.expenses.Get(r.Context(), actor, id)
			if err != nil {
				s.writeServiceError(w, r, actor, id, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"expense": fromExpense(record, actor)})
		case http.MethodPatch:
			s.apiUpdate(w, r, actor, id)
		default:
			w.Header().Set("Allow", "GET, PATCH")
			writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
		}
		return
	}
	if len(parts) == 2 && parts[1] == "attachments" && s.attachments != nil {
		s.apiExpenseAttachments(w, r, actor, id)
		return
	}
	if len(parts) == 2 && parts[1] == "audit" && r.Method == http.MethodGet {
		s.apiAudit(w, r, actor, id)
		return
	}
	if len(parts) == 2 && parts[1] == "payments" && r.Method == http.MethodGet && s.payments != nil {
		s.apiPaymentHistory(w, r, actor, id)
		return
	}
	if len(parts) == 2 && parts[1] == "purchase-order" {
		if r.Method != http.MethodPut {
			w.Header().Set("Allow", http.MethodPut)
			writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
			return
		}
		s.apiLinkPurchase(w, r, actor, id)
		return
	}
	if len(parts) != 2 || r.Method != http.MethodPost {
		writeError(w, r, http.StatusNotFound, "not_found", "API endpoint not found.", nil)
		return
	}
	var input struct {
		ExpectedVersion uint64 `json:"expected_version"`
		Reason          string `json:"reason"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_json", err.Error(), nil)
		return
	}
	var record expense.Expense
	var err error
	switch parts[1] {
	case "submit":
		record, err = s.expenses.Submit(r.Context(), actor, id, input.ExpectedVersion, r.Header.Get("Idempotency-Key"))
	case "approve":
		record, err = s.expenses.Approve(r.Context(), actor, id, input.ExpectedVersion, r.Header.Get("Idempotency-Key"))
	case "reject":
		record, err = s.expenses.Reject(r.Context(), actor, id, input.ExpectedVersion, input.Reason, r.Header.Get("Idempotency-Key"))
	default:
		writeError(w, r, http.StatusNotFound, "not_found", "Expense action not found.", nil)
		return
	}
	if err != nil {
		s.writeServiceError(w, r, actor, id, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"expense": fromExpense(record, actor)})
}

func (s *Server) apiLinkPurchase(w http.ResponseWriter, r *http.Request, actor party.Actor, id string) {
	var input struct {
		ExpectedVersion uint64 `json:"expected_version"`
		PurchaseOrderID string `json:"purchase_order_id"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_json", err.Error(), nil)
		return
	}
	record, err := s.expenses.LinkPurchase(r.Context(), actor, id, input.ExpectedVersion, input.PurchaseOrderID, r.Header.Get("Idempotency-Key"))
	if err != nil {
		s.writeServiceError(w, r, actor, id, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"expense": fromExpense(record, actor)})
}

func (s *Server) apiUpdate(w http.ResponseWriter, r *http.Request, actor party.Actor, id string) {
	var input struct {
		ExpectedVersion uint64 `json:"expected_version"`
		draftJSON
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_json", err.Error(), nil)
		return
	}
	draft, err := toDraft(input.draftJSON)
	if err == nil {
		var record expense.Expense
		record, err = s.expenses.Update(r.Context(), actor, id, input.ExpectedVersion, draft, r.Header.Get("Idempotency-Key"))
		if err == nil {
			writeJSON(w, http.StatusOK, map[string]any{"expense": fromExpense(record, actor)})
			return
		}
	}
	s.writeServiceError(w, r, actor, id, err)
}

func (s *Server) apiAudit(w http.ResponseWriter, r *http.Request, actor party.Actor, id string) {
	events, err := s.expenses.Audit(r.Context(), actor, id)
	if err != nil {
		s.writeServiceError(w, r, actor, id, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"audit_events": fromAudit(events)})
}

func (s *Server) apiApprovedTotal(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	filter, err := parseFilter(r)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "validation_failed", err.Error(), nil)
		return
	}
	report, err := s.expenses.ApprovedTotal(r.Context(), actor, filter)
	if err != nil {
		s.writeServiceError(w, r, actor, "", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"report": map[string]any{
		"basis": "supplier document date", "status": "approved", "count": report.Count,
		"from": datePointer(report.From), "to": datePointer(report.To), "totals": fromTotals(report.Totals),
	}})
}

func (s *Server) writeServiceError(w http.ResponseWriter, r *http.Request, actor party.Actor, id string, err error) {
	status, code := http.StatusInternalServerError, "internal_error"
	var maxBytesError *http.MaxBytesError
	switch {
	case errors.Is(err, errInvalidMultipart):
		status, code = http.StatusBadRequest, "invalid_multipart"
	case errors.Is(err, document.ErrInvalidMedia):
		status, code = http.StatusBadRequest, "invalid_media"
	case errors.Is(err, document.ErrFileTooLarge), errors.As(err, &maxBytesError):
		status, code = http.StatusRequestEntityTooLarge, "file_too_large"
	case errors.Is(err, expense.ErrPermission), errors.Is(err, purchase.ErrPermission), errors.Is(err, sales.ErrPermission), errors.Is(err, party.ErrPermission), errors.Is(err, accounting.ErrPaymentPermission), errors.Is(err, accounting.ErrDashboardPermission):
		status, code = http.StatusForbidden, "permission_denied"
	case errors.Is(err, expense.ErrInvalid), errors.Is(err, payment.ErrInvalid), errors.Is(err, purchase.ErrInvalid), errors.Is(err, sales.ErrInvalid), errors.Is(err, party.ErrInvalid), errors.Is(err, accounting.ErrDashboardInvalid):
		status, code = http.StatusBadRequest, "validation_failed"
	case errors.Is(err, expense.ErrInvalidTransition), errors.Is(err, purchase.ErrInvalidTransition), errors.Is(err, sales.ErrInvalidTransition), errors.Is(err, payment.ErrAlreadyReversed):
		status, code = http.StatusConflict, "invalid_transition"
	case errors.Is(err, expense.ErrSelfApproval):
		status, code = http.StatusForbidden, "self_approval_denied"
	case errors.Is(err, expense.ErrStaleVersion), errors.Is(err, purchase.ErrStaleVersion), errors.Is(err, sales.ErrStaleVersion), errors.Is(err, party.ErrConflict), errors.Is(err, accounting.ErrConflict), errors.Is(err, accounting.ErrIdempotencyConflict):
		status, code = http.StatusConflict, "conflict"
	case errors.Is(err, accounting.ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, money.ErrInvalid), errors.Is(err, tax.ErrInvalid):
		status, code = http.StatusBadRequest, "validation_failed"
	}
	message := "The request could not be completed."
	if status < 500 {
		message = err.Error()
	}
	var current *expense.Expense
	if status == http.StatusConflict && id != "" {
		if record, getErr := s.expenses.Get(r.Context(), actor, id); getErr == nil {
			current = &record
		} else if s.payments != nil {
			if record, getErr := s.payments.Get(r.Context(), actor, id); getErr == nil {
				detail := errorDetail{Code: code, Message: message, CurrentStatus: "recorded", CurrentVersion: 1}
				if record.Reversal != nil {
					detail.CurrentStatus, detail.CurrentVersion = "reversed", 2
				}
				writeJSON(w, status, errorBody{Error: detail})
				return
			}
		}
		if s.purchases != nil {
			if record, getErr := s.purchases.Get(r.Context(), actor, id); getErr == nil {
				writeJSON(w, status, errorBody{Error: errorDetail{Code: code, Message: message, CurrentStatus: string(record.Status), CurrentVersion: record.Version}})
				return
			}
		}
		if s.sales != nil {
			if record, getErr := s.sales.Get(r.Context(), actor, id); getErr == nil {
				writeJSON(w, status, errorBody{Error: errorDetail{Code: code, Message: message, CurrentStatus: string(record.Status), CurrentVersion: record.Version}})
				return
			}
		}
		if s.incomingPayments != nil {
			if record, getErr := s.incomingPayments.Get(r.Context(), actor, id); getErr == nil {
				detail := errorDetail{Code: code, Message: message, CurrentStatus: "recorded", CurrentVersion: 1}
				if record.Reversal != nil {
					detail.CurrentStatus, detail.CurrentVersion = "reversed", 2
				}
				writeJSON(w, status, errorBody{Error: detail})
				return
			}
		}
	}
	var contactValidation *party.ValidationError
	if errors.As(err, &contactValidation) {
		writeJSON(w, status, errorBody{Error: errorDetail{Code: code, Message: message, Field: contactValidation.Field}})
		return
	}
	var purchaseValidation *purchase.ValidationError
	if errors.As(err, &purchaseValidation) {
		detail := errorDetail{Code: code, Message: message, Field: purchaseValidation.Field}
		if purchaseValidation.Line >= 0 {
			detail.LineIndex = &purchaseValidation.Line
		}
		writeJSON(w, status, errorBody{Error: detail})
		return
	}
	var documentValidation *document.ValidationError
	if errors.As(err, &documentValidation) {
		detail := errorDetail{Code: code, Message: message, Field: documentValidation.Field}
		if documentValidation.Line >= 0 {
			detail.LineIndex = &documentValidation.Line
		}
		writeJSON(w, status, errorBody{Error: detail})
		return
	}
	var paymentValidation *payment.ValidationError
	if errors.As(err, &paymentValidation) {
		detail := errorDetail{Code: code, Message: message, Field: paymentValidation.Field}
		if paymentValidation.Allocation >= 0 {
			detail.AllocationIndex = &paymentValidation.Allocation
		}
		writeJSON(w, status, errorBody{Error: detail})
		return
	}
	var validation *expense.ValidationError
	if errors.As(err, &validation) {
		writeErrorFields(w, status, code, message, current, validation)
		return
	}
	writeError(w, r, status, code, message, current)
}

func writeError(w http.ResponseWriter, _ *http.Request, status int, code, message string, current *expense.Expense) {
	writeErrorFields(w, status, code, message, current, nil)
}

func writeErrorFields(w http.ResponseWriter, status int, code, message string, current *expense.Expense, validation *expense.ValidationError) {
	detail := errorDetail{Code: code, Message: message}
	if current != nil {
		detail.CurrentStatus, detail.CurrentVersion = string(current.Status), current.Version
	}
	if validation != nil {
		detail.Field = validation.Field
		if validation.Line >= 0 {
			detail.LineIndex = &validation.Line
		}
	}
	writeJSON(w, status, errorBody{Error: detail})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func decodeJSON(r *http.Request, target any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("invalid request JSON: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("request must contain exactly one JSON object")
	}
	return nil
}

func parseFilter(r *http.Request) (accounting.ExpenseFilter, error) {
	from, to, err := parseDates(r)
	if err != nil {
		return accounting.ExpenseFilter{}, err
	}
	filter := accounting.ExpenseFilter{Query: r.URL.Query().Get("q"), Party: r.URL.Query().Get("party"), Project: r.URL.Query().Get("project"), From: from, To: to, Sort: r.URL.Query().Get("sort"), Page: 1, PageSize: 20}
	if filter.Sort == "" {
		filter.Sort = "document_date_desc"
	}
	validSorts := map[string]bool{"document_date_desc": true, "document_date_asc": true, "supplier_asc": true, "gross_asc": true, "gross_desc": true}
	if !validSorts[filter.Sort] {
		return accounting.ExpenseFilter{}, errors.New("sort must be document_date_desc, document_date_asc, supplier_asc, gross_asc, or gross_desc")
	}
	for name, destination := range map[string]*int{"page": &filter.Page, "page_size": &filter.PageSize} {
		if value := r.URL.Query().Get(name); value != "" {
			parsed, err := strconv.Atoi(value)
			if err != nil || parsed < 1 {
				return accounting.ExpenseFilter{}, fmt.Errorf("%s must be a positive integer", name)
			}
			*destination = parsed
		}
	}
	if filter.PageSize > 100 {
		return accounting.ExpenseFilter{}, errors.New("page_size must not exceed 100")
	}
	if value := r.URL.Query().Get("status"); value != "" {
		status := expense.Status(value)
		if !status.Valid() {
			return accounting.ExpenseFilter{}, errors.New("status must be draft, submitted, approved, or rejected")
		}
		filter.Status = &status
	}
	return filter, nil
}

func parseDates(r *http.Request) (*time.Time, *time.Time, error) {
	var result []*time.Time
	for _, name := range []string{"from", "to"} {
		value := r.URL.Query().Get(name)
		if value == "" {
			result = append(result, nil)
			continue
		}
		date, err := time.Parse("2006-01-02", value)
		if err != nil {
			return nil, nil, fmt.Errorf("%s must be YYYY-MM-DD", name)
		}
		result = append(result, &date)
	}
	if result[0] != nil && result[1] != nil && result[0].After(*result[1]) {
		return nil, nil, errors.New("from must not be after to")
	}
	return result[0], result[1], nil
}

func datePointer(value *time.Time) string {
	if value == nil {
		return ""
	}
	return value.Format("2006-01-02")
}

func expectedVersion(value string) (uint64, error) {
	version, err := strconv.ParseUint(value, 10, 64)
	if err != nil || version == 0 {
		return 0, errors.New("a positive expected version is required")
	}
	return version, nil
}
