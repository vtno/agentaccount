package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/sales"
	"agentaccount/tax"
)

type customerJSON struct {
	CustomerID string `json:"customer_id"`
	LegalName  string `json:"legal_name"`
	TaxID      string `json:"tax_id"`
	Branch     string `json:"branch"`
	Address    string `json:"address"`
	Email      string `json:"email"`
	Phone      string `json:"phone"`
}

type salesDraftJSON struct {
	Type            string       `json:"type"`
	Customer        customerJSON `json:"customer"`
	DocumentDate    string       `json:"document_date"`
	DueDate         string       `json:"due_date"`
	ProjectID       string       `json:"project_id"`
	Reference       string       `json:"reference"`
	Remarks         string       `json:"remarks"`
	InternalNotes   string       `json:"internal_notes"`
	WithholdingRate string       `json:"withholding_rate"`
	Lines           []lineJSON   `json:"lines"`
}

type salesDraftDecodeJSON struct {
	Type            json.RawMessage `json:"type"`
	Customer        json.RawMessage `json:"customer"`
	DocumentDate    json.RawMessage `json:"document_date"`
	DueDate         json.RawMessage `json:"due_date"`
	ProjectID       json.RawMessage `json:"project_id"`
	Reference       json.RawMessage `json:"reference"`
	Remarks         json.RawMessage `json:"remarks"`
	InternalNotes   json.RawMessage `json:"internal_notes"`
	WithholdingRate json.RawMessage `json:"withholding_rate"`
	Lines           json.RawMessage `json:"lines"`
}

type salesUpdateDecodeJSON struct {
	ExpectedVersion json.RawMessage `json:"expected_version"`
	salesDraftDecodeJSON
}

type salesActionDecodeJSON struct {
	ExpectedVersion json.RawMessage `json:"expected_version"`
	Number          json.RawMessage `json:"number"`
	Reason          json.RawMessage `json:"reason"`
}

type salesIssuerJSON struct {
	LegalName string `json:"legal_name"`
	Address   string `json:"address"`
	TaxID     string `json:"tax_id"`
	Branch    string `json:"branch"`
	Language  string `json:"language"`
}

type receiptPaymentJSON struct {
	AllocationID         string `json:"allocation_id"`
	PaymentID            string `json:"payment_id"`
	WebURL               string `json:"web_url"`
	PaymentDate          string `json:"payment_date"`
	Method               string `json:"method"`
	PaymentAccountID     string `json:"payment_account_id,omitempty"`
	PaymentReference     string `json:"payment_reference"`
	Cash                 string `json:"cash"`
	ConfirmedWithholding string `json:"confirmed_withholding"`
	WithholdingReference string `json:"withholding_reference,omitempty"`
}

type adjustmentLineTotalsJSON struct {
	Subtotal    string `json:"subtotal"`
	Discount    string `json:"discount"`
	TaxableBase string `json:"taxable_base"`
	VAT         string `json:"vat"`
	Gross       string `json:"gross"`
}

type adjustmentLineResultJSON struct {
	LineNumber       int                       `json:"line_number"`
	SourceLineNumber int                       `json:"source_line_number"`
	OriginalLine     *lineJSON                 `json:"original_line,omitempty"`
	OriginalTotals   *adjustmentLineTotalsJSON `json:"original_totals,omitempty"`
	RevisedTotals    adjustmentLineTotalsJSON  `json:"revised_totals"`
	DifferenceTotals adjustmentLineTotalsJSON  `json:"difference_totals"`
}

type salesDocumentJSON struct {
	ID                         string                     `json:"id"`
	WebURL                     string                     `json:"web_url"`
	CompanyID                  string                     `json:"company_id"`
	Type                       string                     `json:"type"`
	Number                     string                     `json:"number"`
	Version                    uint64                     `json:"version"`
	Status                     string                     `json:"status"`
	Issuer                     salesIssuerJSON            `json:"issuer"`
	Customer                   customerJSON               `json:"customer"`
	DocumentDate               string                     `json:"document_date"`
	DueDate                    string                     `json:"due_date"`
	ProjectID                  string                     `json:"project_id"`
	Reference                  string                     `json:"reference"`
	Remarks                    string                     `json:"remarks"`
	InternalNotes              string                     `json:"internal_notes"`
	WithholdingRate            string                     `json:"withholding_rate"`
	RoundingPolicy             string                     `json:"rounding_policy"`
	Lines                      []lineJSON                 `json:"lines"`
	Totals                     totalsJSON                 `json:"totals"`
	SourceQuotationID          string                     `json:"source_quotation_id"`
	SourceInvoiceID            string                     `json:"source_invoice_id,omitempty"`
	SourceInvoiceNumber        string                     `json:"source_invoice_number,omitempty"`
	SourceInvoiceIssuedAt      string                     `json:"source_invoice_issued_at,omitempty"`
	SourceInvoiceWebURL        string                     `json:"source_invoice_web_url,omitempty"`
	SourceDocumentID           string                     `json:"source_document_id,omitempty"`
	SourceDocumentType         string                     `json:"source_document_type,omitempty"`
	SourceDocumentNumber       string                     `json:"source_document_number,omitempty"`
	SourceDocumentWebURL       string                     `json:"source_document_web_url,omitempty"`
	AdjustmentReason           string                     `json:"adjustment_reason,omitempty"`
	AdjustmentSign             *int                       `json:"adjustment_sign,omitempty"`
	AdjustmentOriginalTotals   *totalsJSON                `json:"adjustment_original_totals,omitempty"`
	AdjustmentRevisedTotals    *totalsJSON                `json:"adjustment_revised_totals,omitempty"`
	AdjustmentDifferenceTotals *totalsJSON                `json:"adjustment_difference_totals,omitempty"`
	AdjustmentSignedTotals     *totalsJSON                `json:"adjustment_signed_totals,omitempty"`
	AdjustmentLines            []adjustmentLineResultJSON `json:"adjustment_lines,omitempty"`
	TaxDate                    string                     `json:"tax_date,omitempty"`
	TaxTimingApprovedBy        string                     `json:"tax_timing_approved_by,omitempty"`
	PaymentAllocations         []receiptPaymentJSON       `json:"payment_allocations,omitempty"`
	ReceivedCash               string                     `json:"received_cash,omitempty"`
	ReceivedWithholding        string                     `json:"received_withholding,omitempty"`
	CreatedBy                  string                     `json:"created_by"`
	CreatedAt                  string                     `json:"created_at"`
	UpdatedAt                  string                     `json:"updated_at"`
	IssuedBy                   string                     `json:"issued_by,omitempty"`
	IssuedAt                   string                     `json:"issued_at,omitempty"`
	AcceptedBy                 string                     `json:"accepted_by,omitempty"`
	AcceptedAt                 string                     `json:"accepted_at,omitempty"`
	RejectedBy                 string                     `json:"rejected_by,omitempty"`
	RejectedAt                 string                     `json:"rejected_at,omitempty"`
	RejectionReason            string                     `json:"rejection_reason,omitempty"`
	VoidedBy                   string                     `json:"voided_by,omitempty"`
	VoidedAt                   string                     `json:"voided_at,omitempty"`
	VoidReason                 string                     `json:"void_reason,omitempty"`
	NextActions                []actionJSON               `json:"next_actions"`
}

func (s *Server) apiSales(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	switch r.Method {
	case http.MethodPost:
		input, err := decodeSalesDraft(r)
		if err != nil {
			s.writeSalesDecodeError(w, r, actor, "", err)
			return
		}
		draft, err := toSalesDraft(input)
		if err == nil {
			var record sales.Document
			record, err = s.sales.Create(r.Context(), actor, draft, r.Header.Get("Idempotency-Key"))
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
	case http.MethodGet:
		filter, err := parseSalesFilter(r)
		if err != nil {
			s.writeServiceError(w, r, actor, "", err)
			return
		}
		page, err := s.sales.List(r.Context(), actor, filter)
		if err != nil {
			s.writeServiceError(w, r, actor, "", err)
			return
		}
		result := make([]salesDocumentJSON, len(page.Documents))
		for i, record := range page.Documents {
			result[i], err = s.fromSales(r.Context(), record, actor)
			if err != nil {
				s.writeServiceError(w, r, actor, record.ID, err)
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"sales_documents": result, "count": len(result), "total": page.Total, "page": page.Page,
			"page_size": page.PageSize, "total_pages": page.TotalPages, "sort": filter.Sort, "totals": fromTotals(page.Totals)})
	default:
		w.Header().Set("Allow", "GET, POST")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
	}
}

func (s *Server) apiSale(w http.ResponseWriter, r *http.Request, actor party.Actor, remainder string) {
	parts := strings.Split(strings.Trim(remainder, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, r, http.StatusNotFound, "not_found", "API endpoint not found.", nil)
		return
	}
	id := parts[0]
	if len(parts) == 2 && parts[1] == "pdf" && s.salesPDFs != nil {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
			return
		}
		s.apiSalesPDF(w, r, actor, id)
		return
	}
	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			record, err := s.sales.Get(r.Context(), actor, id)
			if err != nil {
				s.writeServiceError(w, r, actor, id, err)
				return
			}
			result, err := s.fromSales(r.Context(), record, actor)
			if err != nil {
				s.writeServiceError(w, r, actor, id, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"sales_document": result})
		case http.MethodPatch:
			s.apiUpdateSale(w, r, actor, id)
		default:
			w.Header().Set("Allow", "GET, PATCH")
			writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
		}
		return
	}
	if len(parts) == 2 && parts[1] == "audit" && r.Method == http.MethodGet {
		events, err := s.sales.Audit(r.Context(), actor, id)
		if err != nil {
			s.writeServiceError(w, r, actor, id, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"audit_events": fromAudit(events)})
		return
	}
	if len(parts) == 2 && r.Method == http.MethodPost {
		switch parts[1] {
		case "issue", "accept", "reject", "convert", "void":
			s.apiSalesAction(w, r, actor, id, parts[1])
		default:
			writeError(w, r, http.StatusNotFound, "not_found", "API endpoint not found.", nil)
		}
		return
	}
	writeError(w, r, http.StatusNotFound, "not_found", "API endpoint not found.", nil)
}

func (s *Server) apiUpdateSale(w http.ResponseWriter, r *http.Request, actor party.Actor, id string) {
	input, expectedVersion, err := decodeSalesUpdate(r)
	if err != nil {
		s.writeSalesDecodeError(w, r, actor, id, err)
		return
	}
	draft, err := toSalesDraft(input)
	if err == nil {
		var record sales.Document
		record, err = s.sales.Update(r.Context(), actor, id, expectedVersion, draft, r.Header.Get("Idempotency-Key"))
		if err == nil {
			var result salesDocumentJSON
			result, err = s.fromSales(r.Context(), record, actor)
			if err == nil {
				writeJSON(w, http.StatusOK, map[string]any{"sales_document": result})
				return
			}
		}
	}
	s.writeServiceError(w, r, actor, id, err)
}

func (s *Server) apiSalesAction(w http.ResponseWriter, r *http.Request, actor party.Actor, id, action string) {
	if strings.TrimSpace(r.Header.Get("Idempotency-Key")) == "" {
		s.writeServiceError(w, r, actor, id, sales.NewValidationError(-1, "idempotency_key", fmt.Errorf("%w: idempotency key is required", sales.ErrInvalid)))
		return
	}
	expectedVersion, number, reason, err := decodeSalesAction(r)
	if err != nil {
		s.writeSalesDecodeError(w, r, actor, id, err)
		return
	}
	var record sales.Document
	status := http.StatusOK
	key := r.Header.Get("Idempotency-Key")
	switch action {
	case "issue":
		record, err = s.sales.Issue(r.Context(), actor, id, expectedVersion, number, reason, key)
	case "accept":
		record, err = s.sales.Accept(r.Context(), actor, id, expectedVersion, key)
	case "reject":
		record, err = s.sales.Reject(r.Context(), actor, id, expectedVersion, reason, key)
	case "convert":
		record, err = s.sales.Convert(r.Context(), actor, id, expectedVersion, key)
		status = http.StatusCreated
	case "void":
		record, err = s.sales.Void(r.Context(), actor, id, expectedVersion, reason, key)
	}
	if err != nil {
		s.writeServiceError(w, r, actor, id, err)
		return
	}
	result, err := s.fromSales(r.Context(), record, actor)
	if err != nil {
		s.writeServiceError(w, r, actor, id, err)
		return
	}
	writeJSON(w, status, map[string]any{"sales_document": result})
}

func decodeSalesAction(r *http.Request) (uint64, string, string, error) {
	var input salesActionDecodeJSON
	if err := decodeJSON(r, &input); err != nil {
		return 0, "", "", err
	}
	var expectedVersion uint64
	var number, reason string
	for _, field := range []struct {
		name   string
		raw    json.RawMessage
		target any
	}{
		{"expected_version", input.ExpectedVersion, &expectedVersion},
		{"number", input.Number, &number},
		{"reason", input.Reason, &reason},
	} {
		if err := decodeSalesValue(field.raw, -1, field.name, field.target); err != nil {
			return 0, "", "", err
		}
	}
	return expectedVersion, number, reason, nil
}

func decodeSalesDraft(r *http.Request) (salesDraftJSON, error) {
	var input salesDraftDecodeJSON
	if err := decodeJSON(r, &input); err != nil {
		return salesDraftJSON{}, err
	}
	return decodeSalesDraftFields(input)
}

func decodeSalesUpdate(r *http.Request) (salesDraftJSON, uint64, error) {
	var input salesUpdateDecodeJSON
	if err := decodeJSON(r, &input); err != nil {
		return salesDraftJSON{}, 0, err
	}
	var expectedVersion uint64
	if err := decodeSalesValue(input.ExpectedVersion, -1, "expected_version", &expectedVersion); err != nil {
		return salesDraftJSON{}, 0, err
	}
	draft, err := decodeSalesDraftFields(input.salesDraftDecodeJSON)
	return draft, expectedVersion, err
}

func decodeSalesDraftFields(input salesDraftDecodeJSON) (salesDraftJSON, error) {
	var result salesDraftJSON
	for _, field := range []struct {
		name   string
		raw    json.RawMessage
		target any
	}{
		{"type", input.Type, &result.Type},
		{"document_date", input.DocumentDate, &result.DocumentDate},
		{"due_date", input.DueDate, &result.DueDate},
		{"project_id", input.ProjectID, &result.ProjectID},
		{"reference", input.Reference, &result.Reference},
		{"remarks", input.Remarks, &result.Remarks},
		{"internal_notes", input.InternalNotes, &result.InternalNotes},
		{"withholding_rate", input.WithholdingRate, &result.WithholdingRate},
	} {
		if err := decodeSalesValue(field.raw, -1, field.name, field.target); err != nil {
			return salesDraftJSON{}, err
		}
	}
	if err := decodeSalesValue(input.Customer, -1, "customer", &result.Customer); err != nil {
		return salesDraftJSON{}, err
	}
	var lines []json.RawMessage
	if err := decodeSalesValue(input.Lines, -1, "lines", &lines); err != nil {
		return salesDraftJSON{}, err
	}
	result.Lines = make([]lineJSON, len(lines))
	for i := range lines {
		if err := decodeSalesValue(lines[i], i, "", &result.Lines[i]); err != nil {
			return salesDraftJSON{}, err
		}
	}
	return result, nil
}

func decodeSalesValue(raw json.RawMessage, line int, path string, target any) error {
	if len(raw) == 0 {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		err = fmt.Errorf("invalid request JSON: %w", err)
		var typeError *json.UnmarshalTypeError
		if errors.As(err, &typeError) {
			field := typeError.Field
			if field == "" {
				field = path
			} else if path != "" {
				field = path + "." + field
			}
			if field == "" {
				field = "line"
			}
			return sales.NewValidationError(line, field, fmt.Errorf("%w: must be %s", sales.ErrInvalid, purchaseJSONKind(typeError.Type)))
		}
		return err
	}
	return nil
}

func (s *Server) writeSalesDecodeError(w http.ResponseWriter, r *http.Request, actor party.Actor, id string, err error) {
	if errors.Is(err, sales.ErrInvalid) {
		s.writeServiceError(w, r, actor, id, err)
		return
	}
	writeError(w, r, http.StatusBadRequest, "invalid_json", err.Error(), nil)
}

func toSalesDraft(input salesDraftJSON) (sales.Draft, error) {
	documentDate, err := parseSalesDate("document_date", input.DocumentDate)
	if err != nil {
		return sales.Draft{}, err
	}
	dueDate, err := parseSalesDate("due_date", input.DueDate)
	if err != nil {
		return sales.Draft{}, err
	}
	withholdingRate := tax.Rate(0)
	if input.WithholdingRate != "" {
		withholdingRate, err = tax.ParseRate(input.WithholdingRate)
		if err != nil {
			return sales.Draft{}, sales.NewValidationError(-1, "withholding_rate", err)
		}
	}
	result := sales.Draft{
		Type: sales.Type(input.Type),
		Customer: sales.Customer{
			CustomerID: input.Customer.CustomerID, LegalName: input.Customer.LegalName, TaxID: input.Customer.TaxID,
			Branch: input.Customer.Branch, Address: input.Customer.Address, Email: input.Customer.Email, Phone: input.Customer.Phone,
		},
		DocumentDate: documentDate, DueDate: dueDate, ProjectID: input.ProjectID, Reference: input.Reference,
		Remarks: input.Remarks, InternalNotes: input.InternalNotes, WithholdingRate: withholdingRate,
		Lines: make([]sales.Line, 0, len(input.Lines)),
	}
	for i, inputLine := range input.Lines {
		line, err := toSalesLine(i, inputLine)
		if err != nil {
			return sales.Draft{}, err
		}
		result.Lines = append(result.Lines, line)
	}
	return result, nil
}

func toSalesLine(index int, input lineJSON) (sales.Line, error) {
	var err error
	quantity := money.Decimal{}
	if input.Quantity != "" {
		quantity, err = money.ParseDecimal(input.Quantity)
		if err != nil {
			return sales.Line{}, sales.NewValidationError(index, "quantity", err)
		}
	}
	unitPrice := money.THB(0)
	unitPriceSet := strings.TrimSpace(input.UnitPrice) != ""
	if unitPriceSet {
		unitPrice, err = money.Parse(input.UnitPrice)
		if err != nil {
			return sales.Line{}, sales.NewValidationError(index, "unit_price", err)
		}
	}
	discount := money.THB(0)
	if input.Discount != "" {
		discount, err = money.Parse(input.Discount)
		if err != nil {
			return sales.Line{}, sales.NewValidationError(index, "discount", err)
		}
	}
	vatRate := tax.Rate(0)
	vatRateSet := strings.TrimSpace(input.VATRate) != ""
	if vatRateSet {
		vatRate, err = tax.ParseRate(input.VATRate)
		if err != nil {
			return sales.Line{}, sales.NewValidationError(index, "vat_rate", err)
		}
	}
	return sales.Line{
		Number: input.Number, Description: input.Description, CategoryCode: input.CategoryCode,
		CategoryName: input.CategoryName, Quantity: quantity, Unit: input.Unit, UnitPrice: unitPrice,
		UnitPriceSet: unitPriceSet, Discount: discount, VATTreatment: tax.VATTreatment(input.VATTreatment),
		VATRate: vatRate, VATRateSet: vatRateSet,
	}, nil
}

func parseSalesDate(field, value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	date, err := time.Parse("2006-01-02", value)
	if err != nil {
		return time.Time{}, sales.NewValidationError(-1, field, fmt.Errorf("%w: must be YYYY-MM-DD", sales.ErrInvalid))
	}
	return date, nil
}

func (s *Server) fromSales(ctx context.Context, record sales.Document, actor party.Actor) (salesDocumentJSON, error) {
	result := fromSales(record, actor)
	if record.Allows(sales.ActionIssue) && actor.CanPrepare() {
		ready, err := s.sales.CanIssue(ctx, actor, record)
		if err != nil {
			return salesDocumentJSON{}, err
		}
		if ready {
			result.NextActions = append(result.NextActions, actionJSON{
				Action: "issue", Method: http.MethodPost, Href: "/api/v1/sales/" + record.ID + "/issue", ExpectedVersion: record.Version,
			})
		}
	}
	return result, nil
}

func fromSales(record sales.Document, actor party.Actor) salesDocumentJSON {
	lineTotals, _ := record.LineTotals()
	totals, _ := record.Totals()
	lines := make([]lineJSON, len(record.Lines))
	for i, line := range record.Lines {
		lines[i] = fromSalesLine(line, lineTotals[i])
	}
	nextActions := []actionJSON{}
	addAction := func(action, method, suffix string) {
		nextActions = append(nextActions, actionJSON{
			Action: action, Method: method, Href: "/api/v1/sales/" + record.ID + suffix, ExpectedVersion: record.Version,
		})
	}
	if actor.CanPrepare() {
		if record.Allows(sales.ActionUpdate) {
			addAction("update", http.MethodPatch, "")
		}
		if record.Allows(sales.ActionConvert) {
			addAction("convert", http.MethodPost, "/convert")
		}
	}
	if actor.CanApprove() {
		for _, action := range []sales.Action{sales.ActionAccept, sales.ActionReject, sales.ActionVoid} {
			if record.Allows(action) {
				addAction(string(action), http.MethodPost, "/"+string(action))
			}
		}
	}
	payments := make([]receiptPaymentJSON, len(record.PaymentSnapshots))
	for i, payment := range record.PaymentSnapshots {
		payments[i] = receiptPaymentJSON{
			AllocationID: payment.AllocationID, PaymentID: payment.PaymentID, WebURL: "/payments/incoming/" + payment.PaymentID,
			PaymentDate: localDate(payment.PaymentDate), Method: payment.Method, PaymentAccountID: payment.PaymentAccountID,
			PaymentReference: payment.PaymentReference, Cash: payment.Cash.String(), ConfirmedWithholding: payment.ConfirmedWithholding.String(),
			WithholdingReference: payment.WithholdingReference,
		}
	}
	result := salesDocumentJSON{
		ID: record.ID, WebURL: "/sales/" + record.ID, CompanyID: record.CompanyID, Type: string(record.Type), Number: record.Number,
		Version: record.Version, Status: string(record.Status),
		Issuer: salesIssuerJSON{LegalName: record.Issuer.LegalName, Address: record.Issuer.Address, TaxID: record.Issuer.TaxID, Branch: record.Issuer.Branch, Language: record.Issuer.Language},
		Customer: customerJSON{
			CustomerID: record.Customer.CustomerID, LegalName: record.Customer.LegalName, TaxID: record.Customer.TaxID,
			Branch: record.Customer.Branch, Address: record.Customer.Address, Email: record.Customer.Email, Phone: record.Customer.Phone,
		},
		DocumentDate: localDate(record.DocumentDate), DueDate: localDate(record.DueDate), ProjectID: record.ProjectID,
		Reference: record.Reference, Remarks: record.Remarks, InternalNotes: record.InternalNotes,
		WithholdingRate: record.WithholdingRate.String(), RoundingPolicy: record.RoundingPolicy,
		Lines: lines, Totals: totalsJSON{
			Subtotal: totals.Subtotal.String(), Discount: totals.Discount.String(), TaxableBase: totals.TaxableBase.String(),
			VAT: totals.VAT.String(), Gross: totals.Gross.String(), Withholding: totals.Withholding.String(), Net: totals.Net.String(), Currency: "THB",
		}, SourceQuotationID: record.SourceQuotationID,
		SourceInvoiceID: record.SourceInvoiceID, SourceInvoiceNumber: record.SourceInvoiceNumber,
		SourceInvoiceIssuedAt: timestamp(record.SourceInvoiceIssuedAt), TaxDate: localDate(record.TaxDate), TaxTimingApprovedBy: record.TaxTimingApprovedBy,
		PaymentAllocations: payments, CreatedBy: record.CreatedBy, CreatedAt: timestamp(record.CreatedAt), UpdatedAt: timestamp(record.UpdatedAt),
		IssuedBy: record.IssuedBy, IssuedAt: timestamp(record.IssuedAt), AcceptedBy: record.AcceptedBy, AcceptedAt: timestamp(record.AcceptedAt),
		RejectedBy: record.RejectedBy, RejectedAt: timestamp(record.RejectedAt), RejectionReason: record.RejectionReason,
		VoidedBy: record.VoidedBy, VoidedAt: timestamp(record.VoidedAt), VoidReason: record.VoidReason, NextActions: nextActions,
	}
	if record.SourceInvoiceID != "" {
		result.SourceInvoiceWebURL = "/sales/" + record.SourceInvoiceID
	}
	if record.IsAdjustment() {
		original, revised, difference, _ := record.AdjustmentTotals()
		signed, _ := record.SignedAdjustmentTotals()
		sign, _ := record.Type.AdjustmentSign()
		originalJSON, revisedJSON := fromTotals(original), fromTotals(revised)
		differenceJSON, signedJSON := fromTotals(difference), fromTotals(signed)
		result.SourceDocumentID = record.SourceDocumentID
		result.SourceDocumentType = string(record.SourceDocumentType)
		result.SourceDocumentNumber = record.SourceDocumentNumber
		result.SourceDocumentWebURL = "/sales/" + record.SourceDocumentID
		result.AdjustmentReason = record.AdjustmentReason
		result.AdjustmentSign = &sign
		result.AdjustmentOriginalTotals = &originalJSON
		result.AdjustmentRevisedTotals = &revisedJSON
		result.AdjustmentDifferenceTotals = &differenceJSON
		result.AdjustmentSignedTotals = &signedJSON
		result.AdjustmentLines = make([]adjustmentLineResultJSON, len(record.AdjustmentLines))
		for i, line := range record.AdjustmentLines {
			adjustmentLine := adjustmentLineResultJSON{
				LineNumber: line.LineNumber, SourceLineNumber: line.SourceLineNumber,
				RevisedTotals: fromAdjustmentLineTotals(line.RevisedTotals), DifferenceTotals: fromAdjustmentLineTotals(lineTotals[i]),
			}
			if line.SourceLineNumber > 0 {
				originalLine := fromSalesLine(line.OriginalLine, line.OriginalTotals)
				originalTotals := fromAdjustmentLineTotals(line.OriginalTotals)
				adjustmentLine.OriginalLine = &originalLine
				adjustmentLine.OriginalTotals = &originalTotals
			}
			result.AdjustmentLines[i] = adjustmentLine
		}
	}
	if record.Type == sales.TypeReceipt {
		result.ReceivedCash = record.ReceivedCash().String()
		result.ReceivedWithholding = record.ReceivedWithholding().String()
	}
	return result
}

func fromSalesLine(line sales.Line, totals sales.LineTotals) lineJSON {
	unitPrice, vatRate := "", ""
	if line.UnitPriceSet || line.UnitPrice != 0 {
		unitPrice = line.UnitPrice.String()
	}
	if line.VATRateSet || line.VATRate != 0 {
		vatRate = line.VATRate.String()
	}
	return lineJSON{
		Number: line.Number, Description: line.Description, CategoryCode: line.CategoryCode, CategoryName: line.CategoryName,
		Quantity: line.Quantity.String(), Unit: line.Unit, UnitPrice: unitPrice, UnitPriceSet: unitPrice != "",
		Discount: line.Discount.String(), VATTreatment: string(line.VATTreatment), VATRate: vatRate, VATRateSet: vatRate != "",
		Subtotal: totals.Subtotal.String(), TaxableBase: totals.Base.String(), VAT: totals.VAT.String(), Gross: totals.Gross.String(),
	}
}

func fromAdjustmentLineTotals(totals sales.LineTotals) adjustmentLineTotalsJSON {
	return adjustmentLineTotalsJSON{
		Subtotal: totals.Subtotal.String(), Discount: totals.Discount.String(), TaxableBase: totals.Base.String(),
		VAT: totals.VAT.String(), Gross: totals.Gross.String(),
	}
}
