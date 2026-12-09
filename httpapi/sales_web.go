package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"agentaccount/accounting"
	"agentaccount/document"
	"agentaccount/masterdata"
	"agentaccount/party"
	"agentaccount/sales"
)

type salesRelationView struct {
	ID     string
	Number string
	Type   string
	Status string
	WebURL string
}

type salesActionForm struct {
	Number string
	Reason string
}

type salesListPage struct {
	basePage
	Sales              []salesDocumentJSON
	SalesPagination    accounting.SalesPage
	SalesTotals        purchaseTotalsJSON
	SalesActiveFilters []purchaseActiveFilterView
	DocumentType       string
	SalesScope         string
	DateBasis          string
	Status             string
	Query              string
	Party              string
	Project            string
	From               string
	To                 string
	Sort               string
	SortLabel          string
	PrevURL            string
	NextURL            string
}

type salesDetailPage struct {
	basePage
	Sale             salesDocumentJSON
	SalesRelations   []salesRelationView
	SalesAudit       []auditJSON
	SalesCanAct      bool
	InvoiceBalance   *invoiceBalanceJSON
	IncomingPayments []incomingPaymentJSON
}

type salesEditorPage struct {
	basePage
	SalesInput          salesDraftJSON
	Sale                salesDocumentJSON
	Totals              totalsJSON
	CustomerContacts    []contactJSON
	SalesProjectOptions []selectOption
	EditorLines         []lineJSON
	EditorLinePath      string
	Key                 string
}

type salesActionPage struct {
	basePage
	Sale             salesDocumentJSON
	SalesAction      string
	SalesActionInput salesActionForm
	SalesCanAct      bool
	Key              string
}

func (s *Server) salesWebRoutes(r *webRouter) {
	if s.sales == nil {
		return
	}
	r.Get("/receipts/new", func(w http.ResponseWriter, req *http.Request, current session) {
		s.webFiscalNew(w, req, current, sales.TypeReceipt)
	}).Post("/receipts", func(w http.ResponseWriter, req *http.Request, current session) {
		s.webFiscalCreate(w, req, current, sales.TypeReceipt)
	}).Get("/tax-invoices/new", func(w http.ResponseWriter, req *http.Request, current session) {
		s.webFiscalNew(w, req, current, sales.TypeTaxInvoice)
	}).Post("/tax-invoices", func(w http.ResponseWriter, req *http.Request, current session) {
		s.webFiscalCreate(w, req, current, sales.TypeTaxInvoice)
	})
	for _, adjustment := range []struct {
		prefix  string
		docType sales.Type
	}{
		{"/credit-notes", sales.TypeCreditNote},
		{"/debit-notes", sales.TypeDebitNote},
	} {
		r.Group(adjustment.prefix, func(r *webRouter) {
			r.Get("/new", func(w http.ResponseWriter, req *http.Request, current session) {
				s.webAdjustmentNew(w, req, current, adjustment.docType)
			}).Post("", func(w http.ResponseWriter, req *http.Request, current session) {
				s.webAdjustmentCreate(w, req, current, adjustment.docType)
			}).Post("/source", func(w http.ResponseWriter, req *http.Request, current session) {
				s.webAdjustmentSource(w, req, current, adjustment.docType)
			}).Post("/preview", func(w http.ResponseWriter, req *http.Request, current session) {
				s.webAdjustmentPreview(w, req, current, adjustment.docType)
			}).Post("/lines/add", func(w http.ResponseWriter, req *http.Request, current session) {
				s.webAdjustmentLineChange(w, req, current, adjustment.docType, false)
			}).Post("/lines/remove", func(w http.ResponseWriter, req *http.Request, current session) {
				s.webAdjustmentLineChange(w, req, current, adjustment.docType, true)
			})
		})
	}
	r.Group("/sales", func(r *webRouter) {
		r.Get("", s.webSales).
			Get("/new", s.webSaleNew).
			Post("", s.webSaleCreate).
			Post("/preview", s.webSalePreview).
			Post("/customer/select", s.webSaleCustomerSelect).
			Post("/lines/add", s.webSaleAddLine).
			Post("/lines/remove", s.webSaleRemoveLine).
			Get("/{id}", s.webSaleDetail).
			Get("/{id}/edit", func(w http.ResponseWriter, req *http.Request, current session) {
				s.webSaleEdit(w, req, current, req.PathValue("id"))
			}).
			Post("/{id}/edit", func(w http.ResponseWriter, req *http.Request, current session) {
				s.webSaleUpdate(w, req, current, req.PathValue("id"))
			})
		if s.salesPDFs != nil {
			r.Get("/{id}/pdf", func(w http.ResponseWriter, req *http.Request, current session) {
				s.webSalesPDF(w, req, current, req.PathValue("id"))
			})
		}
		if s.incomingPayments != nil {
			r.Get("/{id}/payments", func(w http.ResponseWriter, req *http.Request, current session) {
				s.webIncomingPaymentHistory(w, req, current, req.PathValue("id"))
			})
		}
		for _, action := range []string{"issue", "accept", "reject", "convert", "void"} {
			r.Get("/{id}/"+action, func(w http.ResponseWriter, req *http.Request, current session) {
				s.webSalesActionForm(w, req, current, req.PathValue("id"), action)
			}).Post("/{id}/"+action, func(w http.ResponseWriter, req *http.Request, current session) {
				s.webSalesActionSubmit(w, req, current, req.PathValue("id"), action)
			})
		}
	})
}

func (s *Server) webSales(w http.ResponseWriter, r *http.Request, current session) {
	filter, err := parseSalesFilter(r)
	if err != nil {
		s.render(w, http.StatusBadRequest, "sales-list", salesListPage{
			basePage:     basePage{Actor: current.actor, CSRF: current.csrf, Section: "sales", Error: err.Error()},
			DocumentType: r.URL.Query().Get("type"),
			SalesScope:   r.URL.Query().Get("scope"),
			DateBasis:    r.URL.Query().Get("date_basis"),
			Status:       r.URL.Query().Get("status"),
			Query:        r.URL.Query().Get("q"),
		})
		return
	}
	page, err := s.sales.List(r.Context(), current.actor, filter)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	result := make([]salesDocumentJSON, len(page.Documents))
	for i, record := range page.Documents {
		result[i], err = s.fromSales(r.Context(), record, current.actor)
		if err != nil {
			s.webError(w, r, current, err)
			return
		}
	}
	data := salesListPage{
		basePage:           basePage{Actor: current.actor, CSRF: current.csrf, Section: "sales"},
		Sales:              result,
		SalesPagination:    page,
		SalesTotals:        fromPurchaseTotals(accounting.PurchaseTotals{Count: page.Total, Totals: page.Totals}),
		SalesActiveFilters: salesActiveFilters(r, filter),
		SortLabel:          salesSortLabel(filter.Sort),
		DocumentType:       r.URL.Query().Get("type"),
		SalesScope:         filter.Scope,
		DateBasis:          filter.DateBasis,
		Status:             r.URL.Query().Get("status"),
		Query:              filter.Query,
		Party:              filter.Customer,
		Project:            filter.Project,
		From:               r.URL.Query().Get("from"),
		To:                 r.URL.Query().Get("to"),
		Sort:               filter.Sort,
	}
	if page.Page > 1 {
		data.PrevURL = pageURL(r, page.Page-1)
	}
	if page.Page < page.TotalPages {
		data.NextURL = pageURL(r, page.Page+1)
	}
	s.render(w, http.StatusOK, "sales-list", data)
}

func parseSalesFilter(r *http.Request) (accounting.SalesFilter, error) {
	from, to, err := parseDates(r)
	if err != nil {
		return accounting.SalesFilter{}, sales.NewValidationError(-1, "date", fmt.Errorf("%w: %v", sales.ErrInvalid, err))
	}
	if from != nil && to != nil && to.Before(*from) {
		return accounting.SalesFilter{}, sales.NewValidationError(-1, "to", fmt.Errorf("%w: to date must not precede from date", sales.ErrInvalid))
	}
	filter := accounting.SalesFilter{
		Query:     r.URL.Query().Get("q"),
		Customer:  r.URL.Query().Get("customer"),
		Project:   r.URL.Query().Get("project"),
		Scope:     strings.TrimSpace(r.URL.Query().Get("scope")),
		DateBasis: strings.TrimSpace(r.URL.Query().Get("date_basis")),
		From:      from,
		To:        to,
		Sort:      r.URL.Query().Get("sort"),
		Page:      1,
		PageSize:  20,
	}
	if value := r.URL.Query().Get("type"); value != "" {
		parsed := sales.Type(value)
		filter.Type = &parsed
	}
	if value := r.URL.Query().Get("status"); value != "" {
		parsed := sales.Status(value)
		filter.Status = &parsed
	}
	for name, destination := range map[string]*int{"page": &filter.Page, "page_size": &filter.PageSize} {
		if value := r.URL.Query().Get(name); value != "" {
			parsed, err := strconv.Atoi(value)
			if err != nil || parsed < 1 {
				return filter, sales.NewValidationError(-1, name, fmt.Errorf("%w: must be a positive integer", sales.ErrInvalid))
			}
			*destination = parsed
		}
	}
	if filter.PageSize > 100 {
		return filter, sales.NewValidationError(-1, "page_size", fmt.Errorf("%w: must not exceed 100", sales.ErrInvalid))
	}
	if filter.Type != nil && !filter.Type.Valid() {
		return filter, sales.NewValidationError(-1, "type", fmt.Errorf("%w: type must be quotation, invoice, receipt, tax_invoice, credit_note, or debit_note", sales.ErrInvalid))
	}
	if filter.Scope != "" && filter.Scope != "recognized" && filter.Scope != "all" {
		return filter, sales.NewValidationError(-1, "scope", fmt.Errorf("%w: scope must be recognized or all", sales.ErrInvalid))
	}
	if filter.Type != nil && filter.Scope != "" {
		return filter, sales.NewValidationError(-1, "scope", fmt.Errorf("%w: scope cannot be combined with type", sales.ErrInvalid))
	}
	if filter.DateBasis != "" && filter.DateBasis != "document_date" && filter.DateBasis != "tax_date" {
		return filter, sales.NewValidationError(-1, "date_basis", fmt.Errorf("%w: date_basis must be document_date or tax_date", sales.ErrInvalid))
	}
	if filter.Status != nil && !filter.Status.Valid() {
		return filter, sales.NewValidationError(-1, "status", fmt.Errorf("%w: status must be draft, sent, issued, accepted, rejected, or void", sales.ErrInvalid))
	}
	if filter.Sort != "" {
		switch filter.Sort {
		case "document_date_desc", "document_date_asc", "customer_asc", "gross_asc", "gross_desc":
		default:
			return filter, sales.NewValidationError(-1, "sort", fmt.Errorf("%w: invalid sales sort", sales.ErrInvalid))
		}
	}
	return filter, nil
}

func salesActiveFilters(r *http.Request, filter accounting.SalesFilter) []purchaseActiveFilterView {
	status := ""
	if filter.Status != nil {
		status = string(*filter.Status)
	}
	pageSize := ""
	if filter.PageSize != 20 {
		pageSize = strconv.Itoa(filter.PageSize)
	}
	values := r.URL.Query()
	items := []struct{ name, label, value string }{
		{"q", "Search", filter.Query}, {"type", "Type", values.Get("type")}, {"scope", "Scope", filter.Scope},
		{"date_basis", "Date basis", filter.DateBasis}, {"status", "Status", status},
		{"customer", "Customer", filter.Customer}, {"project", "Project", filter.Project}, {"from", "From", values.Get("from")},
		{"to", "To", values.Get("to")}, {"page_size", "Rows per page", pageSize},
	}
	var result []purchaseActiveFilterView
	for _, item := range items {
		if item.value != "" {
			result = append(result, purchaseActiveFilterView{Name: item.name, Label: item.label + ": " + item.value, RemoveURL: withoutQuery(r, item.name)})
		}
	}
	return result
}

func salesSortLabel(value string) string {
	switch value {
	case "document_date_asc":
		return "Sort: Oldest"
	case "customer_asc":
		return "Sort: Customer A–Z"
	case "gross_asc":
		return "Sort: Gross low to high"
	case "gross_desc":
		return "Sort: Gross high to low"
	default:
		return "Sort: Newest"
	}
}

func (s *Server) webSaleDetail(w http.ResponseWriter, r *http.Request, current session) {
	id := r.PathValue("id")
	record, err := s.sales.Get(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	view, err := s.fromSales(r.Context(), record, current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	events, err := s.sales.Audit(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	relations, err := s.salesRelations(r, current, record)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	data := salesDetailPage{
		basePage:       basePage{Actor: current.actor, CSRF: current.csrf, Section: "sales"},
		Sale:           view,
		SalesRelations: relations,
		SalesAudit:     fromAudit(events),
		SalesCanAct:    salesCanIssue(record, view),
	}
	if s.incomingPayments != nil && record.Type == sales.TypeInvoice && !record.IssuedAt.IsZero() {
		_, data.InvoiceBalance, data.IncomingPayments, err = s.incomingInvoiceView(r, current, id)
		if err != nil {
			s.webError(w, r, current, err)
			return
		}
	}
	s.render(w, http.StatusOK, "sales-detail", data)
}

func salesCanIssue(record sales.Document, view salesDocumentJSON) bool {
	if record.Status != sales.StatusDraft {
		return false
	}
	for _, action := range view.NextActions {
		if action.Action == "issue" {
			return true
		}
	}
	return false
}

func (s *Server) salesRelations(r *http.Request, current session, record sales.Document) ([]salesRelationView, error) {
	var result []salesRelationView
	seen := map[string]bool{}
	add := func(id string) error {
		if id == "" || seen[id] {
			return nil
		}
		related, err := s.sales.Get(r.Context(), current.actor, id)
		if err != nil {
			return err
		}
		seen[id] = true
		result = append(result, salesRelationView{ID: related.ID, Number: related.Number, Type: string(related.Type), Status: string(related.Status), WebURL: "/sales/" + related.ID})
		return nil
	}
	if err := add(record.SourceQuotationID); err != nil {
		return nil, err
	}
	if err := add(record.SourceInvoiceID); err != nil {
		return nil, err
	}
	relations, err := s.sales.Relations(r.Context(), current.actor, record.ID)
	if err != nil {
		return nil, err
	}
	for _, relation := range relations {
		relatedID := relation.TargetDocumentID
		if relatedID == record.ID {
			relatedID = relation.SourceDocumentID
		}
		if err := add(relatedID); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (s *Server) webSaleNew(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanPrepare() {
		http.Error(w, "A preparer or owner role is required to create sales documents.", http.StatusForbidden)
		return
	}
	documentType := sales.Type(r.URL.Query().Get("type"))
	if documentType != sales.TypeQuotation && documentType != sales.TypeInvoice {
		documentType = sales.TypeQuotation
	}
	input := salesDraftJSON{Type: string(documentType), DocumentDate: s.now().UTC().Format("2006-01-02"), WithholdingRate: "0.00", Lines: []lineJSON{{Number: 1}}}
	s.renderSalesEditor(w, r, http.StatusOK, current, input, salesDocumentJSON{}, nil, nil)
}

func (s *Server) webSaleCreate(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanPrepare() {
		http.Error(w, "A preparer or owner role is required to create sales documents.", http.StatusForbidden)
		return
	}
	input, err := s.formSalesDraft(r, current.actor)
	var draft sales.Draft
	if err == nil {
		draft, err = toSalesDraft(input)
	}
	if err == nil {
		var record sales.Document
		record, err = s.sales.Create(r.Context(), current.actor, draft, r.Form.Get("idempotency_key"))
		if err == nil {
			redirectWeb(w, r, "/sales/"+record.ID)
			return
		}
	}
	status := salesEditorStatus(err)
	if errors.Is(err, accounting.ErrConflict) || errors.Is(err, accounting.ErrIdempotencyConflict) {
		r.Form.Set("idempotency_key", mustToken())
		err = errors.New("the sales draft was not created because this idempotency key was already used for another request; your values are preserved for review with a new idempotency key")
	}
	s.renderSalesEditor(w, r, status, current, input, salesDocumentJSON{}, err, nil)
}

func (s *Server) webSaleEdit(w http.ResponseWriter, r *http.Request, current session, id string) {
	if !current.actor.CanPrepare() {
		http.Error(w, "A preparer or owner role is required to edit sales drafts.", http.StatusForbidden)
		return
	}
	record, err := s.sales.Get(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	view, err := s.fromSales(r.Context(), record, current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	if !record.Allows(sales.ActionUpdate) {
		s.render(w, http.StatusConflict, "error", basePage{Actor: current.actor, CSRF: current.csrf, Section: "sales", Error: fmt.Sprintf("Only quotation and invoice drafts can be edited. Current state is %s %s at version %d.", record.Type, record.Status, record.Version)})
		return
	}
	s.renderSalesEditor(w, r, http.StatusOK, current, salesInputFromView(view), view, nil, nil)
}

func (s *Server) webSaleUpdate(w http.ResponseWriter, r *http.Request, current session, id string) {
	if !current.actor.CanPrepare() {
		http.Error(w, "A preparer or owner role is required to edit sales drafts.", http.StatusForbidden)
		return
	}
	input, err := s.formSalesDraft(r, current.actor)
	input.Type = r.Form.Get("type")
	var draft sales.Draft
	if err == nil {
		draft, err = toSalesDraft(input)
	}
	version, versionErr := expectedVersion(r.Form.Get("version"))
	if err == nil && versionErr != nil {
		err = sales.NewValidationError(-1, "version", fmt.Errorf("%w: %v", sales.ErrInvalid, versionErr))
	}
	if err == nil {
		var record sales.Document
		record, err = s.sales.Update(r.Context(), current.actor, id, version, draft, r.Form.Get("idempotency_key"))
		if err == nil {
			redirectWeb(w, r, "/sales/"+record.ID)
			return
		}
	}
	if errors.Is(err, accounting.ErrNotFound) {
		s.webError(w, r, current, err)
		return
	}
	record := salesDocumentJSON{ID: id, Version: version, Status: string(sales.StatusDraft)}
	if errors.Is(err, sales.ErrStaleVersion) || errors.Is(err, sales.ErrInvalidTransition) || errors.Is(err, accounting.ErrConflict) || errors.Is(err, accounting.ErrIdempotencyConflict) {
		currentRecord, getErr := s.sales.Get(r.Context(), current.actor, id)
		if getErr != nil {
			s.webError(w, r, current, getErr)
			return
		}
		record, err = s.fromSales(r.Context(), currentRecord, current.actor)
		if err != nil {
			s.webError(w, r, current, err)
			return
		}
		message := fmt.Sprintf("the sales document changed before this save; current status is %s at version %d; submitted values were not saved", record.Status, record.Version)
		if currentRecord.Status == sales.StatusDraft {
			r.Form.Set("idempotency_key", mustToken())
			message += "; review them before saving with the current version and a new idempotency key"
		}
		s.renderSalesEditor(w, r, http.StatusConflict, current, input, record, errors.New(message), nil)
		return
	}
	s.renderSalesEditor(w, r, salesEditorStatus(err), current, input, record, err, nil)
}

func (s *Server) webSalePreview(w http.ResponseWriter, r *http.Request, current session) {
	record, err := s.salesEditorActionRecord(r, current)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	input, err := s.formSalesDraft(r, current.actor)
	var draft sales.Draft
	if err == nil {
		draft, err = toSalesDraft(input)
	}
	var totals *totalsJSON
	if err == nil {
		candidate := sales.Document{Status: sales.StatusDraft, Lines: draft.Lines, WithholdingRate: draft.WithholdingRate}
		calculated, calculateErr := candidate.Totals()
		if calculateErr == nil {
			value := fromTotals(calculated)
			totals = &value
		} else {
			err = calculateErr
		}
	}
	s.renderSalesEditor(w, r, http.StatusOK, current, input, record, err, totals)
}

func (s *Server) webSaleAddLine(w http.ResponseWriter, r *http.Request, current session) {
	s.renderSalesLineChange(w, r, current, false)
}

func (s *Server) webSaleRemoveLine(w http.ResponseWriter, r *http.Request, current session) {
	s.renderSalesLineChange(w, r, current, true)
}

func (s *Server) renderSalesLineChange(w http.ResponseWriter, r *http.Request, current session, remove bool) {
	record, err := s.salesEditorActionRecord(r, current)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	input, err := s.formSalesDraft(r, current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	if remove {
		index, parseErr := strconv.Atoi(r.URL.Query().Get("index"))
		if parseErr == nil && index >= 0 && index < len(input.Lines) {
			input.Lines = append(input.Lines[:index], input.Lines[index+1:]...)
			for i := range input.Lines {
				input.Lines[i].Number = i + 1
			}
		}
	} else {
		input.Lines = append(input.Lines, lineJSON{Number: nextPurchaseLineNumber(input.Lines)})
	}
	s.renderSalesEditor(w, r, http.StatusOK, current, input, record, nil, nil)
}

func (s *Server) webSaleCustomerSelect(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanPrepare() {
		http.Error(w, "A preparer or owner role is required to edit sales drafts.", http.StatusForbidden)
		return
	}
	record, err := s.salesEditorActionRecord(r, current)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	input, err := s.formSalesDraft(r, current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	contact, err := s.salesCustomerContact(r, current)
	if err == nil {
		input.Customer = customerJSON{CustomerID: contact.ID, LegalName: contact.LegalName, TaxID: contact.TaxID, Branch: contact.Branch, Address: contact.Address, Email: contact.Email, Phone: contact.Phone}
	}
	s.renderSalesEditor(w, r, http.StatusOK, current, input, record, err, nil)
}

func (s *Server) salesCustomerContact(r *http.Request, current session) (party.Contact, error) {
	if s.contacts == nil {
		return party.Contact{}, errors.New("contacts are not available")
	}
	contacts, err := s.contacts.List(r.Context(), current.actor)
	if err != nil {
		return party.Contact{}, err
	}
	id := r.Form.Get("contact_id")
	for _, contact := range contacts {
		if contact.ID == id && (contact.Role == party.ContactRoleCustomer || contact.Role == party.ContactRoleBoth) {
			return contact, nil
		}
	}
	return party.Contact{}, errors.New("choose a saved customer, or continue entering customer details manually")
}

func (s *Server) formSalesDraft(r *http.Request, actor party.Actor) (salesDraftJSON, error) {
	var categories []masterdata.Category
	var err error
	if s.categories != nil {
		categories, err = s.categories.List(r.Context(), actor)
		if err != nil {
			return salesDraftJSON{}, err
		}
	}
	return salesDraftJSON{Type: r.Form.Get("type"), Customer: customerJSON{CustomerID: r.Form.Get("customer_id"), LegalName: r.Form.Get("customer_name"), TaxID: r.Form.Get("customer_tax_id"), Branch: r.Form.Get("customer_branch"), Address: r.Form.Get("customer_address"), Email: r.Form.Get("customer_email"), Phone: r.Form.Get("customer_phone")},
		DocumentDate: r.Form.Get("document_date"), DueDate: r.Form.Get("due_date"), ProjectID: r.Form.Get("project_id"), Reference: r.Form.Get("reference"), Remarks: r.Form.Get("remarks"), InternalNotes: r.Form.Get("internal_notes"), WithholdingRate: r.Form.Get("withholding_rate"), Lines: formPurchaseLines(r, categories)}, nil
}

func salesInputFromView(record salesDocumentJSON) salesDraftJSON {
	return salesDraftJSON{Type: record.Type, Customer: record.Customer, DocumentDate: record.DocumentDate, DueDate: record.DueDate, ProjectID: record.ProjectID,
		Reference: record.Reference, Remarks: record.Remarks, InternalNotes: record.InternalNotes, WithholdingRate: blankPurchaseZero(record.WithholdingRate), Lines: append([]lineJSON(nil), record.Lines...)}
}

func (s *Server) salesEditorActionRecord(r *http.Request, current session) (salesDocumentJSON, error) {
	record := salesDocumentJSON{ID: r.Form.Get("id"), Version: versionForm(r), Status: string(sales.StatusDraft)}
	if record.ID == "" {
		return record, nil
	}
	persisted, err := s.sales.Get(r.Context(), current.actor, record.ID)
	if err != nil {
		return salesDocumentJSON{}, err
	}
	record.Status = string(persisted.Status)
	if persisted.Status != sales.StatusDraft {
		record.Version = persisted.Version
	}
	return record, nil
}

func (s *Server) renderSalesEditor(w http.ResponseWriter, r *http.Request, status int, current session, input salesDraftJSON, record salesDocumentJSON, validation error, totals *totalsJSON) {
	for len(input.Lines) < 1 {
		input.Lines = append(input.Lines, lineJSON{Number: 1})
	}
	if totals == nil && validation == nil {
		if draft, err := toSalesDraft(input); err == nil {
			candidate := sales.Document{Status: sales.StatusDraft, Lines: draft.Lines, WithholdingRate: draft.WithholdingRate}
			if calculated, err := candidate.Totals(); err == nil {
				value := fromTotals(calculated)
				totals = &value
			}
		}
	}
	masterData, err := s.editorMasterData(r.Context(), current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	for i := range input.Lines {
		categoryOptions(masterData.categories, &input.Lines[i])
	}
	message := ""
	if validation != nil {
		message = validation.Error()
		if status >= http.StatusInternalServerError {
			message = "The sales draft could not be saved. Try again."
		}
	}
	key := r.Form.Get("idempotency_key")
	if key == "" {
		key = mustToken()
	}
	data := salesEditorPage{
		basePage:            basePage{Actor: current.actor, CSRF: current.csrf, Section: "sales", Error: message, FieldErrors: salesEditorFieldErrors(validation)},
		SalesInput:          input,
		Sale:                record,
		CustomerContacts:    masterData.customers,
		SalesProjectOptions: projectOptions(masterData.salesProjects, input.ProjectID),
		EditorLines:         input.Lines,
		EditorLinePath:      "/sales",
		Key:                 key,
	}
	if totals != nil {
		data.Totals = *totals
	}
	templateName := "sales-editor"
	if isHTMX(r) && r.Method != http.MethodGet {
		status = http.StatusOK
		if r.Header.Get("HX-Target") == "sales-editor" || r.Header.Get("HX-Target") == "#sales-editor" {
			templateName = "sales-editor-form"
		}
	}
	s.render(w, status, templateName, data)
}

func salesEditorFieldErrors(err error) map[string]string {
	var validation *document.ValidationError
	if !errors.As(err, &validation) {
		return nil
	}
	field := validation.Field
	if validation.Line >= 0 && validation.Field != "payment_allocations" {
		field = fmt.Sprintf("line_%d_%s", validation.Line, validation.Field)
	}
	return map[string]string{field: err.Error()}
}

func salesEditorStatus(err error) int {
	switch {
	case err == nil:
		return http.StatusOK
	case errors.Is(err, sales.ErrPermission):
		return http.StatusForbidden
	case errors.Is(err, accounting.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, sales.ErrStaleVersion), errors.Is(err, sales.ErrInvalidTransition), errors.Is(err, accounting.ErrConflict), errors.Is(err, accounting.ErrIdempotencyConflict):
		return http.StatusConflict
	case errors.Is(err, sales.ErrInvalid):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}

func authorizeSalesAction(w http.ResponseWriter, actor party.Actor, action string) bool {
	if (action == "issue" || action == "convert") && !actor.CanPrepare() {
		http.Error(w, "A preparer or owner role is required for this sales action.", http.StatusForbidden)
		return false
	}
	if action != "issue" && action != "convert" && !actor.CanApprove() {
		http.Error(w, "An approver or owner role is required for this sales action.", http.StatusForbidden)
		return false
	}
	return true
}

func (s *Server) webSalesActionForm(w http.ResponseWriter, r *http.Request, current session, id, action string) {
	if !authorizeSalesAction(w, current.actor, action) {
		return
	}
	record, err := s.sales.Get(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	if !salesActionValid(record, action) {
		err = fmt.Errorf("%w: %s is not available for a %s in status %s at version %d", sales.ErrInvalidTransition, action, record.Type, record.Status, record.Version)
	}
	s.renderSalesAction(w, r, salesEditorStatus(err), current, record, action, salesActionForm{}, err)
}

func (s *Server) webSalesActionSubmit(w http.ResponseWriter, r *http.Request, current session, id, action string) {
	if !authorizeSalesAction(w, current.actor, action) {
		return
	}
	record, err := s.sales.Get(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	input := salesActionForm{Number: r.Form.Get("number"), Reason: r.Form.Get("reason")}
	version, err := expectedVersion(r.Form.Get("version"))
	if err != nil {
		err = sales.NewValidationError(-1, "version", fmt.Errorf("%w: %v", sales.ErrInvalid, err))
	}
	if err == nil && strings.TrimSpace(r.Form.Get("idempotency_key")) == "" {
		err = sales.NewValidationError(-1, "idempotency_key", fmt.Errorf("%w: an idempotency key is required", sales.ErrInvalid))
	}
	if err == nil {
		var transitioned sales.Document
		key := r.Form.Get("idempotency_key")
		switch action {
		case "issue":
			transitioned, err = s.sales.Issue(r.Context(), current.actor, id, version, input.Number, input.Reason, key)
		case "accept":
			transitioned, err = s.sales.Accept(r.Context(), current.actor, id, version, key)
		case "reject":
			transitioned, err = s.sales.Reject(r.Context(), current.actor, id, version, input.Reason, key)
		case "convert":
			transitioned, err = s.sales.Convert(r.Context(), current.actor, id, version, key)
		case "void":
			transitioned, err = s.sales.Void(r.Context(), current.actor, id, version, input.Reason, key)
		}
		if err == nil {
			redirectWeb(w, r, "/sales/"+transitioned.ID)
			return
		}
	}
	if errors.Is(err, accounting.ErrNotFound) {
		s.webError(w, r, current, err)
		return
	}
	actionErr := err
	record, err = s.sales.Get(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	err = actionErr
	status := salesEditorStatus(err)
	if errors.Is(err, sales.ErrStaleVersion) || errors.Is(err, sales.ErrInvalidTransition) || errors.Is(err, accounting.ErrConflict) || errors.Is(err, accounting.ErrIdempotencyConflict) {
		message := fmt.Sprintf("the sales action was not completed; current status is %s at version %d", record.Status, record.Version)
		if salesActionValid(record, action) {
			r.Form.Set("idempotency_key", mustToken())
			message += "; your entries are preserved with the current version and a new idempotency key"
		}
		err = errors.New(message)
	}
	s.renderSalesAction(w, r, status, current, record, action, input, err)
}

func salesActionValid(record sales.Document, action string) bool {
	return record.Allows(sales.Action(action))
}

func (s *Server) renderSalesAction(w http.ResponseWriter, r *http.Request, status int, current session, record sales.Document, action string, input salesActionForm, validation error) {
	view, err := s.fromSales(r.Context(), record, current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	message := ""
	if validation != nil {
		message = validation.Error()
		if status >= http.StatusInternalServerError {
			message = "The sales action could not be completed. Try again."
		}
	}
	key := r.Form.Get("idempotency_key")
	if key == "" {
		key = mustToken()
	}
	canAct := salesActionValid(record, action)
	if action == "issue" {
		canAct = salesCanIssue(record, view)
	}
	s.render(w, status, "sales-action", salesActionPage{
		basePage:         basePage{Actor: current.actor, CSRF: current.csrf, Section: "sales", Error: message, FieldErrors: salesEditorFieldErrors(validation)},
		Sale:             view,
		SalesAction:      action,
		SalesActionInput: input,
		SalesCanAct:      canAct,
		Key:              key,
	})
}
