package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"agentaccount/party"
	"agentaccount/sales"
)

type fiscalDraftJSON struct {
	SourceInvoiceID string   `json:"source_invoice_id"`
	AllocationIDs   []string `json:"allocation_ids"`
	DocumentDate    string   `json:"document_date"`
	TaxDate         string   `json:"tax_date"`
	Reference       string   `json:"reference"`
	Remarks         string   `json:"remarks"`
}

type fiscalDraftDecodeJSON struct {
	SourceInvoiceID json.RawMessage `json:"source_invoice_id"`
	AllocationIDs   json.RawMessage `json:"allocation_ids"`
	DocumentDate    json.RawMessage `json:"document_date"`
	TaxDate         json.RawMessage `json:"tax_date"`
	Reference       json.RawMessage `json:"reference"`
	Remarks         json.RawMessage `json:"remarks"`
}

func (s *Server) apiCreateFiscal(w http.ResponseWriter, r *http.Request, actor party.Actor, documentType sales.Type) {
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
	input, err := decodeFiscalDraft(r)
	if err != nil {
		s.writeSalesDecodeError(w, r, actor, "", err)
		return
	}
	var record sales.Document
	switch documentType {
	case sales.TypeReceipt:
		var draft sales.ReceiptDraft
		draft, err = toReceiptDraft(input)
		if err == nil {
			record, err = s.sales.CreateReceipt(r.Context(), actor, draft, key)
		}
	case sales.TypeTaxInvoice:
		var draft sales.TaxInvoiceDraft
		draft, err = toTaxInvoiceDraft(input)
		if err == nil {
			record, err = s.sales.CreateTaxInvoice(r.Context(), actor, draft, key)
		}
	default:
		err = sales.NewValidationError(-1, "type", fmt.Errorf("%w: unsupported fiscal document type", sales.ErrInvalid))
	}
	if err != nil {
		s.writeServiceError(w, r, actor, "", err)
		return
	}
	result, err := s.fromSales(r.Context(), record, actor)
	if err != nil {
		s.writeServiceError(w, r, actor, record.ID, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"sales_document": result})
}

func decodeFiscalDraft(r *http.Request) (fiscalDraftJSON, error) {
	var encoded fiscalDraftDecodeJSON
	if err := decodeJSON(r, &encoded); err != nil {
		return fiscalDraftJSON{}, err
	}
	var result fiscalDraftJSON
	for _, field := range []struct {
		name   string
		raw    json.RawMessage
		target any
	}{
		{"source_invoice_id", encoded.SourceInvoiceID, &result.SourceInvoiceID},
		{"allocation_ids", encoded.AllocationIDs, &result.AllocationIDs},
		{"document_date", encoded.DocumentDate, &result.DocumentDate},
		{"tax_date", encoded.TaxDate, &result.TaxDate},
		{"reference", encoded.Reference, &result.Reference},
		{"remarks", encoded.Remarks, &result.Remarks},
	} {
		if err := decodeSalesValue(field.raw, -1, field.name, field.target); err != nil {
			return fiscalDraftJSON{}, err
		}
	}
	return result, nil
}

func toReceiptDraft(input fiscalDraftJSON) (sales.ReceiptDraft, error) {
	documentDate, err := parseSalesDate("document_date", input.DocumentDate)
	if err != nil {
		return sales.ReceiptDraft{}, err
	}
	return sales.ReceiptDraft{
		SourceInvoiceID: input.SourceInvoiceID, AllocationIDs: append([]string(nil), input.AllocationIDs...),
		DocumentDate: documentDate, Reference: input.Reference, Remarks: input.Remarks,
	}, nil
}

func toTaxInvoiceDraft(input fiscalDraftJSON) (sales.TaxInvoiceDraft, error) {
	documentDate, err := parseSalesDate("document_date", input.DocumentDate)
	if err != nil {
		return sales.TaxInvoiceDraft{}, err
	}
	taxDate, err := parseSalesDate("tax_date", input.TaxDate)
	if err != nil {
		return sales.TaxInvoiceDraft{}, err
	}
	return sales.TaxInvoiceDraft{
		SourceInvoiceID: input.SourceInvoiceID, DocumentDate: documentDate, TaxDate: taxDate,
		Reference: input.Reference, Remarks: input.Remarks,
	}, nil
}
