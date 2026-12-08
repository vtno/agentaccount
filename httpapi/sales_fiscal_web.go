package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"agentaccount/accounting"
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
	if !sales.CanCreateFiscal(current.actor, documentType) {
		fiscalPermissionError(w, documentType)
		return
	}
	input := fiscalDraftJSON{SourceInvoiceID: strings.TrimSpace(r.URL.Query().Get("invoice_id")), DocumentDate: s.now().UTC().Format("2006-01-02")}
	s.renderFiscalEditor(w, r, http.StatusOK, current, documentType, input, nil)
}

func (s *Server) webFiscalCreate(w http.ResponseWriter, r *http.Request, current session, documentType sales.Type) {
	if !sales.CanCreateFiscal(current.actor, documentType) {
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
	} else {
		record, err = s.createFiscal(r.Context(), current.actor, documentType, input, r.Form.Get("idempotency_key"))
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

func fiscalPermissionError(w http.ResponseWriter, documentType sales.Type) {
	if documentType == sales.TypeTaxInvoice {
		http.Error(w, "An approver or owner role is required to create tax invoices.", http.StatusForbidden)
		return
	}
	http.Error(w, "A preparer or owner role is required to create receipts.", http.StatusForbidden)
}

type fiscalEditorPage struct {
	basePage
	FiscalInput        fiscalDraftJSON
	FiscalType         string
	FiscalInvoice      salesDocumentJSON
	ReceiptAllocations []receiptAllocationOption
	Key                string
}

func (s *Server) renderFiscalEditor(w http.ResponseWriter, r *http.Request, status int, current session, documentType sales.Type, input fiscalDraftJSON, validation error) {
	data := fiscalEditorPage{
		basePage:    basePage{Actor: current.actor, CSRF: current.csrf, Section: "sales", FieldErrors: salesEditorFieldErrors(validation)},
		FiscalInput: input,
		FiscalType:  string(documentType),
	}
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
		if err == nil {
			err = sales.ValidateFiscalSource(current.actor, input.SourceInvoiceID, record)
		}
		if err == nil {
			data.FiscalInvoice, err = s.fromSales(r.Context(), record, current.actor)
		}
		if err == nil && documentType == sales.TypeReceipt && s.incomingPayments != nil {
			history, historyErr := s.incomingPayments.History(r.Context(), current.actor, record.ID)
			err = historyErr
			var allocationIDs []string
			for _, payment := range history {
				for _, allocation := range payment.Allocations {
					if allocation.Document.ID == record.ID {
						allocationIDs = append(allocationIDs, allocation.ID)
					}
				}
			}
			if err == nil {
				var payments []sales.PaymentSnapshot
				payments, err = s.sales.ReceiptPaymentOptions(r.Context(), current.actor, record.ID, allocationIDs)
				data.ReceiptAllocations = receiptAllocationOptions(payments, input.AllocationIDs)
			}
		}
		if err != nil && validation == nil {
			data.Error = err.Error()
			status = salesEditorStatus(err)
		}
	}
	s.render(w, status, "fiscal-editor", data)
}

func receiptAllocationOptions(payments []sales.PaymentSnapshot, selectedIDs []string) []receiptAllocationOption {
	selected := make(map[string]bool, len(selectedIDs))
	for _, id := range selectedIDs {
		selected[id] = true
	}
	result := make([]receiptAllocationOption, 0, len(payments))
	for _, payment := range payments {
		result = append(result, receiptAllocationOption{
			ID: payment.AllocationID, PaymentID: payment.PaymentID, PaymentDate: localDate(payment.PaymentDate), Method: payment.Method,
			PaymentAccountID: payment.PaymentAccountID, PaymentReference: payment.PaymentReference, Cash: payment.Cash.String(),
			ConfirmedWithholding: payment.ConfirmedWithholding.String(), WithholdingReference: payment.WithholdingReference, Selected: selected[payment.AllocationID],
		})
	}
	return result
}
