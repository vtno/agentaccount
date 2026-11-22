package document

type Type string

const (
	TypeExpense       Type = "expense"
	TypePurchaseOrder Type = "purchase_order"
	TypeQuotation     Type = "quotation"
	TypeInvoice       Type = "invoice"
)

type Ref struct {
	ID        string
	CompanyID string
	Type      Type
}
