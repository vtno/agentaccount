package httpapi

import (
	"fmt"
	"strings"
	"time"

	"agentaccount/accounting"
	"agentaccount/expense"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/tax"
)

type supplierJSON struct {
	SupplierID string `json:"supplier_id"`
	LegalName  string `json:"legal_name"`
	TaxID      string `json:"tax_id"`
	Branch     string `json:"branch"`
	Address    string `json:"address"`
}

type lineJSON struct {
	Number       int    `json:"number"`
	Description  string `json:"description"`
	CategoryCode string `json:"category_code"`
	CategoryName string `json:"category_name"`
	Quantity     string `json:"quantity"`
	Unit         string `json:"unit"`
	UnitPrice    string `json:"unit_price"`
	UnitPriceSet bool   `json:"unit_price_set"`
	Discount     string `json:"discount"`
	VATTreatment string `json:"vat_treatment"`
	VATRate      string `json:"vat_rate"`
	VATRateSet   bool   `json:"vat_rate_set"`
	Subtotal     string `json:"subtotal,omitempty"`
	TaxableBase  string `json:"taxable_base,omitempty"`
	VAT          string `json:"vat,omitempty"`
	Gross        string `json:"gross,omitempty"`

	CategoryOptions []selectOption `json:"-"`
}

type draftJSON struct {
	Supplier               supplierJSON `json:"supplier"`
	PurchaseOrderID        string       `json:"purchase_order_id"`
	DocumentDate           string       `json:"document_date"`
	SupplierDocumentNumber string       `json:"supplier_document_number"`
	Project                string       `json:"project"`
	Reference              string       `json:"reference"`
	Remarks                string       `json:"remarks"`
	InternalNotes          string       `json:"internal_notes"`
	WithholdingRate        string       `json:"withholding_rate"`
	Lines                  []lineJSON   `json:"lines"`
}

type totalsJSON struct {
	Subtotal    string `json:"subtotal"`
	Discount    string `json:"discount"`
	TaxableBase string `json:"taxable_base"`
	VAT         string `json:"vat"`
	Gross       string `json:"gross"`
	Withholding string `json:"withholding"`
	Net         string `json:"net"`
	Currency    string `json:"currency"`
}

type actionJSON struct {
	Action          string `json:"action"`
	Method          string `json:"method"`
	Href            string `json:"href"`
	ExpectedVersion uint64 `json:"expected_version,omitempty"`
}

type expenseJSON struct {
	ID                     string       `json:"id"`
	Version                uint64       `json:"version"`
	Status                 string       `json:"status"`
	Supplier               supplierJSON `json:"supplier"`
	PurchaseOrderID        string       `json:"purchase_order_id"`
	PurchaseOrderURL       string       `json:"purchase_order_url,omitempty"`
	DocumentDate           string       `json:"document_date"`
	SupplierDocumentNumber string       `json:"supplier_document_number"`
	Project                string       `json:"project,omitempty"`
	Reference              string       `json:"reference,omitempty"`
	Remarks                string       `json:"remarks,omitempty"`
	InternalNotes          string       `json:"internal_notes,omitempty"`
	WithholdingRate        string       `json:"withholding_rate"`
	RoundingPolicy         string       `json:"rounding_policy"`
	Lines                  []lineJSON   `json:"lines"`
	Totals                 totalsJSON   `json:"totals"`
	CreatedBy              string       `json:"created_by"`
	CreatedAt              string       `json:"created_at"`
	UpdatedAt              string       `json:"updated_at"`
	SubmittedBy            string       `json:"submitted_by,omitempty"`
	SubmittedAt            string       `json:"submitted_at,omitempty"`
	ApprovedBy             string       `json:"approved_by,omitempty"`
	ApprovedAt             string       `json:"approved_at,omitempty"`
	RejectedBy             string       `json:"rejected_by,omitempty"`
	RejectedAt             string       `json:"rejected_at,omitempty"`
	RejectionReason        string       `json:"rejection_reason,omitempty"`
	WebURL                 string       `json:"web_url"`
	NextActions            []actionJSON `json:"next_actions"`
}

type auditJSON struct {
	ID          string `json:"id"`
	Action      string `json:"action"`
	ActorUserID string `json:"actor_user_id"`
	AgentID     string `json:"agent_id,omitempty"`
	RequestID   string `json:"request_id,omitempty"`
	Reason      string `json:"reason,omitempty"`
	Before      any    `json:"before"`
	After       any    `json:"after"`
	OccurredAt  string `json:"occurred_at"`
}

func toDraft(input draftJSON) (expense.Draft, error) {
	documentDate, err := time.Parse("2006-01-02", input.DocumentDate)
	if input.DocumentDate != "" && err != nil {
		return expense.Draft{}, expense.NewValidationError(-1, "document_date", fmt.Errorf("%w: must be YYYY-MM-DD", expense.ErrInvalid))
	}
	withholdingRate := tax.Rate(0)
	if input.WithholdingRate != "" {
		withholdingRate, err = tax.ParseRate(input.WithholdingRate)
		if err != nil {
			return expense.Draft{}, expense.NewValidationError(-1, "withholding_rate", err)
		}
	}
	result := expense.Draft{
		Supplier:        party.SupplierSnapshot{SupplierID: input.Supplier.SupplierID, LegalName: input.Supplier.LegalName, TaxID: input.Supplier.TaxID, Branch: input.Supplier.Branch, Address: input.Supplier.Address},
		PurchaseOrderID: input.PurchaseOrderID,
		DocumentDate:    documentDate, SupplierDocumentNumber: input.SupplierDocumentNumber, Project: input.Project,
		Reference: input.Reference, Remarks: input.Remarks, InternalNotes: input.InternalNotes, WithholdingRate: withholdingRate,
	}
	for i, inputLine := range input.Lines {
		quantity := money.Decimal{}
		var err error
		if inputLine.Quantity != "" {
			quantity, err = money.ParseDecimal(inputLine.Quantity)
			if err != nil {
				return expense.Draft{}, expense.NewValidationError(i, "quantity", err)
			}
		}
		unitPrice := money.THB(0)
		unitPriceSet := strings.TrimSpace(inputLine.UnitPrice) != ""
		if unitPriceSet {
			unitPrice, err = money.Parse(inputLine.UnitPrice)
			if err != nil {
				return expense.Draft{}, expense.NewValidationError(i, "unit_price", err)
			}
		}
		discount := money.THB(0)
		if inputLine.Discount != "" {
			discount, err = money.Parse(inputLine.Discount)
			if err != nil {
				return expense.Draft{}, expense.NewValidationError(i, "discount", err)
			}
		}
		vatRate := tax.Rate(0)
		vatRateSet := strings.TrimSpace(inputLine.VATRate) != ""
		if vatRateSet {
			vatRate, err = tax.ParseRate(inputLine.VATRate)
			if err != nil {
				return expense.Draft{}, expense.NewValidationError(i, "vat_rate", err)
			}
		}
		result.Lines = append(result.Lines, expense.Line{Number: inputLine.Number, Description: inputLine.Description, CategoryCode: inputLine.CategoryCode,
			CategoryName: inputLine.CategoryName, Quantity: quantity, Unit: inputLine.Unit, UnitPrice: unitPrice, UnitPriceSet: unitPriceSet, Discount: discount,
			VATTreatment: tax.VATTreatment(inputLine.VATTreatment), VATRate: vatRate, VATRateSet: vatRateSet})
	}
	return result, nil
}

func fromExpense(record expense.Expense, actor party.Actor) expenseJSON {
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
		lines[i] = lineJSON{Number: line.Number, Description: line.Description, CategoryCode: line.CategoryCode, CategoryName: line.CategoryName,
			Quantity: line.Quantity.String(), Unit: line.Unit, UnitPrice: unitPrice, UnitPriceSet: unitPrice != "", Discount: line.Discount.String(),
			VATTreatment: string(line.VATTreatment), VATRate: vatRate, VATRateSet: vatRate != "", Subtotal: lineTotals[i].Subtotal.String(),
			TaxableBase: lineTotals[i].Base.String(), VAT: lineTotals[i].VAT.String(), Gross: lineTotals[i].Gross.String()}
	}
	purchaseOrderURL := ""
	if record.PurchaseOrderID != "" {
		purchaseOrderURL = "/purchases/" + record.PurchaseOrderID
	}
	return expenseJSON{
		ID: record.ID, Version: record.Version, Status: string(record.Status),
		Supplier:        supplierJSON{SupplierID: record.Supplier.SupplierID, LegalName: record.Supplier.LegalName, TaxID: record.Supplier.TaxID, Branch: record.Supplier.Branch, Address: record.Supplier.Address},
		PurchaseOrderID: record.PurchaseOrderID, PurchaseOrderURL: purchaseOrderURL,
		DocumentDate: localDate(record.DocumentDate), SupplierDocumentNumber: record.SupplierDocumentNumber,
		Project: record.Project, Reference: record.Reference, Remarks: record.Remarks, InternalNotes: record.InternalNotes,
		WithholdingRate: record.WithholdingRate.String(), RoundingPolicy: record.RoundingPolicy, Lines: lines, Totals: fromTotals(totals),
		CreatedBy: record.CreatedBy, CreatedAt: timestamp(record.CreatedAt), UpdatedAt: timestamp(record.UpdatedAt),
		SubmittedBy: record.SubmittedBy, SubmittedAt: timestamp(record.SubmittedAt), ApprovedBy: record.ApprovedBy, ApprovedAt: timestamp(record.ApprovedAt),
		RejectedBy: record.RejectedBy, RejectedAt: timestamp(record.RejectedAt), RejectionReason: record.RejectionReason,
		WebURL: "/expenses/" + record.ID, NextActions: nextActions(record, actor),
	}
}

func fromTotals(totals expense.Totals) totalsJSON {
	return totalsJSON{Subtotal: totals.Subtotal.String(), Discount: totals.Discount.String(), TaxableBase: totals.TaxableBase.String(), VAT: totals.VAT.String(), Gross: totals.Gross.String(), Withholding: totals.Withholding.String(), Net: totals.Net.String(), Currency: "THB"}
}

func nextActions(record expense.Expense, actor party.Actor) []actionJSON {
	result := []actionJSON{}
	add := func(action, method, suffix string) {
		result = append(result, actionJSON{Action: action, Method: method, Href: "/api/v1/expenses/" + record.ID + suffix, ExpectedVersion: record.Version})
	}
	switch record.Status {
	case expense.StatusDraft:
		if actor.CanPrepare() {
			add("update", "PATCH", "")
			add("link_purchase", "PUT", "/purchase-order")
			if record.PurchaseOrderID != "" {
				add("unlink_purchase", "PUT", "/purchase-order")
			}
			add("submit", "POST", "/submit")
		}
	case expense.StatusRejected:
		if actor.CanPrepare() {
			add("update", "PATCH", "")
			add("link_purchase", "PUT", "/purchase-order")
			if record.PurchaseOrderID != "" {
				add("unlink_purchase", "PUT", "/purchase-order")
			}
		}
	case expense.StatusSubmitted:
		if actor.CanApprove() {
			if actor.UserID != record.SubmittedBy && actor.UserID != record.CreatedBy {
				add("approve", "POST", "/approve")
			}
			add("reject", "POST", "/reject")
		}
	}
	return result
}

func localDate(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Format("2006-01-02")
}

func timestamp(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339Nano)
}

func fromAudit(events []accounting.AuditEvent) []auditJSON {
	result := make([]auditJSON, len(events))
	for i, event := range events {
		result[i] = auditJSON{ID: event.ID, Action: event.Action, ActorUserID: event.ActorUserID, AgentID: event.AgentID, RequestID: event.RequestID,
			Reason: event.Reason, Before: event.Before, After: event.After, OccurredAt: timestamp(event.OccurredAt)}
	}
	return result
}
