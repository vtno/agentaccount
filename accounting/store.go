package accounting

import (
	"context"
	"errors"
	"time"

	"agentaccount/document"
	"agentaccount/expense"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/sales"
)

var (
	ErrNotFound            = errors.New("record not found")
	ErrConflict            = errors.New("concurrent modification conflict")
	ErrIdempotencyConflict = errors.New("idempotency key was used for a different request")
)

type RegistryEntry struct {
	ID             string
	CompanyID      string
	RecordType     string
	RecordID       string
	DocumentNumber string
	Status         string
	OccurredOn     time.Time
	SourceRevision uint64
}

type MaterialState struct {
	CompanyProfile           *MaterialCompanyProfile       `json:"company_profile,omitempty"`
	Attachment               *MaterialAttachment           `json:"attachment,omitempty"`
	NumberingPolicy          *MaterialNumberingPolicy      `json:"numbering_policy,omitempty"`
	Status                   expense.Status                `json:"status"`
	DocumentType             string                        `json:"document_type,omitempty"`
	Version                  uint64                        `json:"version"`
	DocumentNumber           string                        `json:"document_number"`
	DocumentDate             string                        `json:"document_date"`
	Buyer                    string                        `json:"buyer"`
	DueDate                  string                        `json:"due_date"`
	CreditDays               int                           `json:"credit_days"`
	Warehouse                string                        `json:"warehouse"`
	Supplier                 MaterialSupplier              `json:"supplier"`
	Customer                 MaterialCustomer              `json:"customer,omitempty"`
	PurchaseOrderID          string                        `json:"purchase_order_id"`
	SourceQuotationID        string                        `json:"source_quotation_id,omitempty"`
	SourceInvoiceID          string                        `json:"source_invoice_id,omitempty"`
	SourceInvoiceNumber      string                        `json:"source_invoice_number,omitempty"`
	SourceInvoiceIssuedAt    string                        `json:"source_invoice_issued_at,omitempty"`
	SourceDocumentID         string                        `json:"source_document_id,omitempty"`
	SourceDocumentType       string                        `json:"source_document_type,omitempty"`
	SourceDocumentNumber     string                        `json:"source_document_number,omitempty"`
	SourceDocumentIssuedAt   string                        `json:"source_document_issued_at,omitempty"`
	AdjustmentReason         string                        `json:"adjustment_reason,omitempty"`
	AdjustmentSign           int                           `json:"adjustment_sign,omitempty"`
	AdjustmentOriginalTotals MaterialTotals                `json:"adjustment_original_totals,omitempty"`
	AdjustmentRevisedTotals  MaterialTotals                `json:"adjustment_revised_totals,omitempty"`
	AdjustmentSignedTotals   MaterialTotals                `json:"adjustment_signed_totals,omitempty"`
	AdjustmentLines          []MaterialAdjustmentLine      `json:"adjustment_lines,omitempty"`
	TaxDate                  string                        `json:"tax_date,omitempty"`
	TaxTimingApprovedBy      string                        `json:"tax_timing_approved_by,omitempty"`
	PaymentSnapshots         []sales.PaymentSnapshot       `json:"payment_snapshots,omitempty"`
	ReceiptBalance           *sales.ReceiptBalanceSnapshot `json:"receipt_balance,omitempty"`
	Issuer                   *MaterialIssuer               `json:"issuer,omitempty"`
	IssuedAt                 string                        `json:"issued_at,omitempty"`
	Project                  string                        `json:"project"`
	Reference                string                        `json:"reference"`
	Remarks                  string                        `json:"remarks"`
	InternalNotes            string                        `json:"internal_notes"`
	WithholdingRate          string                        `json:"withholding_rate"`
	RoundingPolicy           string                        `json:"rounding_policy"`
	Lines                    []MaterialLine                `json:"lines"`
	Totals                   MaterialTotals                `json:"totals"`
	CreatedBy                string                        `json:"created_by"`
	SubmittedBy              string                        `json:"submitted_by"`
	ApprovedBy               string                        `json:"approved_by"`
	RejectedBy               string                        `json:"rejected_by"`
	RejectionReason          string                        `json:"rejection_reason"`
	Receipts                 []MaterialReceipt             `json:"receipts,omitempty"`
}

type MaterialAttachment struct {
	ID         string `json:"id"`
	OwnerType  string `json:"owner_type"`
	OwnerID    string `json:"owner_id"`
	Purpose    string `json:"purpose"`
	AssetKind  string `json:"asset_kind,omitempty"`
	MediaType  string `json:"media_type"`
	ByteSize   int64  `json:"byte_size"`
	SHA256     string `json:"sha256"`
	UploadedBy string `json:"uploaded_by"`
	CreatedAt  string `json:"created_at"`
}

type MaterialCompanyProfile struct {
	CompanyID        string `json:"company_id"`
	LegalName        string `json:"legal_name"`
	Address          string `json:"address"`
	TaxID            string `json:"tax_id"`
	Branch           string `json:"branch"`
	OutputLanguage   string `json:"output_language"`
	Currency         string `json:"currency"`
	TimeZone         string `json:"time_zone"`
	ContactEmail     string `json:"contact_email"`
	Website          string `json:"website"`
	IncludeSignature bool   `json:"include_signature"`
	IncludeStamp     bool   `json:"include_stamp"`
	LogoAssetID      string `json:"logo_asset_id,omitempty"`
	SignatureAssetID string `json:"signature_asset_id,omitempty"`
	StampAssetID     string `json:"stamp_asset_id,omitempty"`
	Version          uint64 `json:"version"`
	CreatedAt        string `json:"created_at"`
	UpdatedAt        string `json:"updated_at"`
}

type MaterialNumberingPolicy struct {
	ID            string `json:"id"`
	CompanyID     string `json:"company_id"`
	DocumentType  string `json:"document_type"`
	Prefix        string `json:"prefix"`
	PeriodRule    string `json:"period_rule"`
	NextValue     uint64 `json:"next_value"`
	Format        string `json:"format"`
	FormatVersion uint64 `json:"format_version"`
	Version       uint64 `json:"version"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

type MaterialReceipt struct {
	ID              string                `json:"id"`
	PurchaseOrderID string                `json:"purchase_order_id"`
	Version         uint64                `json:"version"`
	Status          string                `json:"status"`
	Supplier        MaterialSupplier      `json:"supplier"`
	ReceiptDate     string                `json:"receipt_date"`
	Warehouse       string                `json:"warehouse"`
	Note            string                `json:"note"`
	Lines           []MaterialReceiptLine `json:"lines"`
	CreatedBy       string                `json:"created_by"`
	CreatedAt       string                `json:"created_at"`
	UpdatedAt       string                `json:"updated_at"`
}

type MaterialReceiptLine struct {
	LineNumber int    `json:"line_number"`
	Quantity   string `json:"quantity"`
	Warehouse  string `json:"warehouse"`
}

type MaterialSupplier struct {
	SupplierID string `json:"supplier_id"`
	LegalName  string `json:"legal_name"`
	TaxID      string `json:"tax_id"`
	Branch     string `json:"branch"`
}

type MaterialCustomer struct {
	CustomerID string `json:"customer_id"`
	LegalName  string `json:"legal_name"`
	TaxID      string `json:"tax_id"`
	Branch     string `json:"branch"`
	Email      string `json:"email"`
	Phone      string `json:"phone"`
}

type MaterialIssuer struct {
	LegalName        string `json:"legal_name"`
	Address          string `json:"address"`
	TaxID            string `json:"tax_id"`
	Branch           string `json:"branch"`
	OutputLanguage   string `json:"output_language"`
	ContactEmail     string `json:"contact_email,omitempty"`
	Website          string `json:"website,omitempty"`
	IncludeSignature bool   `json:"include_signature"`
	IncludeStamp     bool   `json:"include_stamp"`
	LogoAssetID      string `json:"logo_asset_id,omitempty"`
	SignatureAssetID string `json:"signature_asset_id,omitempty"`
	StampAssetID     string `json:"stamp_asset_id,omitempty"`
}

type MaterialLine struct {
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
	Subtotal     string `json:"subtotal"`
	TaxableBase  string `json:"taxable_base"`
	VAT          string `json:"vat"`
	Gross        string `json:"gross"`
}

type MaterialAdjustmentLine struct {
	LineNumber       int                `json:"line_number"`
	SourceLineNumber int                `json:"source_line_number"`
	Original         MaterialLine       `json:"original"`
	Revised          MaterialLineTotals `json:"revised"`
}

type MaterialLineTotals struct {
	Subtotal    string `json:"subtotal"`
	Discount    string `json:"discount"`
	TaxableBase string `json:"taxable_base"`
	VAT         string `json:"vat"`
	Gross       string `json:"gross"`
}

type MaterialTotals struct {
	Subtotal    string `json:"subtotal"`
	Discount    string `json:"discount"`
	TaxableBase string `json:"taxable_base"`
	VAT         string `json:"vat"`
	Gross       string `json:"gross"`
	Withholding string `json:"withholding"`
	Net         string `json:"net"`
}

type AuditEvent struct {
	ID            string
	CompanyID     string
	AggregateType string
	AggregateID   string
	Action        string
	ActorUserID   string
	AgentID       string
	RequestID     string
	Reason        string
	Before        MaterialState
	After         MaterialState
	OccurredAt    time.Time
}

type Idempotency struct {
	Key         string
	Fingerprint string
}

type ExpenseFilter struct {
	Status   *expense.Status
	Query    string
	Party    string
	Project  string
	From     *time.Time
	To       *time.Time
	Sort     string
	Page     int
	PageSize int
}

type ExpensePage struct {
	Expenses   []expense.Expense
	Total      int
	Page       int
	PageSize   int
	TotalPages int
}

type ApprovedReport struct {
	Count  int
	Totals expense.Totals
	From   *time.Time
	To     *time.Time
}

type PurchaseExpense struct {
	ID                     string
	SupplierDocumentNumber string
	DocumentDate           time.Time
	Status                 expense.Status
	Gross                  money.Money
}

type ExpenseStore interface {
	Expense(ctx context.Context, companyID, id string) (expense.Expense, error)
	ListExpenses(ctx context.Context, companyID string, filter ExpenseFilter) (ExpensePage, error)
	ExpensesForPurchase(ctx context.Context, companyID, purchaseOrderID string) ([]PurchaseExpense, error)
	ApprovedTotal(ctx context.Context, companyID string, filter ExpenseFilter) (ApprovedReport, error)
	AuditEvents(ctx context.Context, companyID, expenseID string) ([]AuditEvent, error)
	FindIdempotent(ctx context.Context, companyID string, idempotency Idempotency) (expense.Expense, bool, error)
	CreateExpense(ctx context.Context, record expense.Expense, entry RegistryEntry, event AuditEvent, idempotency Idempotency) (expense.Expense, error)
	UpdateExpense(ctx context.Context, record expense.Expense, expectedVersion uint64, entry RegistryEntry, event AuditEvent, idempotency Idempotency) (expense.Expense, error)
}

func RegistryFor(record expense.Expense) RegistryEntry {
	return RegistryEntry{
		ID:             "registry-" + record.ID,
		CompanyID:      record.CompanyID,
		RecordType:     "expense",
		RecordID:       record.ID,
		DocumentNumber: record.ID,
		Status:         string(record.Status),
		OccurredOn:     record.DocumentDate,
		SourceRevision: record.Version,
	}
}

func Material(record expense.Expense) MaterialState {
	totals, _ := record.Totals()
	lineTotals, _ := record.LineTotals()
	if len(lineTotals) != len(record.Lines) {
		lineTotals = make([]expense.LineTotals, len(record.Lines))
	}
	lines := make([]MaterialLine, len(record.Lines))
	for i, line := range record.Lines {
		lines[i] = MaterialLine{
			Number: line.Number, Description: line.Description, CategoryCode: line.CategoryCode, CategoryName: line.CategoryName,
			Quantity: line.Quantity.String(), Unit: line.Unit, UnitPrice: line.UnitPrice.String(), UnitPriceSet: line.UnitPriceSet || line.UnitPrice != 0, Discount: line.Discount.String(),
			VATTreatment: string(line.VATTreatment), VATRate: line.VATRate.String(), VATRateSet: line.VATRateSet || line.VATRate != 0, Subtotal: lineTotals[i].Subtotal.String(),
			TaxableBase: lineTotals[i].Base.String(), VAT: lineTotals[i].VAT.String(), Gross: lineTotals[i].Gross.String(),
		}
	}
	internalNotes := ""
	if record.InternalNotes != "" {
		internalNotes = "[redacted]"
	}
	documentDate := ""
	if !record.DocumentDate.IsZero() {
		documentDate = record.DocumentDate.Format("2006-01-02")
	}
	return MaterialState{
		Status: record.Status, Version: record.Version, DocumentNumber: record.SupplierDocumentNumber, DocumentDate: documentDate,
		Supplier:        MaterialSupplier{SupplierID: record.Supplier.SupplierID, LegalName: record.Supplier.LegalName, TaxID: record.Supplier.TaxID, Branch: record.Supplier.Branch},
		PurchaseOrderID: record.PurchaseOrderID,
		Project:         record.Project, Reference: record.Reference, Remarks: record.Remarks, InternalNotes: internalNotes,
		WithholdingRate: record.WithholdingRate.String(), RoundingPolicy: record.RoundingPolicy, Lines: lines,
		Totals:    MaterialTotals{Subtotal: totals.Subtotal.String(), Discount: totals.Discount.String(), TaxableBase: totals.TaxableBase.String(), VAT: totals.VAT.String(), Gross: totals.Gross.String(), Withholding: totals.Withholding.String(), Net: totals.Net.String()},
		CreatedBy: record.CreatedBy, SubmittedBy: record.SubmittedBy, ApprovedBy: record.ApprovedBy, RejectedBy: record.RejectedBy, RejectionReason: record.RejectionReason,
	}
}

func MaterialForAttachment(record document.Attachment) MaterialAttachment {
	return MaterialAttachment{
		ID: record.ID, OwnerType: string(record.OwnerType), OwnerID: record.OwnerID, Purpose: string(record.Purpose),
		AssetKind: string(record.AssetKind), MediaType: record.MediaType, ByteSize: record.ByteSize, SHA256: record.SHA256,
		UploadedBy: record.UploadedBy, CreatedAt: record.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func ActorContext(actor party.Actor) (string, string) {
	return actor.UserID, actor.AgentID
}
