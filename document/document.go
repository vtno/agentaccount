package document

type Type string

const (
	TypeExpense       Type = "expense"
	TypePurchaseOrder Type = "purchase_order"
	TypeQuotation     Type = "quotation"
	TypeInvoice       Type = "invoice"
	TypeTaxInvoice    Type = "tax_invoice"
	TypeReceipt       Type = "receipt"
)

type Ref struct {
	ID        string
	CompanyID string
	Type      Type
}
