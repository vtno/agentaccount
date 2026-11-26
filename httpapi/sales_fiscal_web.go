package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"agentaccount/accounting"
	"agentaccount/party"
	"agentaccount/payment"
	"agentaccount/sales"
)

type receiptAllocationOption struct {
	ID                   string
	PaymentID            string
	PaymentDate          string
	Method               string
	PaymentAccountID     string
	PaymentReference     string
	Cash                 string
	ConfirmedWithholding string
	WithholdingReference string
	Selected             bool
}

func (s *Server) webFiscalNew(w http.ResponseWriter, r *http.Request, current session, documentType sales.Type) {
	if !fiscalCreateAllowed(current.actor, documentType) {
		fiscalPermissionError(w, documentType)
		return
	}
	input := fiscalDraftJSON{SourceInvoiceID: strings.TrimSpace(r.URL.Query().Get("invoice_id")), DocumentDate: s.now().UTC().Format("2006-01-02")}
	s.renderFiscalEditor(w, r, http.StatusOK, current, documentType, input, nil)
}

func (s *Server) webFiscalCreate(w http.ResponseWriter, r *http.Request, current session, documentType sales.Type) {
	if !fiscalCreateAllowed(current.actor, documentType) {
		fiscalPermissionError(w, documentType)
		return
	}
	input := fiscalDraftJSON{
		SourceInvoiceID: r.Form.Get("source_invoice_id"), AllocationIDs: append([]string(nil), r.Form["allocation_ids"]...),
		DocumentDate: r.Form.Get("document_date"), TaxDate: r.Form.Get("tax_date"),
		Reference: r.Form.Get("reference"), Remarks: r.Form.Get("remarks"),
	}
	var record sales.Document
	var err error
	if strings.TrimSpace(r.Form.Get("idempotency_key")) == "" {
		err = sales.NewValidationError(-1, "idempotency_key", fmt.Errorf("%w: an idempotency key is required", sales.ErrInvalid))
	}
	switch documentType {
	case sales.TypeReceipt:
		var draft sales.ReceiptDraft
		if err == nil {
			draft, err = toReceiptDraft(input)
		}
		if err == nil {
			record, err = s.sales.CreateReceipt(r.Context(), current.actor, draft, r.Form.Get("idempotency_key"))
		}
	case sales.TypeTaxInvoice:
		var draft sales.TaxInvoiceDraft
		if err == nil {
			draft, err = toTaxInvoiceDraft(input)
		}
		if err == nil {
			record, err = s.sales.CreateTaxInvoice(r.Context(), current.actor, draft, r.Form.Get("idempotency_key"))
		}
	}
	if err == nil {
		redirectWeb(w, r, "/sales/"+record.ID)
		return
	}
	status := salesEditorStatus(err)
	if errors.Is(err, accounting.ErrConflict) || errors.Is(err, accounting.ErrIdempotencyConflict) {
		r.Form.Set("idempotency_key", mustToken())
		err = errors.New("the fiscal draft was not created because this idempotency key was already used for another request; your values are preserved for review with a new idempotency key")
	}
	s.renderFiscalEditor(w, r, status, current, documentType, input, err)
}

func fiscalCreateAllowed(actor party.Actor, documentType sales.Type) bool {
	if documentType == sales.TypeTaxInvoice {
		return actor.CanApprove()
	}
	return actor.CanPrepare()
}

func fiscalPermissionError(w http.ResponseWriter, documentType sales.Type) {
	if documentType == sales.TypeTaxInvoice {
		http.Error(w, "An approver or owner role is required to create tax invoices.", http.StatusForbidden)
		return
	}
	http.Error(w, "A preparer or owner role is required to create receipts.", http.StatusForbidden)
}

func (s *Server) renderFiscalEditor(w http.ResponseWriter, r *http.Request, status int, current session, documentType sales.Type, input fiscalDraftJSON, validation error) {
	data := pageData{Actor: current.actor, CSRF: current.csrf, Section: "sales", FiscalInput: input, FiscalType: string(documentType), FieldErrors: salesEditorFieldErrors(validation)}
	if validation != nil {
		data.Error = validation.Error()
		if status >= http.StatusInternalServerError {
			data.Error = "The fiscal draft could not be saved. Try again."
		}
	}
	data.Key = r.Form.Get("idempotency_key")
	if data.Key == "" {
		data.Key = mustToken()
	}
	if input.SourceInvoiceID != "" {
		record, err := s.sales.Get(r.Context(), current.actor, input.SourceInvoiceID)
		if err == nil && (record.Type != sales.TypeInvoice || record.Status != sales.StatusIssued) {
			err = fmt.Errorf("%w: only an issued invoice can source a receipt or tax invoice", sales.ErrInvalidTransition)
		}
		if err == nil {
			data.FiscalInvoice, err = s.fromSales(r.Context(), record, current.actor)
		}
		if err == nil && documentType == sales.TypeReceipt && s.incomingPayments != nil {
			var history []payment.Payment
			history, err = s.incomingPayments.History(r.Context(), current.actor, record.ID)
			if err == nil {
				data.ReceiptAllocations = receiptAllocationOptions(history, record.ID, input.AllocationIDs)
			}
		}
		if err != nil && validation == nil {
			data.Error = err.Error()
			status = salesEditorStatus(err)
		}
	}
	s.render(w, status, "fiscal-editor", data)
}

func receiptAllocationOptions(history []payment.Payment, invoiceID string, selectedIDs []string) []receiptAllocationOption {
	selected := make(map[string]bool, len(selectedIDs))
	for _, id := range selectedIDs {
		selected[id] = true
	}
	var result []receiptAllocationOption
	for _, record := range history {
		for _, allocation := range record.Allocations {
			if allocation.Document.ID != invoiceID {
				continue
			}
			cash, withholding := allocation.Cash, allocation.ConfirmedWithholding
			if record.Reversal != nil {
				for _, reversal := range record.Reversal.Allocations {
					if reversal.ID == allocation.ID {
						cash += reversal.Cash
						withholding += reversal.ConfirmedWithholding
					}
				}
			}
			if cash <= 0 {
				continue
			}
			result = append(result, receiptAllocationOption{
				ID: allocation.ID, PaymentID: record.ID, PaymentDate: localDate(record.PaymentDate), Method: record.Method,
				PaymentAccountID: record.PaymentAccountID, PaymentReference: record.Reference, Cash: cash.String(),
				ConfirmedWithholding: withholding.String(), WithholdingReference: allocation.WithholdingReference, Selected: selected[allocation.ID],
			})
		}
	}
	return result
}
