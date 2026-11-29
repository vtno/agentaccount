package httpapi

import (
	"bytes"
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
	"agentaccount/masterdata"
	"agentaccount/party"
	"agentaccount/purchase"
	"agentaccount/sales"
)

const sessionCookie = "kimi_demo_session"

type pageData struct {
	Actor                  party.Actor
	CSRF                   string
	Section                string
	Error                  string
	FieldErrors            map[string]string
	Expenses               []expenseJSON
	Expense                expenseJSON
	Audit                  []auditJSON
	Report                 accounting.ApprovedReport
	Totals                 totalsJSON
	Input                  draftJSON
	SupplierContacts       []contactJSON
	ProjectOptions         []selectOption
	Version                uint64
	Status                 string
	Query                  string
	Party                  string
	Project                string
	From                   string
	To                     string
	Sort                   string
	SortLabel              string
	Pagination             accounting.ExpensePage
	Payables               []payableJSON
	Payable                *payableJSON
	PayableTotals          payableTotalsJSON
	PayablePagination      accounting.PayablePage
	OutstandingOnly        bool
	PaymentInput           paymentForm
	Preview                paymentPreview
	Payment                paymentJSON
	Payments               []paymentJSON
	IncomingPaymentInput   incomingPaymentForm
	IncomingPayment        incomingPaymentJSON
	IncomingPayments       []incomingPaymentJSON
	InvoiceBalance         *invoiceBalanceJSON
	Purchases              []purchaseOrderJSON
	Purchase               purchaseOrderJSON
	PurchaseInput          purchaseDraftJSON
	PurchaseIssueInput     purchaseIssueForm
	PurchaseReceivingInput purchaseReceivingForm
	PurchaseTransition     string
	TransitionInput        purchaseTransitionForm
	PurchaseCanIssue       bool
	PurchaseCanReceive     bool
	PurchaseLines          []purchaseLineView
	PurchaseAudit          []purchaseAuditView
	PurchaseExpenses       []purchaseExpenseView
	PurchaseTotals         purchaseTotalsJSON
	PurchasePagination     accounting.PurchasePage
	PurchaseActiveFilters  []purchaseActiveFilterView
	Sales                  []salesDocumentJSON
	SalesPagination        accounting.SalesPage
	SalesTotals            purchaseTotalsJSON
	SalesActiveFilters     []purchaseActiveFilterView
	Sale                   salesDocumentJSON
	SalesInput             salesDraftJSON
	FiscalInput            fiscalDraftJSON
	FiscalType             string
	FiscalInvoice          salesDocumentJSON
	ReceiptAllocations     []receiptAllocationOption
	AdjustmentInput        adjustmentForm
	AdjustmentType         string
	AdjustmentCollection   string
	AdjustmentSource       salesDocumentJSON
	AdjustmentPreview      *salesDocumentJSON
	SalesRelations         []salesRelationView
	SalesAudit             []auditJSON
	SalesAction            string
	SalesActionInput       salesActionForm
	SalesCanAct            bool
	CustomerContacts       []contactJSON
	SalesProjectOptions    []selectOption
	DocumentType           string
	EditorLines            []lineJSON
	EditorLinePath         string
	Company                companyJSON
	CompanyInput           companyJSON
	Attachments            []attachmentView
	EvidenceEnabled        bool
	CanUploadAttachments   bool
	AttachmentUploadURL    string
	Contacts               []contactJSON
	ContactInput           contactInputJSON
	MasterDataKind         string
	Items                  []itemJSON
	ItemInput              itemInputJSON
	Projects               []projectJSON
	ProjectInput           projectInputJSON
	Categories             []categoryJSON
	CategoryInput          categoryInputJSON
	PaymentAccounts        []paymentAccountJSON
	PaymentAccountInput    paymentAccountInputJSON
	Numbering              numberingJSON
	NumberingInput         numberingForm
	Success                string
	Reason                 string
	PrevURL                string
	NextURL                string
	Key                    string
	Next                   string
	ExportInput            accounting.ExportFilter
	ExportPreview          *accounting.ExportPreview
	ExportJob              accounting.ExportJob
	ExportCounts           []exportCountView
	ExportSummary          []exportSummaryView
	ExportWorksheets       []string
	ExportAudit            []auditJSON
	Dashboard              *dashboardPageView
	DashboardFilter        accounting.DashboardFilter
	SalesScope             string
	DateBasis              string
	PaymentActivity        *paymentActivityPageView
	PaymentActivityFilter  accounting.PaymentActivityFilter
}

func (s *Server) browserSession(r *http.Request) (session, bool) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return session{}, false
	}
	return s.sessions.get(cookie.Value)
}

func (s *Server) validCSRF(r *http.Request, current session) bool {
	if err := r.ParseForm(); err != nil {
		return false
	}
	token := r.Form.Get("csrf")
	return token != "" && token == current.csrf
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusOK, "login", pageData{Next: r.URL.Query().Get("next")})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid sign-in form", http.StatusBadRequest)
		return
	}
	actor, ok := s.auth.Actor(r.Form.Get("identity"))
	if !ok {
		s.render(w, http.StatusUnauthorized, "login", pageData{Error: "Choose a fictional demo identity.", Next: r.Form.Get("next")})
		return
	}
	token, _, err := s.sessions.create(actor)
	if err != nil {
		http.Error(w, "Could not create session", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	next := r.Form.Get("next")
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/api/") {
		next = "/expenses"
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	current, ok := s.browserSession(r)
	if !ok || !s.validCSRF(r, current) {
		http.Error(w, "Invalid session", http.StatusForbidden)
		return
	}
	cookie, _ := r.Cookie(sessionCookie)
	s.sessions.delete(cookie.Value)
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) webList(w http.ResponseWriter, r *http.Request, current session) {
	filter, err := parseFilter(r)
	if err != nil {
		s.render(w, http.StatusBadRequest, "list", pageData{Actor: current.actor, CSRF: current.csrf, Error: err.Error()})
		return
	}
	page, err := s.expenses.List(r.Context(), current.actor, filter)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	report, err := s.expenses.ApprovedTotal(r.Context(), current.actor, filter)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	result := make([]expenseJSON, len(page.Expenses))
	for i, record := range page.Expenses {
		result[i] = fromExpense(record, current.actor)
	}
	data := pageData{Actor: current.actor, CSRF: current.csrf, Expenses: result, Report: report, Pagination: page,
		Totals: fromTotals(report.Totals), Status: r.URL.Query().Get("status"), Query: r.URL.Query().Get("q"), Party: filter.Party,
		Project: filter.Project, From: r.URL.Query().Get("from"), To: r.URL.Query().Get("to"), Sort: filter.Sort}
	if page.Page > 1 {
		data.PrevURL = pageURL(r, page.Page-1)
	}
	if page.Page < page.TotalPages {
		data.NextURL = pageURL(r, page.Page+1)
	}
	s.render(w, http.StatusOK, "list", data)
}

func (s *Server) webNew(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanPrepare() {
		http.Error(w, "A preparer role is required to create expenses.", http.StatusForbidden)
		return
	}
	input := draftJSON{DocumentDate: s.now().UTC().Format("2006-01-02"), WithholdingRate: "0.00", Supplier: supplierJSON{SupplierID: "sup-demo", LegalName: "บริษัท สมมุติ จำกัด", TaxID: "0105551111111", Branch: "00000"},
		Lines: []lineJSON{{Number: 1, Quantity: "1", Unit: "item", UnitPrice: "0.00", Discount: "0.00", VATTreatment: "excluded", VATRate: "7.00"}}}
	s.renderEditor(w, r, http.StatusOK, current, input, expenseJSON{}, nil, nil)
}

func (s *Server) webCreate(w http.ResponseWriter, r *http.Request, current session) {
	input, err := s.formDraft(r, current.actor)
	var draft expense.Draft
	if err == nil {
		draft, err = toDraft(input)
	}
	if err == nil {
		var record expense.Expense
		record, err = s.expenses.Create(r.Context(), current.actor, draft, r.Form.Get("idempotency_key"))
		if err == nil {
			redirectWeb(w, r, "/expenses/"+record.ID)
			return
		}
	}
	s.renderEditor(w, r, http.StatusBadRequest, current, input, expenseJSON{}, err, nil)
}

func (s *Server) webPreview(w http.ResponseWriter, r *http.Request, current session) {
	input, err := s.formDraft(r, current.actor)
	var draft expense.Draft
	if err == nil {
		draft, err = toDraft(input)
	}
	var totals *totalsJSON
	if err == nil {
		var record expense.Expense
		record, err = expense.New("preview", current.actor, draft, s.now())
		if err == nil {
			calculated, calculateErr := record.Totals()
			if calculateErr == nil {
				value := fromTotals(calculated)
				totals = &value
			}
		}
	}
	s.renderEditor(w, r, http.StatusOK, current, input, expenseJSON{ID: r.Form.Get("id"), Version: versionForm(r)}, err, totals)
}

func (s *Server) webExpense(w http.ResponseWriter, r *http.Request, current session, remainder string) {
	parts := strings.Split(strings.Trim(remainder, "/"), "/")
	id := parts[0]
	if len(parts) == 1 && r.Method == http.MethodGet {
		s.webDetail(w, r, current, id, "")
		return
	}
	if len(parts) == 2 && parts[1] == "payments" && r.Method == http.MethodGet && s.payments != nil {
		s.webPaymentHistory(w, r, current, id)
		return
	}
	if len(parts) == 2 && parts[1] == "attachments" && s.attachments != nil {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		s.webExpenseAttachmentUpload(w, r, current, id)
		return
	}
	if len(parts) == 2 && parts[1] == "edit" {
		switch r.Method {
		case http.MethodGet:
			record, err := s.expenses.Get(r.Context(), current.actor, id)
			if err != nil {
				s.webError(w, r, current, err)
				return
			}
			s.renderEditor(w, r, http.StatusOK, current, draftFromExpense(fromExpense(record, current.actor)), fromExpense(record, current.actor), nil, nil)
		case http.MethodPost:
			s.webUpdate(w, r, current, id)
		default:
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
		return
	}
	if len(parts) == 2 && r.Method == http.MethodPost {
		version, err := expectedVersion(r.Form.Get("version"))
		if err != nil {
			s.webDetail(w, r, current, id, err.Error())
			return
		}
		var record expense.Expense
		switch parts[1] {
		case "submit":
			record, err = s.expenses.Submit(r.Context(), current.actor, id, version, r.Form.Get("idempotency_key"))
		case "approve":
			record, err = s.expenses.Approve(r.Context(), current.actor, id, version, r.Form.Get("idempotency_key"))
		case "reject":
			record, err = s.expenses.Reject(r.Context(), current.actor, id, version, r.Form.Get("reason"), r.Form.Get("idempotency_key"))
		default:
			http.NotFound(w, r)
			return
		}
		if err != nil {
			if parts[1] == "submit" && errors.Is(err, expense.ErrInvalid) {
				if currentRecord, getErr := s.expenses.Get(r.Context(), current.actor, id); getErr == nil {
					jsonRecord := fromExpense(currentRecord, current.actor)
					s.renderEditor(w, r, http.StatusBadRequest, current, draftFromExpense(jsonRecord), jsonRecord, err, nil)
					return
				}
			}
			s.webDetail(w, r, current, id, err.Error())
			return
		}
		redirectWeb(w, r, "/expenses/"+record.ID)
		return
	}
	http.NotFound(w, r)
}

func (s *Server) webUpdate(w http.ResponseWriter, r *http.Request, current session, id string) {
	input, err := s.formDraft(r, current.actor)
	var draft expense.Draft
	if err == nil {
		draft, err = toDraft(input)
	}
	version, versionErr := expectedVersion(r.Form.Get("version"))
	if err == nil {
		err = versionErr
	}
	if err == nil {
		var record expense.Expense
		record, err = s.expenses.Update(r.Context(), current.actor, id, version, draft, r.Form.Get("idempotency_key"))
		if err == nil {
			redirectWeb(w, r, "/expenses/"+record.ID)
			return
		}
	}
	s.renderEditor(w, r, http.StatusBadRequest, current, input, expenseJSON{ID: id, Version: version}, err, nil)
}

func (s *Server) webDetail(w http.ResponseWriter, r *http.Request, current session, id, message string) {
	record, err := s.expenses.Get(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	events, err := s.expenses.Audit(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	var payable *payableJSON
	if record.Status == expense.StatusApproved && s.payments != nil {
		payable, err = s.expensePayable(r.Context(), current.actor, record)
		if err != nil {
			s.webError(w, r, current, err)
			return
		}
	}
	data := pageData{Actor: current.actor, CSRF: current.csrf, Expense: fromExpense(record, current.actor), Payable: payable, Audit: fromAudit(events), Error: message, Key: mustToken()}
	if s.attachments != nil {
		attachments, listErr := s.attachments.ListExpense(r.Context(), current.actor, id)
		if listErr != nil {
			s.webError(w, r, current, listErr)
			return
		}
		data.EvidenceEnabled = true
		data.Attachments = attachmentViews(attachments)
		data.CanUploadAttachments = current.actor.CanPrepare() && record.Status == expense.StatusDraft
		data.AttachmentUploadURL = "/expenses/" + url.PathEscape(id) + "/attachments"
	}
	status := http.StatusOK
	if message != "" && !isHTMX(r) {
		status = http.StatusConflict
	}
	s.render(w, status, "detail", data)
}

func (s *Server) renderEditor(w http.ResponseWriter, r *http.Request, status int, current session, input draftJSON, record expenseJSON, validation error, totals *totalsJSON) {
	for len(input.Lines) < 1 {
		input.Lines = append(input.Lines, lineJSON{Number: len(input.Lines) + 1, Discount: "0.00", VATTreatment: "none", VATRate: "0.00"})
	}
	for i := range input.Lines {
		input.Lines[i].Number = i + 1
	}
	if totals == nil && validation == nil {
		if draft, err := toDraft(input); err == nil {
			candidate, err := expense.New("preview", current.actor, draft, s.now())
			if err == nil {
				if calculated, err := candidate.Totals(); err == nil {
					value := fromTotals(calculated)
					totals = &value
				}
			}
		}
	}
	message := ""
	if validation != nil {
		message = validation.Error()
	}
	masterData, err := s.editorMasterData(r.Context(), current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	for i := range input.Lines {
		categoryOptions(masterData.categories, &input.Lines[i])
	}
	data := pageData{Actor: current.actor, CSRF: current.csrf, Input: input, Expense: record, SupplierContacts: masterData.contacts,
		ProjectOptions: projectOptions(masterData.projects, input.Project), Version: record.Version, Error: message, Key: mustToken(), FieldErrors: editorFieldErrors(validation)}
	if totals != nil {
		data.Totals = *totals
	}
	templateName := "editor"
	if isHTMX(r) && r.Method != http.MethodGet {
		status = http.StatusOK
		if r.Header.Get("HX-Target") == "expense-editor" || r.Header.Get("HX-Target") == "#expense-editor" {
			templateName = "editor-form"
		}
	}
	s.render(w, status, templateName, data)
}

func (s *Server) render(w http.ResponseWriter, status int, name string, data pageData) {
	var output bytes.Buffer
	if err := s.templates.ExecuteTemplate(&output, name, data); err != nil {
		http.Error(w, "Template rendering failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(output.Bytes())
}

func (s *Server) webError(w http.ResponseWriter, r *http.Request, current session, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, accounting.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, expense.ErrPermission), errors.Is(err, purchase.ErrPermission), errors.Is(err, sales.ErrPermission), errors.Is(err, party.ErrPermission), errors.Is(err, accounting.ErrPaymentPermission), errors.Is(err, accounting.ErrExportPermission), errors.Is(err, accounting.ErrDashboardPermission):
		status = http.StatusForbidden
	case errors.Is(err, accounting.ErrExportInvalid), errors.Is(err, accounting.ErrDashboardInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, accounting.ErrExportTooLarge):
		status = http.StatusRequestEntityTooLarge
	case errors.Is(err, accounting.ErrExportExpired):
		status = http.StatusGone
	case errors.Is(err, accounting.ErrExportNotReady), errors.Is(err, accounting.ErrConflict), errors.Is(err, accounting.ErrIdempotencyConflict):
		status = http.StatusConflict
	case errors.Is(err, expense.ErrInvalidTransition):
		status = http.StatusConflict
	case errors.Is(err, document.ErrInvalidMedia), errors.Is(err, errInvalidMultipart):
		status = http.StatusBadRequest
	case errors.Is(err, document.ErrFileTooLarge):
		status = http.StatusRequestEntityTooLarge
	}
	section := ""
	if strings.HasPrefix(r.URL.Path, "/overview") || strings.HasPrefix(r.URL.Path, "/dashboard") {
		section = "overview"
	}
	if strings.HasPrefix(r.URL.Path, "/payments") {
		section = "payments"
	}
	if strings.HasPrefix(r.URL.Path, "/purchases") {
		section = "purchases"
	}
	if strings.HasPrefix(r.URL.Path, "/sales") {
		section = "sales"
	}
	if strings.HasPrefix(r.URL.Path, "/exports") {
		section = "exports"
	}
	s.render(w, status, "error", pageData{Actor: current.actor, CSRF: current.csrf, Section: section, Error: err.Error()})
}

func (s *Server) formDraft(r *http.Request, actor party.Actor) (draftJSON, error) {
	var categories []masterdata.Category
	if s.categories != nil {
		var err error
		categories, err = s.categories.List(r.Context(), actor)
		if err != nil {
			return draftJSON{}, err
		}
	}
	input := draftJSON{
		Supplier:        supplierJSON{SupplierID: r.Form.Get("supplier_id"), LegalName: r.Form.Get("supplier_name"), TaxID: r.Form.Get("supplier_tax_id"), Branch: r.Form.Get("supplier_branch"), Address: r.Form.Get("supplier_address")},
		PurchaseOrderID: r.Form.Get("purchase_order_id"),
		DocumentDate:    r.Form.Get("document_date"), SupplierDocumentNumber: r.Form.Get("supplier_document_number"), Project: r.Form.Get("project"),
		Reference: r.Form.Get("reference"), Remarks: r.Form.Get("remarks"), InternalNotes: r.Form.Get("internal_notes"), WithholdingRate: r.Form.Get("withholding_rate"),
	}
	indices := map[int]bool{}
	for name := range r.Form {
		if !strings.HasPrefix(name, "line_") {
			continue
		}
		indexText, _, _ := strings.Cut(strings.TrimPrefix(name, "line_"), "_")
		if index, err := strconv.Atoi(indexText); err == nil && index >= 0 {
			indices[index] = true
		}
	}
	ordered := make([]int, 0, len(indices))
	for index := range indices {
		ordered = append(ordered, index)
	}
	sort.Ints(ordered)
	for _, i := range ordered {
		prefix := "line_" + strconv.Itoa(i) + "_"
		description := strings.TrimSpace(r.Form.Get(prefix + "description"))
		category := r.Form.Get(prefix + "category")
		quantity := r.Form.Get(prefix + "quantity")
		unit := r.Form.Get(prefix + "unit")
		unitPrice := r.Form.Get(prefix + "unit_price")
		if r.Form.Get(prefix+"present") == "" && description == "" && category == "" && quantity == "" && unit == "" && unitPrice == "" {
			continue
		}
		categoryCode, categoryName := parseCategoryValue(category, categories)
		input.Lines = append(input.Lines, lineJSON{Number: len(input.Lines) + 1, Description: description, CategoryCode: categoryCode, CategoryName: categoryName,
			Quantity: quantity, Unit: unit, UnitPrice: unitPrice, Discount: r.Form.Get(prefix + "discount"),
			VATTreatment: r.Form.Get(prefix + "vat_treatment"), VATRate: r.Form.Get(prefix + "vat_rate")})
	}
	return input, nil
}

func draftFromExpense(record expenseJSON) draftJSON {
	return draftJSON{Supplier: record.Supplier, PurchaseOrderID: record.PurchaseOrderID, DocumentDate: record.DocumentDate, SupplierDocumentNumber: record.SupplierDocumentNumber,
		Project: record.Project, Reference: record.Reference, Remarks: record.Remarks, InternalNotes: record.InternalNotes,
		WithholdingRate: record.WithholdingRate, Lines: record.Lines}
}

func versionForm(r *http.Request) uint64 {
	value, _ := strconv.ParseUint(r.Form.Get("version"), 10, 64)
	return value
}

func mustToken() string {
	value, err := randomToken()
	if err != nil {
		panic(fmt.Sprintf("generate form token: %v", err))
	}
	return value
}

func pageURL(r *http.Request, page int) string {
	query := r.URL.Query()
	query.Set("page", strconv.Itoa(page))
	return queryURL(r, query)
}

func withoutQuery(r *http.Request, name string) string {
	query := r.URL.Query()
	query.Del(name)
	query.Del("page")
	return queryURL(r, query)
}

func queryURL(r *http.Request, query url.Values) string {
	target := *r.URL
	target.RawQuery = query.Encode()
	target.ForceQuery = false
	return target.RequestURI()
}
