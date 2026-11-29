package httpapi

import (
	"fmt"
	"net/http"
	"time"

	"agentaccount/masterdata"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/tax"
)

type itemJSON struct {
	ID                   string       `json:"id"`
	CompanyID            string       `json:"company_id"`
	Description          string       `json:"description"`
	Unit                 string       `json:"unit"`
	DefaultSellPrice     string       `json:"default_sell_price"`
	DefaultPurchasePrice string       `json:"default_purchase_price"`
	DefaultVATTreatment  string       `json:"default_vat_treatment"`
	StockTracked         bool         `json:"stock_tracked"`
	CreatedAt            string       `json:"created_at"`
	UpdatedAt            string       `json:"updated_at"`
	Version              uint64       `json:"version"`
	WebURL               string       `json:"web_url"`
	NextActions          []actionJSON `json:"next_actions"`
}

type itemInputJSON struct {
	Description          string `json:"description"`
	Unit                 string `json:"unit"`
	DefaultSellPrice     string `json:"default_sell_price"`
	DefaultPurchasePrice string `json:"default_purchase_price"`
	DefaultVATTreatment  string `json:"default_vat_treatment"`
	StockTracked         bool   `json:"stock_tracked"`
}

func (s *Server) apiItems(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	switch r.Method {
	case http.MethodGet:
		items, err := s.items.List(r.Context(), actor)
		if err != nil {
			s.writeServiceError(w, r, actor, "", err)
			return
		}
		result := make([]itemJSON, len(items))
		for i, item := range items {
			result[i] = fromItem(item)
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": result, "count": len(result)})
	case http.MethodPost:
		var input itemInputJSON
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_json", err.Error(), nil)
			return
		}
		sellPrice, err := masterDataMoney("default_sell_price", input.DefaultSellPrice)
		if err != nil {
			s.writeServiceError(w, r, actor, "", err)
			return
		}
		purchasePrice, err := masterDataMoney("default_purchase_price", input.DefaultPurchasePrice)
		if err != nil {
			s.writeServiceError(w, r, actor, "", err)
			return
		}
		item, err := s.items.Create(r.Context(), actor, masterdata.Item{
			Description: input.Description, Unit: input.Unit, DefaultSellPrice: sellPrice, DefaultPurchasePrice: purchasePrice,
			DefaultVATTreatment: tax.VATTreatment(input.DefaultVATTreatment), StockTracked: input.StockTracked,
		}, r.Header.Get("Idempotency-Key"))
		if err != nil {
			s.writeServiceError(w, r, actor, "", err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"item": fromItem(item)})
	default:
		w.Header().Set("Allow", "GET, POST")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
	}
}

func fromItem(item masterdata.Item) itemJSON {
	return itemJSON{
		ID: item.ID, CompanyID: item.CompanyID, Description: item.Description, Unit: item.Unit,
		DefaultSellPrice: item.DefaultSellPrice.String(), DefaultPurchasePrice: item.DefaultPurchasePrice.String(),
		DefaultVATTreatment: string(item.DefaultVATTreatment), StockTracked: item.StockTracked,
		CreatedAt: item.CreatedAt.UTC().Format(time.RFC3339Nano), UpdatedAt: item.UpdatedAt.UTC().Format(time.RFC3339Nano), Version: item.Version,
		WebURL: "/items#item-" + item.ID, NextActions: []actionJSON{},
	}
}

type projectJSON struct {
	ID          string       `json:"id"`
	CompanyID   string       `json:"company_id"`
	Name        string       `json:"name"`
	Code        string       `json:"code"`
	Active      bool         `json:"active"`
	CreatedAt   string       `json:"created_at"`
	UpdatedAt   string       `json:"updated_at"`
	Version     uint64       `json:"version"`
	WebURL      string       `json:"web_url"`
	NextActions []actionJSON `json:"next_actions"`
}

type projectInputJSON struct {
	Name   string `json:"name"`
	Code   string `json:"code"`
	Active bool   `json:"active"`
}

func (s *Server) apiProjects(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	switch r.Method {
	case http.MethodGet:
		projects, err := s.projects.List(r.Context(), actor)
		if err != nil {
			s.writeServiceError(w, r, actor, "", err)
			return
		}
		result := make([]projectJSON, len(projects))
		for i, project := range projects {
			result[i] = fromProject(project)
		}
		writeJSON(w, http.StatusOK, map[string]any{"projects": result, "count": len(result)})
	case http.MethodPost:
		var input projectInputJSON
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_json", err.Error(), nil)
			return
		}
		project, err := s.projects.Create(r.Context(), actor, masterdata.Project{Name: input.Name, Code: input.Code, Active: input.Active}, r.Header.Get("Idempotency-Key"))
		if err != nil {
			s.writeServiceError(w, r, actor, "", err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"project": fromProject(project)})
	default:
		w.Header().Set("Allow", "GET, POST")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
	}
}

func fromProject(project masterdata.Project) projectJSON {
	return projectJSON{
		ID: project.ID, CompanyID: project.CompanyID, Name: project.Name, Code: project.Code, Active: project.Active,
		CreatedAt: project.CreatedAt.UTC().Format(time.RFC3339Nano), UpdatedAt: project.UpdatedAt.UTC().Format(time.RFC3339Nano), Version: project.Version,
		WebURL: "/projects#project-" + project.ID, NextActions: []actionJSON{},
	}
}

type categoryJSON struct {
	ID               string       `json:"id"`
	CompanyID        string       `json:"company_id"`
	Name             string       `json:"name"`
	Code             string       `json:"code"`
	AccountMapping   string       `json:"account_mapping"`
	Active           bool         `json:"active"`
	MappingValidFrom string       `json:"mapping_valid_from"`
	MappingValidTo   string       `json:"mapping_valid_to"`
	CreatedAt        string       `json:"created_at"`
	UpdatedAt        string       `json:"updated_at"`
	Version          uint64       `json:"version"`
	WebURL           string       `json:"web_url"`
	NextActions      []actionJSON `json:"next_actions"`
}

type categoryInputJSON struct {
	Name             string `json:"name"`
	Code             string `json:"code"`
	AccountMapping   string `json:"account_mapping"`
	Active           bool   `json:"active"`
	MappingValidFrom string `json:"mapping_valid_from"`
	MappingValidTo   string `json:"mapping_valid_to"`
}

func (s *Server) apiCategories(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	switch r.Method {
	case http.MethodGet:
		categories, err := s.categories.List(r.Context(), actor)
		if err != nil {
			s.writeServiceError(w, r, actor, "", err)
			return
		}
		result := make([]categoryJSON, len(categories))
		for i, category := range categories {
			result[i] = fromCategory(category)
		}
		writeJSON(w, http.StatusOK, map[string]any{"categories": result, "count": len(result)})
	case http.MethodPost:
		var input categoryInputJSON
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_json", err.Error(), nil)
			return
		}
		validFrom, err := masterDataDate("mapping_valid_from", input.MappingValidFrom)
		if err != nil {
			s.writeServiceError(w, r, actor, "", err)
			return
		}
		validTo, err := masterDataDate("mapping_valid_to", input.MappingValidTo)
		if err != nil {
			s.writeServiceError(w, r, actor, "", err)
			return
		}
		category, err := s.categories.Create(r.Context(), actor, masterdata.Category{
			Name: input.Name, Code: input.Code, AccountMapping: input.AccountMapping, Active: input.Active,
			MappingValidFrom: validFrom, MappingValidTo: validTo,
		}, r.Header.Get("Idempotency-Key"))
		if err != nil {
			s.writeServiceError(w, r, actor, "", err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"category": fromCategory(category)})
	default:
		w.Header().Set("Allow", "GET, POST")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
	}
}

func fromCategory(category masterdata.Category) categoryJSON {
	return categoryJSON{
		ID: category.ID, CompanyID: category.CompanyID, Name: category.Name, Code: category.Code,
		AccountMapping: category.AccountMapping, Active: category.Active,
		MappingValidFrom: masterDataDateString(category.MappingValidFrom), MappingValidTo: masterDataDateString(category.MappingValidTo),
		CreatedAt: category.CreatedAt.UTC().Format(time.RFC3339Nano), UpdatedAt: category.UpdatedAt.UTC().Format(time.RFC3339Nano), Version: category.Version,
		WebURL: "/categories#category-" + category.ID, NextActions: []actionJSON{},
	}
}

type paymentAccountJSON struct {
	ID          string       `json:"id"`
	CompanyID   string       `json:"company_id"`
	DisplayName string       `json:"display_name"`
	MethodType  string       `json:"method_type"`
	CreatedAt   string       `json:"created_at"`
	UpdatedAt   string       `json:"updated_at"`
	Version     uint64       `json:"version"`
	WebURL      string       `json:"web_url"`
	NextActions []actionJSON `json:"next_actions"`
}

type paymentAccountInputJSON struct {
	DisplayName string `json:"display_name"`
	MethodType  string `json:"method_type"`
	BankDetails string `json:"bank_details"`
}

func (s *Server) apiPaymentAccounts(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	switch r.Method {
	case http.MethodGet:
		accounts, err := s.paymentAccounts.List(r.Context(), actor)
		if err != nil {
			s.writeServiceError(w, r, actor, "", err)
			return
		}
		result := make([]paymentAccountJSON, len(accounts))
		for i, account := range accounts {
			result[i] = fromPaymentAccount(account)
		}
		writeJSON(w, http.StatusOK, map[string]any{"payment_accounts": result, "count": len(result)})
	case http.MethodPost:
		var input paymentAccountInputJSON
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_json", err.Error(), nil)
			return
		}
		account, err := s.paymentAccounts.Create(r.Context(), actor, masterdata.PaymentAccount{
			DisplayName: input.DisplayName, MethodType: masterdata.PaymentMethodType(input.MethodType), BankDetails: input.BankDetails,
		}, r.Header.Get("Idempotency-Key"))
		if err != nil {
			s.writeServiceError(w, r, actor, "", err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"payment_account": fromPaymentAccount(account)})
	default:
		w.Header().Set("Allow", "GET, POST")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
	}
}

func fromPaymentAccount(account masterdata.PaymentAccount) paymentAccountJSON {
	return paymentAccountJSON{
		ID: account.ID, CompanyID: account.CompanyID, DisplayName: account.DisplayName, MethodType: string(account.MethodType),
		CreatedAt: account.CreatedAt.UTC().Format(time.RFC3339Nano), UpdatedAt: account.UpdatedAt.UTC().Format(time.RFC3339Nano), Version: account.Version,
		WebURL: "/payment-accounts#payment-account-" + account.ID, NextActions: []actionJSON{},
	}
}

func masterDataMoney(field, value string) (money.Money, error) {
	amount, err := money.Parse(value)
	if err != nil {
		return 0, party.NewValidationError(field, fmt.Errorf("%w: %v", party.ErrInvalid, err))
	}
	return amount, nil
}

func masterDataDate(field, value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	date, err := time.Parse("2006-01-02", value)
	if err != nil {
		return time.Time{}, party.NewValidationError(field, fmt.Errorf("%w: %s must be YYYY-MM-DD", party.ErrInvalid, field))
	}
	return date, nil
}

func masterDataDateString(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Format("2006-01-02")
}
