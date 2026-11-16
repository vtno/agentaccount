package document

type Type string

const (
	TypeExpense       Type = "expense"
	TypePurchaseOrder Type = "purchase_order"
)

type Ref struct {
	ID        string
	CompanyID string
	Type      Type
}
