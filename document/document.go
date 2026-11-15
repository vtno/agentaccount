package document

type Type string

const TypeExpense Type = "expense"

type Ref struct {
	ID        string
	CompanyID string
	Type      Type
}
