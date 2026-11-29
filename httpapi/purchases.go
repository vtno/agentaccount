package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"agentaccount/accounting"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/purchase"
	"agentaccount/tax"
)

type purchaseDraftJSON struct {
	Supplier        supplierJSON `json:"supplier"`
	Buyer           string       `json:"buyer"`
	DocumentDate    string       `json:"document_date"`
	DueDate         string       `json:"due_date"`
	CreditDays      int          `json:"credit_days"`
	CreditDaysText  string       `json:"-"`
	Project         string       `json:"project"`
	Reference       string       `json:"reference"`
	Remarks         string       `json:"remarks"`
	InternalNotes   string       `json:"internal_notes"`
	Warehouse       string       `json:"warehouse"`
	WithholdingRate string       `json:"withholding_rate"`
	Lines           []lineJSON   `json:"lines"`
}

type purchaseDraftDecodeJSON struct {
	Supplier        json.RawMessage `json:"supplier"`
	Buyer           json.RawMessage `json:"buyer"`
	DocumentDate    json.RawMessage `json:"document_date"`
	DueDate         json.RawMessage `json:"due_date"`
	CreditDays      json.RawMessage `json:"credit_days"`
	Project         json.RawMessage `json:"project"`
	Reference       json.RawMessage `json:"reference"`
	Remarks         json.RawMessage `json:"remarks"`
	InternalNotes   json.RawMessage `json:"internal_notes"`
	Warehouse       json.RawMessage `json:"warehouse"`
	WithholdingRate json.RawMessage `json:"withholding_rate"`
	Lines           json.RawMessage `json:"lines"`
}

type purchaseUpdateDecodeJSON struct {
	ExpectedVersion json.RawMessage `json:"expected_version"`
	purchaseDraftDecodeJSON
}

type purchaseIssueDecodeJSON struct {
	ExpectedVersion json.RawMessage `json:"expected_version"`
	Number          json.RawMessage `json:"number"`
	Reason          json.RawMessage `json:"reason"`
}

type purchaseTransitionDecodeJSON struct {
	ExpectedVersion json.RawMessage `json:"expected_version"`
	Reason          json.RawMessage `json:"reason"`
}

type purchaseReceiptDecodeJSON struct {
	ExpectedVersion json.RawMessage `json:"expected_version"`
	ReceiptDate     json.RawMessage `json:"receipt_date"`
	Warehouse       json.RawMessage `json:"warehouse"`
	Note            json.RawMessage `json:"note"`
	Lines           json.RawMessage `json:"lines"`
}

type purchaseReceiptLineDecodeJSON struct {
	LineNumber json.RawMessage `json:"line_number"`
	Quantity   json.RawMessage `json:"quantity"`
	Warehouse  json.RawMessage `json:"warehouse"`
}

type purchaseReceiptInputJSON struct {
	ReceiptDate string                 `json:"receipt_date"`
	Warehouse   string                 `json:"warehouse"`
	Note        string                 `json:"note"`
	Lines       []goodsReceiptLineJSON `json:"lines"`
}

type remainingQuantityJSON struct {
	LineNumber int    `json:"line_number"`
	Quantity   string `json:"quantity"`
}

type purchaseIssuerJSON struct {
	LegalName        string `json:"legal_name"`
	Address          string `json:"address"`
	TaxID            string `json:"tax_id"`
	Branch           string `json:"branch"`
	OutputLanguage   string `json:"output_language"`
	IncludeSignature bool   `json:"include_signature"`
	IncludeStamp     bool   `json:"include_stamp"`
}

type goodsReceiptLineJSON struct {
	LineNumber int    `json:"line_number"`
	Quantity   string `json:"quantity"`
	Warehouse  string `json:"warehouse"`
}

type goodsReceiptJSON struct {
	ID              string                 `json:"id"`
	CompanyID       string                 `json:"company_id"`
	PurchaseOrderID string                 `json:"purchase_order_id"`
	Version         uint64                 `json:"version"`
	Status          string                 `json:"status"`
	Supplier        supplierJSON           `json:"supplier"`
	ReceiptDate     string                 `json:"receipt_date"`
	Warehouse       string                 `json:"warehouse"`
	Note            string                 `json:"note"`
	Lines           []goodsReceiptLineJSON `json:"lines"`
	CreatedBy       string                 `json:"created_by"`
	CreatedAt       string                 `json:"created_at"`
	UpdatedAt       string                 `json:"updated_at"`
}

type purchaseOrderJSON struct {
	ID              string             `json:"id"`
	CompanyID       string             `json:"company_id"`
	Number          string             `json:"number"`
	Version         uint64             `json:"version"`
	Status          string             `json:"status"`
	Issuer          purchaseIssuerJSON `json:"issuer"`
	Supplier        supplierJSON       `json:"supplier"`
	Buyer           string             `json:"buyer"`
	DocumentDate    string             `json:"document_date"`
	DueDate         string             `json:"due_date"`
	CreditDays      int                `json:"credit_days"`
	Project         string             `json:"project"`
	Reference       string             `json:"reference"`
	Remarks         string             `json:"remarks"`
	InternalNotes   string             `json:"internal_notes"`
	Warehouse       string             `json:"warehouse"`
	WithholdingRate string             `json:"withholding_rate"`
	RoundingPolicy  string             `json:"rounding_policy"`
	Lines           []lineJSON         `json:"lines"`
	Totals          totalsJSON         `json:"totals"`
	Receipts        []goodsReceiptJSON `json:"receipts"`
	CreatedBy       string             `json:"created_by"`
	CreatedAt       string             `json:"created_at"`
	UpdatedAt       string             `json:"updated_at"`
	IssuedBy        string             `json:"issued_by,omitempty"`
	IssuedAt        string             `json:"issued_at,omitempty"`
	ClosedBy        string             `json:"closed_by,omitempty"`
	ClosedAt        string             `json:"closed_at,omitempty"`
	CloseReason     string             `json:"close_reason,omitempty"`
	VoidedBy        string             `json:"voided_by,omitempty"`
	VoidedAt        string             `json:"voided_at,omitempty"`
	VoidReason      string             `json:"void_reason,omitempty"`
	WebURL          string             `json:"web_url"`
	NextActions     []actionJSON       `json:"next_actions"`
}

type purchaseTotalsJSON struct {
	Count int `json:"count"`
	totalsJSON
}

func (s *Server) apiPurchaseOrders(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	switch r.Method {
	case http.MethodPost:
		s.apiCreatePurchase(w, r, actor)
	case http.MethodGet:
		s.apiListPurchases(w, r, actor)
	default:
		w.Header().Set("Allow", "GET, POST")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
	}
}

func (s *Server) apiCreatePurchase(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	input, err := decodePurchaseDraft(r)
	if err != nil {
		s.writePurchaseDecodeError(w, r, actor, "", err)
		return
	}
	draft, err := toPurchaseDraft(input)
	if err == nil {
		var record purchase.Order
		record, err = s.purchases.Create(r.Context(), actor, draft, r.Header.Get("Idempotency-Key"))
		if err == nil {
			writeJSON(w, http.StatusCreated, map[string]any{"purchase_order": fromPurchase(record, actor)})
			return
		}
	}
	s.writeServiceError(w, r, actor, "", err)
}

func (s *Server) apiListPurchases(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	filter, err := parsePurchaseFilter(r)
	if err == nil {
		var page accounting.PurchasePage
		page, err = s.purchases.List(r.Context(), actor, filter)
		if err == nil {
			result := make([]purchaseOrderJSON, len(page.Orders))
			for i, record := range page.Orders {
				result[i] = fromPurchase(record, actor)
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"purchase_orders": result, "totals": fromPurchaseTotals(page.Totals), "count": len(result), "total": page.Total,
				"page": page.Page, "page_size": page.PageSize, "total_pages": page.TotalPages, "sort": filter.Sort,
			})
			return
		}
	}
	s.writeServiceError(w, r, actor, "", err)
}

func (s *Server) apiPurchaseOrder(w http.ResponseWriter, r *http.Request, actor party.Actor, remainder string) {
	parts := strings.Split(strings.Trim(remainder, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, r, http.StatusNotFound, "not_found", "API endpoint not found.", nil)
		return
	}
	id := parts[0]
	if len(parts) == 2 && parts[1] == "pdf" && s.purchasePDFs != nil {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
			return
		}
		s.apiPurchasePDF(w, r, actor, id)
		return
	}
	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			record, err := s.purchases.Get(r.Context(), actor, id)
			if err != nil {
				s.writeServiceError(w, r, actor, id, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"purchase_order": fromPurchase(record, actor)})
		case http.MethodPatch:
			s.apiUpdatePurchase(w, r, actor, id)
		default:
			w.Header().Set("Allow", "GET, PATCH")
			writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
		}
		return
	}
	if len(parts) == 2 && r.Method == http.MethodPost {
		switch parts[1] {
		case "issue":
			s.apiIssuePurchase(w, r, actor, id)
		case "close":
			s.apiClosePurchase(w, r, actor, id)
		case "void":
			s.apiVoidPurchase(w, r, actor, id)
		case "receipts":
			s.apiReceivePurchase(w, r, actor, id)
		default:
			writeError(w, r, http.StatusNotFound, "not_found", "API endpoint not found.", nil)
		}
		return
	}
	writeError(w, r, http.StatusNotFound, "not_found", "API endpoint not found.", nil)
}

func (s *Server) apiUpdatePurchase(w http.ResponseWriter, r *http.Request, actor party.Actor, id string) {
	input, expectedVersion, err := decodePurchaseUpdate(r)
	if err != nil {
		s.writePurchaseDecodeError(w, r, actor, id, err)
		return
	}
	draft, err := toPurchaseDraft(input)
	if err == nil {
		var record purchase.Order
		record, err = s.purchases.Update(r.Context(), actor, id, expectedVersion, draft, r.Header.Get("Idempotency-Key"))
		if err == nil {
			writeJSON(w, http.StatusOK, map[string]any{"purchase_order": fromPurchase(record, actor)})
			return
		}
	}
	s.writeServiceError(w, r, actor, id, err)
}

func (s *Server) apiIssuePurchase(w http.ResponseWriter, r *http.Request, actor party.Actor, id string) {
	expectedVersion, number, reason, err := decodePurchaseIssue(r)
	if err != nil {
		s.writePurchaseDecodeError(w, r, actor, id, err)
		return
	}
	record, err := s.purchases.Issue(r.Context(), actor, id, expectedVersion, number, reason, r.Header.Get("Idempotency-Key"))
	if err != nil {
		s.writeServiceError(w, r, actor, id, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"purchase_order": fromPurchase(record, actor)})
}

func (s *Server) apiClosePurchase(w http.ResponseWriter, r *http.Request, actor party.Actor, id string) {
	expectedVersion, reason, err := decodePurchaseTransition(r)
	if err != nil {
		s.writePurchaseDecodeError(w, r, actor, id, err)
		return
	}
	record, err := s.purchases.Close(r.Context(), actor, id, expectedVersion, reason, r.Header.Get("Idempotency-Key"))
	if err != nil {
		s.writeServiceError(w, r, actor, id, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"purchase_order": fromPurchase(record, actor)})
}

func (s *Server) apiVoidPurchase(w http.ResponseWriter, r *http.Request, actor party.Actor, id string) {
	expectedVersion, reason, err := decodePurchaseTransition(r)
	if err != nil {
		s.writePurchaseDecodeError(w, r, actor, id, err)
		return
	}
	record, err := s.purchases.Void(r.Context(), actor, id, expectedVersion, reason, r.Header.Get("Idempotency-Key"))
	if err != nil {
		s.writeServiceError(w, r, actor, id, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"purchase_order": fromPurchase(record, actor)})
}

func (s *Server) apiReceivePurchase(w http.ResponseWriter, r *http.Request, actor party.Actor, id string) {
	input, expectedVersion, err := decodePurchaseReceipt(r)
	if err != nil {
		s.writePurchaseDecodeError(w, r, actor, id, err)
		return
	}
	command, err := toPurchaseReceipt(input)
	if err == nil {
		var result accounting.ReceiveResult
		result, err = s.purchases.Receive(r.Context(), actor, id, expectedVersion, command, r.Header.Get("Idempotency-Key"))
		if err == nil {
			var remaining map[int]money.Decimal
			remaining, err = result.Order.RemainingQuantities()
			if err == nil {
				quantities := make([]remainingQuantityJSON, len(result.Order.Lines))
				for i, line := range result.Order.Lines {
					quantities[i] = remainingQuantityJSON{LineNumber: line.Number, Quantity: remaining[line.Number].String()}
				}
				writeJSON(w, http.StatusCreated, map[string]any{
					"goods_receipt":  fromGoodsReceipts([]purchase.GoodsReceipt{result.Receipt})[0],
					"purchase_order": fromPurchase(result.Order, actor), "remaining_quantities": quantities,
				})
				return
			}
		}
	}
	s.writeServiceError(w, r, actor, id, err)
}

func decodePurchaseIssue(r *http.Request) (uint64, string, string, error) {
	var input purchaseIssueDecodeJSON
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
		if err := decodePurchaseValue(field.raw, -1, field.name, field.target); err != nil {
			return 0, "", "", err
		}
	}
	return expectedVersion, number, reason, nil
}

func decodePurchaseTransition(r *http.Request) (uint64, string, error) {
	var input purchaseTransitionDecodeJSON
	if err := decodeJSON(r, &input); err != nil {
		return 0, "", err
	}
	var expectedVersion uint64
	var reason string
	for _, field := range []struct {
		name   string
		raw    json.RawMessage
		target any
	}{
		{"expected_version", input.ExpectedVersion, &expectedVersion},
		{"reason", input.Reason, &reason},
	} {
		if err := decodePurchaseValue(field.raw, -1, field.name, field.target); err != nil {
			return 0, "", err
		}
	}
	return expectedVersion, reason, nil
}

func decodePurchaseReceipt(r *http.Request) (purchaseReceiptInputJSON, uint64, error) {
	var input purchaseReceiptDecodeJSON
	if err := decodeJSON(r, &input); err != nil {
		return purchaseReceiptInputJSON{}, 0, err
	}
	var result purchaseReceiptInputJSON
	var expectedVersion uint64
	for _, field := range []struct {
		name   string
		raw    json.RawMessage
		target any
	}{
		{"expected_version", input.ExpectedVersion, &expectedVersion},
		{"receipt_date", input.ReceiptDate, &result.ReceiptDate},
		{"warehouse", input.Warehouse, &result.Warehouse},
		{"note", input.Note, &result.Note},
	} {
		if err := decodePurchaseValue(field.raw, -1, field.name, field.target); err != nil {
			return purchaseReceiptInputJSON{}, 0, err
		}
	}
	var lines []json.RawMessage
	if err := decodePurchaseValue(input.Lines, -1, "lines", &lines); err != nil {
		return purchaseReceiptInputJSON{}, 0, err
	}
	result.Lines = make([]goodsReceiptLineJSON, len(lines))
	for i := range lines {
		var line purchaseReceiptLineDecodeJSON
		if err := decodePurchaseValue(lines[i], i, "", &line); err != nil {
			return purchaseReceiptInputJSON{}, 0, err
		}
		for _, field := range []struct {
			name   string
			raw    json.RawMessage
			target any
		}{
			{"line_number", line.LineNumber, &result.Lines[i].LineNumber},
			{"quantity", line.Quantity, &result.Lines[i].Quantity},
			{"warehouse", line.Warehouse, &result.Lines[i].Warehouse},
		} {
			if err := decodePurchaseValue(field.raw, i, field.name, field.target); err != nil {
				return purchaseReceiptInputJSON{}, 0, err
			}
		}
	}
	return result, expectedVersion, nil
}

func toPurchaseReceipt(input purchaseReceiptInputJSON) (purchase.ReceiptInput, error) {
	receiptDate, err := parsePurchaseDate("receipt_date", input.ReceiptDate)
	if err != nil {
		return purchase.ReceiptInput{}, err
	}
	result := purchase.ReceiptInput{
		ReceiptDate: receiptDate, Warehouse: input.Warehouse, Note: input.Note, Lines: make([]purchase.GoodsReceiptLine, len(input.Lines)),
	}
	for i, line := range input.Lines {
		quantity := money.Decimal{}
		if line.Quantity != "" {
			quantity, err = money.ParseDecimal(line.Quantity)
			if err != nil {
				return purchase.ReceiptInput{}, purchase.NewValidationError(i, "quantity", err)
			}
		}
		result.Lines[i] = purchase.GoodsReceiptLine{LineNumber: line.LineNumber, Quantity: quantity, Warehouse: line.Warehouse}
	}
	return result, nil
}

func decodePurchaseDraft(r *http.Request) (purchaseDraftJSON, error) {
	var input purchaseDraftDecodeJSON
	if err := decodeJSON(r, &input); err != nil {
		return purchaseDraftJSON{}, err
	}
	return decodePurchaseDraftFields(input)
}

func decodePurchaseUpdate(r *http.Request) (purchaseDraftJSON, uint64, error) {
	var input purchaseUpdateDecodeJSON
	if err := decodeJSON(r, &input); err != nil {
		return purchaseDraftJSON{}, 0, err
	}
	var expectedVersion uint64
	if err := decodePurchaseValue(input.ExpectedVersion, -1, "expected_version", &expectedVersion); err != nil {
		return purchaseDraftJSON{}, 0, err
	}
	draft, err := decodePurchaseDraftFields(input.purchaseDraftDecodeJSON)
	return draft, expectedVersion, err
}

func decodePurchaseDraftFields(input purchaseDraftDecodeJSON) (purchaseDraftJSON, error) {
	var result purchaseDraftJSON
	for _, field := range []struct {
		name   string
		raw    json.RawMessage
		target any
	}{
		{"buyer", input.Buyer, &result.Buyer},
		{"document_date", input.DocumentDate, &result.DocumentDate},
		{"due_date", input.DueDate, &result.DueDate},
		{"credit_days", input.CreditDays, &result.CreditDays},
		{"project", input.Project, &result.Project},
		{"reference", input.Reference, &result.Reference},
		{"remarks", input.Remarks, &result.Remarks},
		{"internal_notes", input.InternalNotes, &result.InternalNotes},
		{"warehouse", input.Warehouse, &result.Warehouse},
		{"withholding_rate", input.WithholdingRate, &result.WithholdingRate},
	} {
		if err := decodePurchaseValue(field.raw, -1, field.name, field.target); err != nil {
			return purchaseDraftJSON{}, err
		}
	}
	if err := decodePurchaseValue(input.Supplier, -1, "supplier", &result.Supplier); err != nil {
		return purchaseDraftJSON{}, err
	}
	var lines []json.RawMessage
	if err := decodePurchaseValue(input.Lines, -1, "lines", &lines); err != nil {
		return purchaseDraftJSON{}, err
	}
	result.Lines = make([]lineJSON, len(lines))
	for i := range lines {
		if err := decodePurchaseValue(lines[i], i, "", &result.Lines[i]); err != nil {
			return purchaseDraftJSON{}, err
		}
	}
	return result, nil
}

func decodePurchaseValue(raw json.RawMessage, line int, path string, target any) error {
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
			return purchase.NewValidationError(line, field, fmt.Errorf("%w: must be %s", purchase.ErrInvalid, purchaseJSONKind(typeError.Type)))
		}
		return err
	}
	return nil
}

func purchaseJSONKind(value reflect.Type) string {
	if value == nil {
		return "a different JSON value type"
	}
	switch value.Kind() {
	case reflect.String:
		return "a string"
	case reflect.Bool:
		return "a boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "an integer"
	case reflect.Struct, reflect.Map:
		return "an object"
	case reflect.Slice, reflect.Array:
		return "an array"
	default:
		return "a different JSON value type"
	}
}

func (s *Server) writePurchaseDecodeError(w http.ResponseWriter, r *http.Request, actor party.Actor, id string, err error) {
	if errors.Is(err, purchase.ErrInvalid) {
		s.writeServiceError(w, r, actor, id, err)
		return
	}
	writeError(w, r, http.StatusBadRequest, "invalid_json", err.Error(), nil)
}

func toPurchaseDraft(input purchaseDraftJSON) (purchase.Draft, error) {
	documentDate, err := parsePurchaseDate("document_date", input.DocumentDate)
	if err != nil {
		return purchase.Draft{}, err
	}
	dueDate, err := parsePurchaseDate("due_date", input.DueDate)
	if err != nil {
		return purchase.Draft{}, err
	}
	withholdingRate := tax.Rate(0)
	if input.WithholdingRate != "" {
		withholdingRate, err = tax.ParseRate(input.WithholdingRate)
		if err != nil {
			return purchase.Draft{}, purchase.NewValidationError(-1, "withholding_rate", err)
		}
	}
	result := purchase.Draft{
		Supplier: party.SupplierSnapshot{
			SupplierID: input.Supplier.SupplierID, LegalName: input.Supplier.LegalName, TaxID: input.Supplier.TaxID,
			Branch: input.Supplier.Branch, Address: input.Supplier.Address,
		},
		Buyer: input.Buyer, DocumentDate: documentDate, DueDate: dueDate, CreditDays: input.CreditDays,
		Project: input.Project, Reference: input.Reference, Remarks: input.Remarks, InternalNotes: input.InternalNotes,
		Warehouse: input.Warehouse, WithholdingRate: withholdingRate, Lines: make([]purchase.Line, 0, len(input.Lines)),
	}
	for i, inputLine := range input.Lines {
		quantity := money.Decimal{}
		if inputLine.Quantity != "" {
			quantity, err = money.ParseDecimal(inputLine.Quantity)
			if err != nil {
				return purchase.Draft{}, purchase.NewValidationError(i, "quantity", err)
			}
		}
		unitPrice := money.THB(0)
		unitPriceSet := strings.TrimSpace(inputLine.UnitPrice) != ""
		if unitPriceSet {
			unitPrice, err = money.Parse(inputLine.UnitPrice)
			if err != nil {
				return purchase.Draft{}, purchase.NewValidationError(i, "unit_price", err)
			}
		}
		discount := money.THB(0)
		if inputLine.Discount != "" {
			discount, err = money.Parse(inputLine.Discount)
			if err != nil {
				return purchase.Draft{}, purchase.NewValidationError(i, "discount", err)
			}
		}
		vatRate := tax.Rate(0)
		vatRateSet := strings.TrimSpace(inputLine.VATRate) != ""
		if vatRateSet {
			vatRate, err = tax.ParseRate(inputLine.VATRate)
			if err != nil {
				return purchase.Draft{}, purchase.NewValidationError(i, "vat_rate", err)
			}
		}
		result.Lines = append(result.Lines, purchase.Line{
			Number: inputLine.Number, Description: inputLine.Description, CategoryCode: inputLine.CategoryCode,
			CategoryName: inputLine.CategoryName, Quantity: quantity, Unit: inputLine.Unit, UnitPrice: unitPrice,
			UnitPriceSet: unitPriceSet, Discount: discount, VATTreatment: tax.VATTreatment(inputLine.VATTreatment),
			VATRate: vatRate, VATRateSet: vatRateSet,
		})
	}
	return result, nil
}

func parsePurchaseDate(field, value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	date, err := time.Parse("2006-01-02", value)
	if err != nil {
		return time.Time{}, purchase.NewValidationError(-1, field, fmt.Errorf("%w: must be YYYY-MM-DD", purchase.ErrInvalid))
	}
	return date, nil
}

func fromPurchase(record purchase.Order, actor party.Actor) purchaseOrderJSON {
	lineTotals, _ := record.LineTotals()
	totals, _ := record.Totals()
	lines := make([]lineJSON, len(record.Lines))
	for i, line := range record.Lines {
		unitPrice, vatRate := "", ""
		if line.UnitPriceSet || line.UnitPrice != 0 {
			unitPrice = line.UnitPrice.String()
		}
		if line.VATRateSet || line.VATRate != 0 {
			vatRate = line.VATRate.String()
		}
		lines[i] = lineJSON{
			Number: line.Number, Description: line.Description, CategoryCode: line.CategoryCode, CategoryName: line.CategoryName,
			Quantity: line.Quantity.String(), Unit: line.Unit, UnitPrice: unitPrice, UnitPriceSet: unitPrice != "",
			Discount: line.Discount.String(), VATTreatment: string(line.VATTreatment), VATRate: vatRate, VATRateSet: vatRate != "",
			Subtotal: lineTotals[i].Subtotal.String(), TaxableBase: lineTotals[i].Base.String(), VAT: lineTotals[i].VAT.String(), Gross: lineTotals[i].Gross.String(),
		}
	}
	return purchaseOrderJSON{
		ID: record.ID, CompanyID: record.CompanyID, Number: record.Number, Version: record.Version, Status: string(record.Status),
		Issuer: purchaseIssuerJSON{
			LegalName: record.Issuer.LegalName, Address: record.Issuer.Address, TaxID: record.Issuer.TaxID, Branch: record.Issuer.Branch,
			OutputLanguage: record.Issuer.Language, IncludeSignature: record.Issuer.IncludeSignature, IncludeStamp: record.Issuer.IncludeStamp,
		},
		Supplier: supplierJSON{
			SupplierID: record.Supplier.SupplierID, LegalName: record.Supplier.LegalName, TaxID: record.Supplier.TaxID,
			Branch: record.Supplier.Branch, Address: record.Supplier.Address,
		},
		Buyer: record.Buyer, DocumentDate: localDate(record.DocumentDate), DueDate: localDate(record.DueDate), CreditDays: record.CreditDays,
		Project: record.Project, Reference: record.Reference, Remarks: record.Remarks, InternalNotes: record.InternalNotes,
		Warehouse: record.Warehouse, WithholdingRate: record.WithholdingRate.String(), RoundingPolicy: record.RoundingPolicy,
		Lines: lines, Totals: fromTotals(totals), Receipts: fromGoodsReceipts(record.Receipts),
		CreatedBy: record.CreatedBy, CreatedAt: timestamp(record.CreatedAt), UpdatedAt: timestamp(record.UpdatedAt),
		IssuedBy: record.IssuedBy, IssuedAt: timestamp(record.IssuedAt), ClosedBy: record.ClosedBy, ClosedAt: timestamp(record.ClosedAt),
		CloseReason: record.CloseReason, VoidedBy: record.VoidedBy, VoidedAt: timestamp(record.VoidedAt), VoidReason: record.VoidReason,
		WebURL: "/purchases/" + record.ID, NextActions: nextPurchaseActions(record, actor),
	}
}

func fromGoodsReceipts(receipts []purchase.GoodsReceipt) []goodsReceiptJSON {
	result := make([]goodsReceiptJSON, len(receipts))
	for i, receipt := range receipts {
		lines := make([]goodsReceiptLineJSON, len(receipt.Lines))
		for j, line := range receipt.Lines {
			lines[j] = goodsReceiptLineJSON{LineNumber: line.LineNumber, Quantity: line.Quantity.String(), Warehouse: line.Warehouse}
		}
		result[i] = goodsReceiptJSON{
			ID: receipt.ID, CompanyID: receipt.CompanyID, PurchaseOrderID: receipt.PurchaseOrderID, Version: receipt.Version,
			Status: string(receipt.Status), Supplier: supplierJSON{
				SupplierID: receipt.Supplier.SupplierID, LegalName: receipt.Supplier.LegalName, TaxID: receipt.Supplier.TaxID,
				Branch: receipt.Supplier.Branch, Address: receipt.Supplier.Address,
			},
			ReceiptDate: localDate(receipt.ReceiptDate), Warehouse: receipt.Warehouse, Note: receipt.Note, Lines: lines,
			CreatedBy: receipt.CreatedBy, CreatedAt: timestamp(receipt.CreatedAt), UpdatedAt: timestamp(receipt.UpdatedAt),
		}
	}
	return result
}

func fromPurchaseTotals(totals accounting.PurchaseTotals) purchaseTotalsJSON {
	return purchaseTotalsJSON{Count: totals.Count, totalsJSON: fromTotals(totals.Totals)}
}

func nextPurchaseActions(record purchase.Order, actor party.Actor) []actionJSON {
	result := []actionJSON{}
	add := func(action, method, suffix string) {
		result = append(result, actionJSON{
			Action: action, Method: method, Href: "/api/v1/purchase-orders/" + record.ID + suffix, ExpectedVersion: record.Version,
		})
	}
	switch record.Status {
	case purchase.StatusDraft:
		if actor.CanPrepare() {
			add("update", http.MethodPatch, "")
			if record.CanIssue() {
				add("issue", http.MethodPost, "/issue")
			}
		}
	case purchase.StatusIssued:
		if actor.CanApprove() {
			add("close", http.MethodPost, "/close")
			add("void", http.MethodPost, "/void")
		}
		if actor.CanPrepare() && record.CanReceive() {
			add("receive", http.MethodPost, "/receipts")
		}
	}
	return result
}

func parsePurchaseFilter(r *http.Request) (accounting.PurchaseFilter, error) {
	from, to, err := parseDates(r)
	if err != nil {
		field := "from"
		if strings.Contains(err.Error(), "to must") {
			field = "to"
		}
		return accounting.PurchaseFilter{}, purchase.NewValidationError(-1, field, fmt.Errorf("%w: %v", purchase.ErrInvalid, err))
	}
	filter := accounting.PurchaseFilter{
		Query: r.URL.Query().Get("q"), Party: r.URL.Query().Get("party"), Project: r.URL.Query().Get("project"),
		From: from, To: to, Sort: r.URL.Query().Get("sort"), Page: 1, PageSize: 20,
	}
	if filter.Sort == "" {
		filter.Sort = "document_date_desc"
	}
	validSorts := map[string]bool{
		"document_date_desc": true, "document_date_asc": true, "supplier_asc": true, "gross_asc": true, "gross_desc": true,
	}
	if !validSorts[filter.Sort] {
		return accounting.PurchaseFilter{}, purchase.NewValidationError(-1, "sort", errors.New("invalid purchase order sort"))
	}
	for name, destination := range map[string]*int{"page": &filter.Page, "page_size": &filter.PageSize} {
		if value := r.URL.Query().Get(name); value != "" {
			parsed, err := strconv.Atoi(value)
			if err != nil || parsed < 1 {
				return accounting.PurchaseFilter{}, purchase.NewValidationError(-1, name, errors.New("must be a positive integer"))
			}
			*destination = parsed
		}
	}
	if filter.PageSize > 100 {
		return accounting.PurchaseFilter{}, purchase.NewValidationError(-1, "page_size", errors.New("must not exceed 100"))
	}
	if value := r.URL.Query().Get("status"); value != "" {
		status := purchase.Status(value)
		if !status.Valid() {
			return accounting.PurchaseFilter{}, purchase.NewValidationError(-1, "status", errors.New("must be draft, issued, closed, or void"))
		}
		filter.Status = &status
	}
	return filter, nil
}
