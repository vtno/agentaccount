package party

import "strings"

type Role string

const (
	RolePreparer   Role = "preparer"
	RoleApprover   Role = "approver"
	RoleOwner      Role = "owner"
	RoleAccountant Role = "accountant"
)

type Actor struct {
	UserID    string
	CompanyID string
	Role      Role
	AgentID   string
}

func (a Actor) Authenticated() bool {
	return strings.TrimSpace(a.UserID) != "" && strings.TrimSpace(a.CompanyID) != ""
}

func (a Actor) CanPrepare() bool {
	return a.Authenticated() && (a.Role == RolePreparer || a.Role == RoleOwner)
}

func (a Actor) CanApprove() bool {
	return a.Authenticated() && (a.Role == RoleApprover || a.Role == RoleOwner)
}

func (a Actor) CanPay() bool {
	return a.Authenticated() && (a.Role == RoleApprover || a.Role == RoleOwner)
}

func (a Actor) CanExport() bool {
	return a.Authenticated() && (a.Role == RoleAccountant || a.Role == RoleOwner)
}

type SupplierSnapshot struct {
	SupplierID string
	LegalName  string
	TaxID      string
	Branch     string
	Address    string
}

func (s SupplierSnapshot) Validate() bool {
	return strings.TrimSpace(s.SupplierID) != "" && strings.TrimSpace(s.LegalName) != ""
}
