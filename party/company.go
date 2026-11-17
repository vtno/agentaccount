package party

type CompanyProfile struct {
	CompanyID        string
	LegalName        string
	Address          string
	TaxID            string
	Branch           string
	OutputLanguage   string
	IncludeSignature bool
	IncludeStamp     bool
}
