package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"agentaccount/party"
	"agentaccount/sales"
)

type adjustmentDraftJSON struct {
	SourceDocumentID string                    `json:"source_document_id"`
	DocumentDate     string                    `json:"document_date"`
	TaxDate          string                    `json:"tax_date"`
	Reference        string                    `json:"reference"`
	Remarks          string                    `json:"remarks"`
	InternalNotes    string                    `json:"internal_notes"`
	Reason           string                    `json:"reason"`
	Lines            []adjustmentLineInputJSON `json:"lines"`
}

type adjustmentDraftDecodeJSON struct {
	SourceDocumentID json.RawMessage `json:"source_document_id"`
	DocumentDate     json.RawMessage `json:"document_date"`
	TaxDate          json.RawMessage `json:"tax_date"`
	Reference        json.RawMessage `json:"reference"`
	Remarks          json.RawMessage `json:"remarks"`
	InternalNotes    json.RawMessage `json:"internal_notes"`
	Reason           json.RawMessage `json:"reason"`
	Lines            json.RawMessage `json:"lines"`
}

type adjustmentLineInputJSON struct {
	SourceLineNumber int    `json:"source_line_number"`
	Number           int    `json:"number"`
	Description      string `json:"description"`
	CategoryCode     string `json:"category_code"`
	CategoryName     string `json:"category_name"`
	Quantity         string `json:"quantity"`
	Unit             string `json:"unit"`
	UnitPrice        string `json:"unit_price"`
	UnitPriceSet     bool   `json:"unit_price_set"`
	Discount         string `json:"discount"`
	VATTreatment     string `json:"vat_treatment"`
	VATRate          string `json:"vat_rate"`
	VATRateSet       bool   `json:"vat_rate_set"`
}

func (input adjustmentLineInputJSON) salesLineJSON() lineJSON {
	return lineJSON{
		Number: input.Number, Description: input.Description, CategoryCode: input.CategoryCode, CategoryName: input.CategoryName,
		Quantity: input.Quantity, Unit: input.Unit, UnitPrice: input.UnitPrice, UnitPriceSet: input.UnitPriceSet,
		Discount: input.Discount, VATTreatment: input.VATTreatment, VATRate: input.VATRate, VATRateSet: input.VATRateSet,
	}
}

func (s *Server) apiCreateAdjustment(w http.ResponseWriter, r *http.Request, actor party.Actor, documentType sales.Type) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
		return
	}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		s.writeServiceError(w, r, actor, "", sales.NewValidationError(-1, "idempotency_key", fmt.Errorf("%w: idempotency key is required", sales.ErrInvalid)))
		return
	}
	input, err := decodeAdjustmentDraft(r)
	if err != nil {
		s.writeSalesDecodeError(w, r, actor, "", err)
		return
	}
	draft, err := toAdjustmentDraft(documentType, input)
	if err == nil {
		var record sales.Document
		record, err = s.sales.CreateAdjustment(r.Context(), actor, draft, key)
		if err == nil {
			var result salesDocumentJSON
			result, err = s.fromSales(r.Context(), record, actor)
			if err == nil {
				writeJSON(w, http.StatusCreated, map[string]any{"sales_document": result})
				return
			}
		}
	}
	s.writeServiceError(w, r, actor, "", err)
}

func decodeAdjustmentDraft(r *http.Request) (adjustmentDraftJSON, error) {
	var encoded adjustmentDraftDecodeJSON
	if err := decodeJSON(r, &encoded); err != nil {
		return adjustmentDraftJSON{}, err
	}
	var result adjustmentDraftJSON
	for _, field := range []struct {
		name   string
		raw    json.RawMessage
		target any
	}{
		{"source_document_id", encoded.SourceDocumentID, &result.SourceDocumentID},
		{"document_date", encoded.DocumentDate, &result.DocumentDate},
		{"tax_date", encoded.TaxDate, &result.TaxDate},
		{"reference", encoded.Reference, &result.Reference},
		{"remarks", encoded.Remarks, &result.Remarks},
		{"internal_notes", encoded.InternalNotes, &result.InternalNotes},
		{"reason", encoded.Reason, &result.Reason},
	} {
		if err := decodeSalesValue(field.raw, -1, field.name, field.target); err != nil {
			return adjustmentDraftJSON{}, err
		}
	}
	var lines []json.RawMessage
	if err := decodeSalesValue(encoded.Lines, -1, "lines", &lines); err != nil {
		return adjustmentDraftJSON{}, err
	}
	result.Lines = make([]adjustmentLineInputJSON, len(lines))
	for i := range lines {
		if err := decodeSalesValue(lines[i], i, "", &result.Lines[i]); err != nil {
			return adjustmentDraftJSON{}, err
		}
	}
	return result, nil
}

func toAdjustmentDraft(documentType sales.Type, input adjustmentDraftJSON) (sales.AdjustmentDraft, error) {
	if _, ok := documentType.AdjustmentSign(); !ok {
		return sales.AdjustmentDraft{}, sales.NewValidationError(-1, "type", fmt.Errorf("%w: unsupported adjustment document type", sales.ErrInvalid))
	}
	documentDate, err := parseSalesDate("document_date", input.DocumentDate)
	if err != nil {
		return sales.AdjustmentDraft{}, err
	}
	taxDate, err := parseSalesDate("tax_date", input.TaxDate)
	if err != nil {
		return sales.AdjustmentDraft{}, err
	}
	result := sales.AdjustmentDraft{
		Type: documentType, SourceDocumentID: input.SourceDocumentID, DocumentDate: documentDate, TaxDate: taxDate,
		Reference: input.Reference, Remarks: input.Remarks, InternalNotes: input.InternalNotes, Reason: input.Reason,
		Lines: make([]sales.AdjustmentLineDraft, 0, len(input.Lines)),
	}
	for i, inputLine := range input.Lines {
		line, err := toSalesLine(i, inputLine.salesLineJSON())
		if err != nil {
			return sales.AdjustmentDraft{}, err
		}
		result.Lines = append(result.Lines, sales.AdjustmentLineDraft{SourceLineNumber: inputLine.SourceLineNumber, Line: line})
	}
	return result, nil
}
