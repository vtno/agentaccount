package httpapi

import (
	"fmt"
	"net/http"
	"strings"

	"agentaccount/accounting"
	"agentaccount/party"
	"agentaccount/purchase"
)

type purchaseLineView struct {
	lineJSON
	Remaining string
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

func (s *Server) webPurchases(w http.ResponseWriter, r *http.Request, current session) {
	filter, err := parsePurchaseFilter(r)
	if err != nil {
		s.render(w, http.StatusBadRequest, "purchase-list", pageData{Actor: current.actor, CSRF: current.csrf, Section: "purchases",
			Error: err.Error(), PurchasePagination: accounting.PurchasePage{Page: 1, PageSize: 20},
			Query: r.URL.Query().Get("q"), Status: r.URL.Query().Get("status"), Party: r.URL.Query().Get("party"),
			Project: r.URL.Query().Get("project"), From: r.URL.Query().Get("from"), To: r.URL.Query().Get("to"), Sort: r.URL.Query().Get("sort")})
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
	data := pageData{Actor: current.actor, CSRF: current.csrf, Section: "purchases", Purchases: result,
		PurchaseTotals: fromPurchaseTotals(page.Totals), PurchasePagination: page,
		Query: filter.Query, Status: r.URL.Query().Get("status"), Party: filter.Party, Project: filter.Project,
		From: r.URL.Query().Get("from"), To: r.URL.Query().Get("to"), Sort: filter.Sort}
	if page.Page > 1 {
		data.PrevURL = pageURL(r, page.Page-1)
	}
	if page.Page < page.TotalPages {
		data.NextURL = pageURL(r, page.Page+1)
	}
	s.render(w, http.StatusOK, "purchase-list", data)
}

func (s *Server) webPurchase(w http.ResponseWriter, r *http.Request, current session, remainder string) {
	id := strings.Trim(remainder, "/")
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(w, r)
		return
	}
	record, err := s.purchases.Get(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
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
	s.render(w, http.StatusOK, "purchase-detail", pageData{Actor: current.actor, CSRF: current.csrf, Section: "purchases",
		Purchase: view, PurchaseLines: lines, PurchaseAudit: fromPurchaseAudit(events)})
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
		lines[i] = purchaseLineView{lineJSON: view.Lines[i], Remaining: quantity.String()}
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
