package httpapi

import (
	"fmt"
	"net/http"
	"strings"

	"agentaccount/accounting"
	"agentaccount/party"
	"agentaccount/purchase"
)

type purchaseExpenseView struct {
	ID                     string
	SupplierDocumentNumber string
	DocumentDate           string
	Status                 string
	Gross                  string
}

type purchaseLineView struct {
	lineJSON
	Index     int
	Received  string
	Remaining string
}

type purchaseActiveFilterView struct {
	Name      string
	Label     string
	RemoveURL string
}

type purchaseAuditStateView struct {
	Status         string
	Version        uint64
	DocumentNumber string
	SupplierName   string
	Gross          string
}

type purchaseAuditView struct {
	ID          string
	Action      string
	ActorUserID string
	AgentID     string
	Reason      string
	Before      purchaseAuditStateView
	After       purchaseAuditStateView
	OccurredAt  string
}

type purchaseListPage struct {
	basePage
	Purchases             []purchaseOrderJSON
	PurchaseTotals        purchaseTotalsJSON
	PurchasePagination    accounting.PurchasePage
	PurchaseActiveFilters []purchaseActiveFilterView
	Query                 string
	Status                string
	Party                 string
	Project               string
	From                  string
	To                    string
	Sort                  string
	SortLabel             string
	PrevURL               string
	NextURL               string
}

type purchaseDetailPage struct {
	basePage
	Purchase           purchaseOrderJSON
	PurchaseCanIssue   bool
	PurchaseCanReceive bool
	PurchaseLines      []purchaseLineView
	PurchaseExpenses   []purchaseExpenseView
	PurchaseAudit      []purchaseAuditView
}

func (s *Server) purchaseWebRoutes(r *webRouter) {
	if s.purchases == nil {
		return
	}
	r.Group("/purchases", func(r *webRouter) {
		r.Get("", s.webPurchases).
			Get("/new", s.webPurchaseNew).
			Post("", s.webPurchaseCreate).
			Post("/preview", s.webPurchasePreview).
			Post("/supplier/select", s.webPurchaseSupplierSelect).
			Post("/lines/add", s.webPurchaseAddLine).
			Post("/lines/remove", s.webPurchaseRemoveLine).
			Get("/{id}", s.webPurchaseDetail).
			Post("/{id}", func(w http.ResponseWriter, req *http.Request, _ session) {
				http.NotFound(w, req)
			}).
			Get("/{id}/edit", func(w http.ResponseWriter, req *http.Request, current session) {
				s.webPurchaseEdit(w, req, current, req.PathValue("id"))
			}).
			Post("/{id}/edit", func(w http.ResponseWriter, req *http.Request, current session) {
				s.webPurchaseUpdate(w, req, current, req.PathValue("id"))
			}).
			Get("/{id}/issue", func(w http.ResponseWriter, req *http.Request, current session) {
				s.webPurchaseIssueForm(w, req, current, req.PathValue("id"))
			}).
			Post("/{id}/issue", func(w http.ResponseWriter, req *http.Request, current session) {
				s.webPurchaseIssueSubmit(w, req, current, req.PathValue("id"))
			}).
			Get("/{id}/receive", func(w http.ResponseWriter, req *http.Request, current session) {
				s.webPurchaseReceiveForm(w, req, current, req.PathValue("id"))
			}).
			Post("/{id}/receive", func(w http.ResponseWriter, req *http.Request, current session) {
				s.webPurchaseReceiveSubmit(w, req, current, req.PathValue("id"))
			})
		for _, action := range []string{"close", "void"} {
			r.Get("/{id}/"+action, func(w http.ResponseWriter, req *http.Request, current session) {
				s.webPurchaseTransitionForm(w, req, current, req.PathValue("id"), action)
			}).Post("/{id}/"+action, func(w http.ResponseWriter, req *http.Request, current session) {
				s.webPurchaseTransitionSubmit(w, req, current, req.PathValue("id"), action)
			})
		}
		if s.purchasePDFs != nil {
			r.Get("/{id}/pdf", func(w http.ResponseWriter, req *http.Request, current session) {
				s.webPurchasePDF(w, req, current, req.PathValue("id"))
			})
		}
	})
}

func (s *Server) webPurchases(w http.ResponseWriter, r *http.Request, current session) {
	filter, err := parsePurchaseFilter(r)
	if err != nil {
		s.render(w, http.StatusBadRequest, "purchase-list", purchaseListPage{
			basePage:           basePage{Actor: current.actor, CSRF: current.csrf, Section: "purchases", Error: err.Error()},
			PurchasePagination: accounting.PurchasePage{Page: 1, PageSize: 20},
			Query:              r.URL.Query().Get("q"),
			Status:             r.URL.Query().Get("status"),
			Party:              r.URL.Query().Get("party"),
			Project:            r.URL.Query().Get("project"),
			From:               r.URL.Query().Get("from"),
			To:                 r.URL.Query().Get("to"),
			Sort:               r.URL.Query().Get("sort"),
		})
		return
	}
	page, err := s.purchases.List(r.Context(), current.actor, filter)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	result := make([]purchaseOrderJSON, len(page.Orders))
	for i, record := range page.Orders {
		result[i], err = purchaseView(record, current.actor)
		if err != nil {
			s.webError(w, r, current, err)
			return
		}
	}
	data := purchaseListPage{
		basePage:              basePage{Actor: current.actor, CSRF: current.csrf, Section: "purchases"},
		Purchases:             result,
		PurchaseTotals:        fromPurchaseTotals(page.Totals),
		PurchasePagination:    page,
		PurchaseActiveFilters: purchaseActiveFilters(r, filter),
		SortLabel:             purchaseSortLabel(filter.Sort),
		Query:                 filter.Query,
		Status:                r.URL.Query().Get("status"),
		Party:                 filter.Party,
		Project:               filter.Project,
		From:                  r.URL.Query().Get("from"),
		To:                    r.URL.Query().Get("to"),
		Sort:                  filter.Sort,
	}
	if page.Page > 1 {
		data.PrevURL = pageURL(r, page.Page-1)
	}
	if page.Page < page.TotalPages {
		data.NextURL = pageURL(r, page.Page+1)
	}
	s.render(w, http.StatusOK, "purchase-list", data)
}

func purchaseActiveFilters(r *http.Request, filter accounting.PurchaseFilter) []purchaseActiveFilterView {
	status := ""
	if filter.Status != nil {
		status = string(*filter.Status)
		status = strings.ToUpper(status[:1]) + status[1:]
	}
	pageSize := ""
	if filter.PageSize != 20 {
		pageSize = fmt.Sprintf("%d", filter.PageSize)
	}
	values := r.URL.Query()
	active := []struct {
		name  string
		label string
		value string
	}{
		{name: "q", label: "Search", value: filter.Query},
		{name: "status", label: "Status", value: status},
		{name: "party", label: "Supplier", value: filter.Party},
		{name: "project", label: "Project", value: filter.Project},
		{name: "from", label: "From", value: values.Get("from")},
		{name: "to", label: "To", value: values.Get("to")},
		{name: "page_size", label: "Rows per page", value: pageSize},
	}
	result := make([]purchaseActiveFilterView, 0, len(active))
	for _, item := range active {
		if item.value == "" {
			continue
		}
		result = append(result, purchaseActiveFilterView{
			Name: item.name, Label: item.label + ": " + item.value, RemoveURL: withoutQuery(r, item.name),
		})
	}
	return result
}

func purchaseSortLabel(value string) string {
	label := "Newest"
	switch value {
	case "document_date_asc":
		label = "Oldest"
	case "supplier_asc":
		label = "Supplier A–Z"
	case "gross_asc":
		label = "Gross low to high"
	case "gross_desc":
		label = "Gross high to low"
	}
	return "Sort: " + label
}

func (s *Server) webPurchaseDetail(w http.ResponseWriter, r *http.Request, current session) {
	id := r.PathValue("id")
	record, err := s.purchases.Get(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	bills, err := s.expenses.ForPurchase(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	billViews := make([]purchaseExpenseView, len(bills))
	for i, bill := range bills {
		billViews[i] = purchaseExpenseView{ID: bill.ID, SupplierDocumentNumber: bill.SupplierDocumentNumber,
			DocumentDate: localDate(bill.DocumentDate), Status: string(bill.Status), Gross: bill.Gross.String()}
	}
	events, err := s.purchases.Audit(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	view, lines, err := purchaseDetailView(record, current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	s.render(w, http.StatusOK, "purchase-detail", purchaseDetailPage{
		basePage:           basePage{Actor: current.actor, CSRF: current.csrf, Section: "purchases"},
		Purchase:           view,
		PurchaseCanIssue:   record.CanIssue(),
		PurchaseCanReceive: record.CanReceive(),
		PurchaseLines:      lines,
		PurchaseExpenses:   billViews,
		PurchaseAudit:      fromPurchaseAudit(events),
	})
}

func purchaseView(record purchase.Order, actor party.Actor) (purchaseOrderJSON, error) {
	if _, err := record.Totals(); err != nil {
		return purchaseOrderJSON{}, err
	}
	if _, err := record.LineTotals(); err != nil {
		return purchaseOrderJSON{}, err
	}
	return fromPurchase(record, actor), nil
}

func purchaseDetailView(record purchase.Order, actor party.Actor) (purchaseOrderJSON, []purchaseLineView, error) {
	view, err := purchaseView(record, actor)
	if err != nil {
		return purchaseOrderJSON{}, nil, err
	}
	remaining, err := record.RemainingQuantities()
	if err != nil {
		return purchaseOrderJSON{}, nil, err
	}
	lines := make([]purchaseLineView, len(record.Lines))
	for i, line := range record.Lines {
		quantity, ok := remaining[line.Number]
		if !ok {
			return purchaseOrderJSON{}, nil, fmt.Errorf("remaining quantity missing for purchase line %d", line.Number)
		}
		received, err := line.Quantity.Sub(quantity)
		if err != nil {
			return purchaseOrderJSON{}, nil, err
		}
		lines[i] = purchaseLineView{lineJSON: view.Lines[i], Index: i, Received: received.String(), Remaining: quantity.String()}
	}
	return view, lines, nil
}

func fromPurchaseAudit(events []accounting.AuditEvent) []purchaseAuditView {
	result := make([]purchaseAuditView, len(events))
	for i, event := range events {
		result[i] = purchaseAuditView{
			ID: event.ID, Action: event.Action, ActorUserID: event.ActorUserID, AgentID: event.AgentID,
			Reason: event.Reason, Before: purchaseAuditState(event.Before), After: purchaseAuditState(event.After), OccurredAt: timestamp(event.OccurredAt),
		}
	}
	return result
}

func purchaseAuditState(state accounting.MaterialState) purchaseAuditStateView {
	return purchaseAuditStateView{Status: string(state.Status), Version: state.Version, DocumentNumber: state.DocumentNumber,
		SupplierName: state.Supplier.LegalName, Gross: state.Totals.Gross}
}
