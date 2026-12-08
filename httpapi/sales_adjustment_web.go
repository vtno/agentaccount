package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"agentaccount/accounting"
	"agentaccount/masterdata"
	"agentaccount/party"
	"agentaccount/sales"
)

type adjustmentLineForm struct {
	SourceLineNumber string
	Line             lineJSON
	SourceOptions    []selectOption
}

type adjustmentForm struct {
	SourceDocumentID string
	DocumentDate     string
	TaxDate          string
	Reference        string
	Remarks          string
	InternalNotes    string
	Reason           string
	Lines            []adjustmentLineForm
}

func adjustmentCollection(documentType sales.Type) string {
	if documentType == sales.TypeDebitNote {
		return "/debit-notes"
	}
	return "/credit-notes"
}

func adjustmentTypeForPath(path string) sales.Type {
	if strings.HasPrefix(path, "/debit-notes") {
		return sales.TypeDebitNote
	}
	return sales.TypeCreditNote
}

func (s *Server) webAdjustmentNew(w http.ResponseWriter, r *http.Request, current session, documentType sales.Type) {
	if !current.actor.CanPrepare() {
		adjustmentPermissionError(w)
		return
	}
	input := adjustmentForm{SourceDocumentID: strings.TrimSpace(r.URL.Query().Get("source_id")), DocumentDate: s.now().UTC().Format("2006-01-02")}
	if input.SourceDocumentID != "" {
		source, err := s.adjustmentSourceView(r, current, input.SourceDocumentID)
		if err == nil {
			input.Lines = defaultAdjustmentLines(source)
		} else {
			s.renderAdjustmentEditor(w, r, salesEditorStatus(err), current, documentType, input, err, nil)
			return
		}
	}
	s.renderAdjustmentEditor(w, r, http.StatusOK, current, documentType, input, nil, nil)
}

func (s *Server) webAdjustmentSource(w http.ResponseWriter, r *http.Request, current session, documentType sales.Type) {
	if !current.actor.CanPrepare() {
		adjustmentPermissionError(w)
		return
	}
	input, err := s.formAdjustment(r, current.actor)
	if err == nil && len(input.Lines) == 0 && input.SourceDocumentID != "" {
		var source salesDocumentJSON
		source, err = s.adjustmentSourceView(r, current, input.SourceDocumentID)
		if err == nil {
			input.Lines = defaultAdjustmentLines(source)
		}
	}
	s.renderAdjustmentEditor(w, r, salesEditorStatus(err), current, documentType, input, err, nil)
}

func (s *Server) webAdjustmentCreate(w http.ResponseWriter, r *http.Request, current session, documentType sales.Type) {
	if !current.actor.CanPrepare() {
		adjustmentPermissionError(w)
		return
	}
	input, err := s.formAdjustment(r, current.actor)
	var record sales.Document
	if err == nil {
		var draft sales.AdjustmentDraft
		draft, err = browserAdjustmentDraft(documentType, input)
		if err == nil {
			if strings.TrimSpace(r.Form.Get("idempotency_key")) == "" {
				err = sales.NewValidationError(-1, "idempotency_key", fmt.Errorf("%w: an idempotency key is required", sales.ErrInvalid))
			} else {
				record, err = s.sales.CreateAdjustment(r.Context(), current.actor, draft, r.Form.Get("idempotency_key"))
			}
		}
	}
	if err == nil {
		redirectWeb(w, r, "/sales/"+record.ID)
		return
	}
	status := salesEditorStatus(err)
	if errors.Is(err, accounting.ErrConflict) || errors.Is(err, accounting.ErrIdempotencyConflict) {
		r.Form.Set("idempotency_key", mustToken())
		err = errors.New("the adjustment draft was not created because this idempotency key was already used for another request; your values are preserved for review with a new idempotency key")
	}
	s.renderAdjustmentEditor(w, r, status, current, documentType, input, err, nil)
}

func (s *Server) webAdjustmentPreview(w http.ResponseWriter, r *http.Request, current session, documentType sales.Type) {
	if !current.actor.CanPrepare() {
		adjustmentPermissionError(w)
		return
	}
	input, err := s.formAdjustment(r, current.actor)
	var preview *salesDocumentJSON
	if err == nil {
		var draft sales.AdjustmentDraft
		draft, err = browserAdjustmentDraft(documentType, input)
		if err == nil {
			var source sales.Document
			source, err = s.sales.Get(r.Context(), current.actor, input.SourceDocumentID)
			if err == nil {
				var candidate sales.Document
				candidate, err = sales.NewAdjustment("browser-preview", current.actor, draft, source, s.now())
				if err == nil {
					var view salesDocumentJSON
					view, err = s.fromSales(r.Context(), candidate, current.actor)
					if err == nil {
						preview = &view
					}
				}
			}
		}
	}
	s.renderAdjustmentEditor(w, r, salesEditorStatus(err), current, documentType, input, err, preview)
}

func (s *Server) webAdjustmentLineChange(w http.ResponseWriter, r *http.Request, current session, documentType sales.Type, remove bool) {
	if !current.actor.CanPrepare() {
		adjustmentPermissionError(w)
		return
	}
	input, err := s.formAdjustment(r, current.actor)
	if err != nil {
		s.renderAdjustmentEditor(w, r, salesEditorStatus(err), current, documentType, input, err, nil)
		return
	}
	if remove {
		index, parseErr := strconv.Atoi(r.URL.Query().Get("index"))
		if parseErr == nil && index >= 0 && index < len(input.Lines) {
			input.Lines = append(input.Lines[:index], input.Lines[index+1:]...)
		}
	} else {
		sourceLineNumber := "1"
		if documentType == sales.TypeDebitNote {
			sourceLineNumber = "0"
		}
		input.Lines = append(input.Lines, adjustmentLineForm{SourceLineNumber: sourceLineNumber})
	}
	for i := range input.Lines {
		input.Lines[i].Line.Number = i + 1
	}
	s.renderAdjustmentEditor(w, r, http.StatusOK, current, documentType, input, nil, nil)
}

func adjustmentPermissionError(w http.ResponseWriter) {
	http.Error(w, "A preparer or owner role is required to create sales adjustments.", http.StatusForbidden)
}

func defaultAdjustmentLines(source salesDocumentJSON) []adjustmentLineForm {
	if len(source.Lines) == 0 {
		return nil
	}
	line := source.Lines[0]
	line.Number = 1
	return []adjustmentLineForm{{SourceLineNumber: strconv.Itoa(source.Lines[0].Number), Line: line}}
}

func (s *Server) adjustmentSourceView(r *http.Request, current session, id string) (salesDocumentJSON, error) {
	record, err := s.sales.Get(r.Context(), current.actor, id)
	if err != nil {
		return salesDocumentJSON{}, err
	}
	if err := sales.ValidateAdjustmentSource(current.actor, id, record); err != nil {
		return salesDocumentJSON{}, err
	}
	return s.fromSales(r.Context(), record, current.actor)
}

func (s *Server) formAdjustment(r *http.Request, actor party.Actor) (adjustmentForm, error) {
	var categories []masterdata.Category
	var err error
	if s.categories != nil {
		categories, err = s.categories.List(r.Context(), actor)
		if err != nil {
			return adjustmentForm{}, err
		}
	}
	lines := formPurchaseLines(r, categories)
	sourceNumbers := make(map[int]string)
	for name := range r.Form {
		if !strings.HasPrefix(name, "line_") || !strings.HasSuffix(name, "_source_line_number") {
			continue
		}
		index := strings.TrimSuffix(strings.TrimPrefix(name, "line_"), "_source_line_number")
		number, parseErr := strconv.Atoi(r.Form.Get("line_" + index + "_number"))
		if parseErr == nil {
			sourceNumbers[number] = r.Form.Get(name)
		}
	}
	result := adjustmentForm{
		SourceDocumentID: strings.TrimSpace(r.Form.Get("source_document_id")), DocumentDate: r.Form.Get("document_date"), TaxDate: r.Form.Get("tax_date"),
		Reference: r.Form.Get("reference"), Remarks: r.Form.Get("remarks"), InternalNotes: r.Form.Get("internal_notes"), Reason: r.Form.Get("reason"),
		Lines: make([]adjustmentLineForm, len(lines)),
	}
	for i, line := range lines {
		result.Lines[i] = adjustmentLineForm{SourceLineNumber: sourceNumbers[line.Number], Line: line}
	}
	return result, nil
}

func browserAdjustmentDraft(documentType sales.Type, input adjustmentForm) (sales.AdjustmentDraft, error) {
	if input.SourceDocumentID == "" {
		return sales.AdjustmentDraft{}, sales.NewValidationError(-1, "source_document_id", fmt.Errorf("%w: source document is required", sales.ErrInvalid))
	}
	encoded := adjustmentDraftJSON{
		SourceDocumentID: input.SourceDocumentID, DocumentDate: input.DocumentDate, TaxDate: input.TaxDate,
		Reference: input.Reference, Remarks: input.Remarks, InternalNotes: input.InternalNotes, Reason: input.Reason,
		Lines: make([]adjustmentLineInputJSON, len(input.Lines)),
	}
	for i, line := range input.Lines {
		sourceLineNumber := 0
		if strings.TrimSpace(line.SourceLineNumber) != "" {
			parsed, err := strconv.Atoi(line.SourceLineNumber)
			if err != nil || parsed < 0 {
				return sales.AdjustmentDraft{}, sales.NewValidationError(i, "source_line_number", fmt.Errorf("%w: must be a non-negative integer", sales.ErrInvalid))
			}
			sourceLineNumber = parsed
		}
		encoded.Lines[i] = adjustmentLineInputJSON{
			SourceLineNumber: sourceLineNumber, Number: line.Line.Number, Description: line.Line.Description,
			CategoryCode: line.Line.CategoryCode, CategoryName: line.Line.CategoryName, Quantity: line.Line.Quantity,
			Unit: line.Line.Unit, UnitPrice: line.Line.UnitPrice, Discount: line.Line.Discount,
			VATTreatment: line.Line.VATTreatment, VATRate: line.Line.VATRate,
		}
	}
	return toAdjustmentDraft(documentType, encoded)
}

type adjustmentEditorPage struct {
	basePage
	AdjustmentInput      adjustmentForm
	AdjustmentType       string
	AdjustmentCollection string
	AdjustmentSource     salesDocumentJSON
	AdjustmentPreview    *salesDocumentJSON
	Key                  string
}

func (s *Server) renderAdjustmentEditor(w http.ResponseWriter, r *http.Request, status int, current session, documentType sales.Type, input adjustmentForm, validation error, preview *salesDocumentJSON) {
	var source salesDocumentJSON
	var sourceErr error
	if input.SourceDocumentID != "" {
		source, sourceErr = s.adjustmentSourceView(r, current, input.SourceDocumentID)
	}
	if validation == nil && sourceErr != nil {
		validation = sourceErr
		status = salesEditorStatus(sourceErr)
	}
	masterData, err := s.editorMasterData(r.Context(), current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	for i := range input.Lines {
		categoryOptions(masterData.categories, &input.Lines[i].Line)
		input.Lines[i].SourceOptions = adjustmentSourceOptions(source.Lines, documentType, input.Lines[i].SourceLineNumber)
	}
	message := ""
	if validation != nil {
		message = validation.Error()
		if status >= http.StatusInternalServerError {
			message = "The adjustment draft could not be saved. Try again."
		}
	}
	key := r.Form.Get("idempotency_key")
	if key == "" {
		key = mustToken()
	}
	data := adjustmentEditorPage{
		basePage:             basePage{Actor: current.actor, CSRF: current.csrf, Section: "sales", Error: message, FieldErrors: salesEditorFieldErrors(validation)},
		AdjustmentInput:      input,
		AdjustmentType:       string(documentType),
		AdjustmentCollection: adjustmentCollection(documentType),
		AdjustmentSource:     source,
		AdjustmentPreview:    preview,
		Key:                  key,
	}
	templateName := "adjustment-editor"
	if isHTMX(r) && r.Method != http.MethodGet {
		status = http.StatusOK
		if r.Header.Get("HX-Target") == "adjustment-editor" || r.Header.Get("HX-Target") == "#adjustment-editor" {
			templateName = "adjustment-editor-form"
		}
	}
	s.render(w, status, templateName, data)
}

func adjustmentSourceOptions(lines []lineJSON, documentType sales.Type, current string) []selectOption {
	options := make([]selectOption, 0, len(lines)+1)
	if documentType == sales.TypeDebitNote {
		options = append(options, selectOption{Value: "0", Label: "New line (not on source)"})
	}
	for _, line := range lines {
		options = append(options, selectOption{Value: strconv.Itoa(line.Number), Label: fmt.Sprintf("Source line %d · %s", line.Number, line.Description)})
	}
	return projectOptions(options, current)
}
