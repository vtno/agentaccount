package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"agentaccount/accounting"
	"agentaccount/masterdata"
	"agentaccount/money"
	"agentaccount/party"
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
	input, err := s.formPurchaseDraft(r, current.actor)
	var draft purchase.Draft
	if err == nil {
		draft, err = toWebPurchaseDraft(input)
	}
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
		s.render(w, http.StatusConflict, "error", basePage{Actor: current.actor, CSRF: current.csrf, Section: "purchases",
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
	input, err := s.formPurchaseDraft(r, current.actor)
	var draft purchase.Draft
	if err == nil {
		draft, err = toWebPurchaseDraft(input)
	}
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
	if errors.Is(err, purchase.ErrStaleVersion) || errors.Is(err, purchase.ErrInvalidTransition) ||
		errors.Is(err, accounting.ErrConflict) || errors.Is(err, accounting.ErrIdempotencyConflict) {
		currentRecord, getErr := s.purchases.Get(r.Context(), current.actor, id)
		if getErr != nil {
			s.webError(w, r, current, getErr)
			return
		}
		view, viewErr := purchaseView(currentRecord, current.actor)
		if viewErr != nil {
			s.webError(w, r, current, viewErr)
			return
		}
		message := fmt.Sprintf("the purchase order changed before this save; current record status is %s at version %d; your submitted values are preserved and were not saved", view.Status, view.Version)
		if currentRecord.Status == purchase.StatusDraft {
			r.Form.Set("idempotency_key", mustToken())
			message += "; review them before saving again with the current version and a new idempotency key"
		} else {
			message += "; saving is disabled because the current record is no longer a draft"
		}
		s.renderPurchaseEditor(w, r, http.StatusConflict, current, input, view, errors.New(message), nil)
		return
	}
	record := purchaseOrderJSON{ID: id, Version: version, Status: string(purchase.StatusDraft)}
	s.renderPurchaseEditor(w, r, purchaseEditorStatus(err), current, input, record, err, nil)
}

func (s *Server) purchaseEditorActionRecord(r *http.Request, current session) (purchaseOrderJSON, error) {
	record := purchaseOrderJSON{ID: r.Form.Get("id"), Version: versionForm(r), Status: string(purchase.StatusDraft)}
	if record.ID == "" {
		return record, nil
	}
	persisted, err := s.purchases.Get(r.Context(), current.actor, record.ID)
	if err != nil {
		return purchaseOrderJSON{}, err
	}
	record.Status = string(persisted.Status)
	if persisted.Status != purchase.StatusDraft {
		record.Version = persisted.Version
	}
	return record, nil
}

func (s *Server) webPurchasePreview(w http.ResponseWriter, r *http.Request, current session) {
	record, err := s.purchaseEditorActionRecord(r, current)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	input, err := s.formPurchaseDraft(r, current.actor)
	var draft purchase.Draft
	if err == nil {
		draft, err = toWebPurchaseDraft(input)
	}
	var totals *totalsJSON
	if err == nil {
		totals, err = calculatePurchasePreview(draft)
	}
	s.renderPurchaseEditor(w, r, http.StatusOK, current, input, record, err, totals)
}

func (s *Server) webPurchaseAddLine(w http.ResponseWriter, r *http.Request, current session) {
	input, err := s.formPurchaseDraft(r, current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	input.Lines = append(input.Lines, lineJSON{Number: nextPurchaseLineNumber(input.Lines)})
	s.renderPurchaseLineChange(w, r, current, input)
}

func (s *Server) webPurchaseRemoveLine(w http.ResponseWriter, r *http.Request, current session) {
	input, err := s.formPurchaseDraft(r, current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	index, err := strconv.Atoi(r.URL.Query().Get("index"))
	if err == nil && index >= 0 && index < len(input.Lines) {
		input.Lines = append(input.Lines[:index], input.Lines[index+1:]...)
	}
	s.renderPurchaseLineChange(w, r, current, input)
}

func (s *Server) renderPurchaseLineChange(w http.ResponseWriter, r *http.Request, current session, input purchaseDraftJSON) {
	record, err := s.purchaseEditorActionRecord(r, current)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	s.renderPurchaseEditor(w, r, http.StatusOK, current, input, record, nil, nil)
}

type purchaseEditorPage struct {
	basePage
	PurchaseInput    purchaseDraftJSON
	Purchase         purchaseOrderJSON
	Totals           totalsJSON
	SupplierContacts []contactJSON
	ProjectOptions   []selectOption
	EditorLines      []lineJSON
	EditorLinePath   string
	Key              string
}

func (s *Server) renderPurchaseEditor(w http.ResponseWriter, r *http.Request, status int, current session, input purchaseDraftJSON, record purchaseOrderJSON, validation error, totals *totalsJSON) {
	for len(input.Lines) < 1 {
		input.Lines = append(input.Lines, lineJSON{Number: 1})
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
	masterData, err := s.editorMasterData(r.Context(), current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	for i := range input.Lines {
		categoryOptions(masterData.categories, &input.Lines[i])
	}
	data := purchaseEditorPage{
		basePage:         basePage{Actor: current.actor, CSRF: current.csrf, Section: "purchases", Error: message, FieldErrors: purchaseEditorFieldErrors(validation)},
		PurchaseInput:    input,
		Purchase:         record,
		SupplierContacts: masterData.contacts,
		ProjectOptions:   projectOptions(masterData.projects, input.Project),
		EditorLines:      input.Lines,
		EditorLinePath:   "/purchases",
		Key:              key,
	}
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

func nextPurchaseLineNumber(lines []lineJSON) int {
	next := 1
	for _, line := range lines {
		if line.Number >= next {
			next = line.Number + 1
		}
	}
	return next
}

func (s *Server) formPurchaseDraft(r *http.Request, actor party.Actor) (purchaseDraftJSON, error) {
	shared, err := s.formDraft(r, actor)
	if err != nil {
		return purchaseDraftJSON{}, err
	}
	var categories []masterdata.Category
	if s.categories != nil {
		categories, err = s.categories.List(r.Context(), actor)
		if err != nil {
			return purchaseDraftJSON{}, err
		}
	}
	return purchaseDraftJSON{
		Supplier: shared.Supplier, Buyer: r.Form.Get("buyer"), DocumentDate: r.Form.Get("document_date"), DueDate: r.Form.Get("due_date"),
		CreditDaysText: r.Form.Get("credit_days"), Project: r.Form.Get("project"), Reference: r.Form.Get("reference"), Remarks: r.Form.Get("remarks"),
		InternalNotes: r.Form.Get("internal_notes"), Warehouse: r.Form.Get("warehouse"), WithholdingRate: r.Form.Get("withholding_rate"), Lines: formPurchaseLines(r, categories),
	}, nil
}

func formPurchaseLines(r *http.Request, categories []masterdata.Category) []lineJSON {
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
	lines := make([]lineJSON, 0, len(ordered))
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
		number, err := strconv.Atoi(r.Form.Get(prefix + "number"))
		if err != nil {
			number = 0
		}
		categoryCode, categoryName := parseCategoryValue(category, categories)
		lines = append(lines, lineJSON{Number: number, Description: description, CategoryCode: categoryCode, CategoryName: categoryName,
			Quantity: quantity, Unit: unit, UnitPrice: unitPrice, Discount: r.Form.Get(prefix + "discount"),
			VATTreatment: r.Form.Get(prefix + "vat_treatment"), VATRate: r.Form.Get(prefix + "vat_rate")})
	}
	return lines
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
	creditDays := ""
	if record.CreditDays != 0 {
		creditDays = strconv.Itoa(record.CreditDays)
	}
	lines := append([]lineJSON(nil), record.Lines...)
	for i := range lines {
		lines[i].Quantity = blankPurchaseZero(lines[i].Quantity)
		lines[i].Discount = blankPurchaseZero(lines[i].Discount)
	}
	return purchaseDraftJSON{
		Supplier: record.Supplier, Buyer: record.Buyer, DocumentDate: record.DocumentDate, DueDate: record.DueDate,
		CreditDays: record.CreditDays, CreditDaysText: creditDays, Project: record.Project, Reference: record.Reference,
		Remarks: record.Remarks, InternalNotes: record.InternalNotes, Warehouse: record.Warehouse,
		WithholdingRate: blankPurchaseZero(record.WithholdingRate), Lines: lines,
	}
}

func blankPurchaseZero(value string) string {
	if strings.TrimSpace(value) == "" {
		return ""
	}
	number, err := money.ParseDecimal(value)
	if err == nil && number.Sign() == 0 {
		return ""
	}
	return value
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
