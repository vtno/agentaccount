package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"agentaccount/accounting"
	"agentaccount/purchase"
)

func (s *Server) webPurchaseNew(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanPrepare() {
		http.Error(w, "A preparer role is required to create purchase orders.", http.StatusForbidden)
		return
	}
	input := purchaseDraftJSON{Lines: []lineJSON{{Number: 1}}}
	s.renderPurchaseEditor(w, r, http.StatusOK, current, input, purchaseOrderJSON{}, nil, nil)
}

func (s *Server) webPurchaseCreate(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanPrepare() {
		http.Error(w, "A preparer role is required to create purchase orders.", http.StatusForbidden)
		return
	}
	input := formPurchaseDraft(r)
	draft, err := toWebPurchaseDraft(input)
	if err == nil {
		var record purchase.Order
		record, err = s.purchases.Create(r.Context(), current.actor, draft, r.Form.Get("idempotency_key"))
		if err == nil {
			redirectWeb(w, r, "/purchases/"+record.ID)
			return
		}
	}
	s.renderPurchaseEditor(w, r, purchaseEditorStatus(err), current, input, purchaseOrderJSON{}, err, nil)
}

func (s *Server) webPurchaseEdit(w http.ResponseWriter, r *http.Request, current session, id string) {
	if !current.actor.CanPrepare() {
		http.Error(w, "A preparer role is required to edit purchase orders.", http.StatusForbidden)
		return
	}
	record, err := s.purchases.Get(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	if record.Status != purchase.StatusDraft {
		s.render(w, http.StatusConflict, "error", pageData{Actor: current.actor, CSRF: current.csrf, Section: "purchases",
			Error: fmt.Sprintf("Only draft purchase orders can be edited. Current state is %s at version %d.", record.Status, record.Version)})
		return
	}
	view, err := purchaseView(record, current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	s.renderPurchaseEditor(w, r, http.StatusOK, current, purchaseInputFromView(view), view, nil, nil)
}

func (s *Server) webPurchaseUpdate(w http.ResponseWriter, r *http.Request, current session, id string) {
	if !current.actor.CanPrepare() {
		http.Error(w, "A preparer role is required to edit purchase orders.", http.StatusForbidden)
		return
	}
	input := formPurchaseDraft(r)
	draft, err := toWebPurchaseDraft(input)
	version, versionErr := expectedVersion(r.Form.Get("version"))
	if err == nil && versionErr != nil {
		err = purchase.NewValidationError(-1, "version", fmt.Errorf("%w: %v", purchase.ErrInvalid, versionErr))
	}
	if err == nil {
		var record purchase.Order
		record, err = s.purchases.Update(r.Context(), current.actor, id, version, draft, r.Form.Get("idempotency_key"))
		if err == nil {
			redirectWeb(w, r, "/purchases/"+record.ID)
			return
		}
	}
	if errors.Is(err, accounting.ErrNotFound) {
		s.webError(w, r, current, err)
		return
	}
	if errors.Is(err, purchase.ErrStaleVersion) || errors.Is(err, accounting.ErrConflict) {
		currentRecord, getErr := s.purchases.Get(r.Context(), current.actor, id)
		if getErr != nil {
			s.webError(w, r, current, getErr)
			return
		}
		if currentRecord.Status != purchase.StatusDraft {
			s.render(w, http.StatusConflict, "error", pageData{Actor: current.actor, CSRF: current.csrf, Section: "purchases",
				Error: fmt.Sprintf("The purchase order changed before this save. Current state is %s at version %d; no submitted values were saved.", currentRecord.Status, currentRecord.Version)})
			return
		}
		view, viewErr := purchaseView(currentRecord, current.actor)
		if viewErr != nil {
			s.webError(w, r, current, viewErr)
			return
		}
		staleErr := fmt.Errorf("the purchase order changed before this save; current draft version %d is shown and no submitted values were saved", view.Version)
		s.renderPurchaseEditor(w, r, http.StatusConflict, current, purchaseInputFromView(view), view, staleErr, nil)
		return
	}
	if errors.Is(err, purchase.ErrInvalidTransition) {
		s.render(w, http.StatusConflict, "error", pageData{Actor: current.actor, CSRF: current.csrf, Section: "purchases", Error: "Only draft purchase orders can be edited."})
		return
	}
	record := purchaseOrderJSON{ID: id, Version: version, Status: string(purchase.StatusDraft)}
	s.renderPurchaseEditor(w, r, purchaseEditorStatus(err), current, input, record, err, nil)
}

func (s *Server) webPurchasePreview(w http.ResponseWriter, r *http.Request, current session) {
	input := formPurchaseDraft(r)
	draft, err := toWebPurchaseDraft(input)
	var totals *totalsJSON
	if err == nil {
		totals, err = calculatePurchasePreview(draft)
	}
	record := purchaseOrderJSON{ID: r.Form.Get("id"), Version: versionForm(r), Status: string(purchase.StatusDraft)}
	s.renderPurchaseEditor(w, r, http.StatusOK, current, input, record, err, totals)
}

func (s *Server) webPurchaseAddLine(w http.ResponseWriter, r *http.Request, current session) {
	input := formPurchaseDraft(r)
	input.Lines = append(input.Lines, lineJSON{Number: len(input.Lines) + 1})
	s.renderPurchaseLineChange(w, r, current, input)
}

func (s *Server) webPurchaseRemoveLine(w http.ResponseWriter, r *http.Request, current session) {
	input := formPurchaseDraft(r)
	index, err := strconv.Atoi(r.URL.Query().Get("index"))
	if err == nil && index >= 0 && index < len(input.Lines) {
		input.Lines = append(input.Lines[:index], input.Lines[index+1:]...)
	}
	s.renderPurchaseLineChange(w, r, current, input)
}

func (s *Server) renderPurchaseLineChange(w http.ResponseWriter, r *http.Request, current session, input purchaseDraftJSON) {
	for i := range input.Lines {
		input.Lines[i].Number = i + 1
	}
	if isHTMX(r) {
		s.render(w, http.StatusOK, "purchase-lines", pageData{Actor: current.actor, CSRF: current.csrf, Section: "purchases", PurchaseInput: input})
		return
	}
	record := purchaseOrderJSON{ID: r.Form.Get("id"), Version: versionForm(r), Status: string(purchase.StatusDraft)}
	s.renderPurchaseEditor(w, r, http.StatusOK, current, input, record, nil, nil)
}

func (s *Server) renderPurchaseEditor(w http.ResponseWriter, r *http.Request, status int, current session, input purchaseDraftJSON, record purchaseOrderJSON, validation error, totals *totalsJSON) {
	for len(input.Lines) < 1 {
		input.Lines = append(input.Lines, lineJSON{Number: 1})
	}
	for i := range input.Lines {
		input.Lines[i].Number = i + 1
	}
	if totals == nil && validation == nil {
		if draft, err := toWebPurchaseDraft(input); err == nil {
			totals, _ = calculatePurchasePreview(draft)
		}
	}
	message := ""
	if validation != nil {
		message = validation.Error()
		if status >= http.StatusInternalServerError {
			message = "The purchase order could not be saved. Try again."
		}
	}
	key := r.Form.Get("idempotency_key")
	if key == "" {
		key = mustToken()
	}
	data := pageData{Actor: current.actor, CSRF: current.csrf, Section: "purchases", PurchaseInput: input, Purchase: record,
		Version: record.Version, Error: message, Key: key, FieldErrors: purchaseEditorFieldErrors(validation)}
	if totals != nil {
		data.Totals = *totals
	}
	templateName := "purchase-editor"
	if isHTMX(r) && r.Method != http.MethodGet {
		status = http.StatusOK
		if r.Header.Get("HX-Target") == "purchase-editor" || r.Header.Get("HX-Target") == "#purchase-editor" {
			templateName = "purchase-editor-form"
		}
	}
	s.render(w, status, templateName, data)
}

func formPurchaseDraft(r *http.Request) purchaseDraftJSON {
	shared := formDraft(r)
	return purchaseDraftJSON{
		Supplier: shared.Supplier, Buyer: r.Form.Get("buyer"), DocumentDate: r.Form.Get("document_date"), DueDate: r.Form.Get("due_date"),
		CreditDaysText: r.Form.Get("credit_days"), Project: r.Form.Get("project"), Reference: r.Form.Get("reference"), Remarks: r.Form.Get("remarks"),
		InternalNotes: r.Form.Get("internal_notes"), Warehouse: r.Form.Get("warehouse"), WithholdingRate: r.Form.Get("withholding_rate"), Lines: shared.Lines,
	}
}

func toWebPurchaseDraft(input purchaseDraftJSON) (purchase.Draft, error) {
	if strings.TrimSpace(input.CreditDaysText) != "" {
		creditDays, err := strconv.Atoi(input.CreditDaysText)
		if err != nil {
			return purchase.Draft{}, purchase.NewValidationError(-1, "credit_days", fmt.Errorf("%w: credit days must be a whole number", purchase.ErrInvalid))
		}
		input.CreditDays = creditDays
	}
	return toPurchaseDraft(input)
}

func purchaseInputFromView(record purchaseOrderJSON) purchaseDraftJSON {
	return purchaseDraftJSON{
		Supplier: record.Supplier, Buyer: record.Buyer, DocumentDate: record.DocumentDate, DueDate: record.DueDate,
		CreditDays: record.CreditDays, CreditDaysText: strconv.Itoa(record.CreditDays), Project: record.Project, Reference: record.Reference,
		Remarks: record.Remarks, InternalNotes: record.InternalNotes, Warehouse: record.Warehouse,
		WithholdingRate: record.WithholdingRate, Lines: record.Lines,
	}
}

func calculatePurchasePreview(draft purchase.Draft) (*totalsJSON, error) {
	candidate := purchase.Order{Status: purchase.StatusDraft, Lines: draft.Lines, WithholdingRate: draft.WithholdingRate}
	calculated, err := candidate.Totals()
	if err != nil {
		return nil, err
	}
	value := fromTotals(calculated)
	return &value, nil
}

func purchaseEditorFieldErrors(err error) map[string]string {
	var validation *purchase.ValidationError
	if !errors.As(err, &validation) {
		return nil
	}
	field := validation.Field
	if validation.Line >= 0 {
		field = fmt.Sprintf("line_%d_%s", validation.Line, validation.Field)
	}
	return map[string]string{field: err.Error()}
}

func purchaseEditorStatus(err error) int {
	switch {
	case err == nil:
		return http.StatusOK
	case errors.Is(err, purchase.ErrPermission):
		return http.StatusForbidden
	case errors.Is(err, accounting.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, purchase.ErrStaleVersion), errors.Is(err, purchase.ErrInvalidTransition),
		errors.Is(err, accounting.ErrConflict), errors.Is(err, accounting.ErrIdempotencyConflict):
		return http.StatusConflict
	case errors.Is(err, purchase.ErrInvalid):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}
