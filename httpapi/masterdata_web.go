package httpapi

import (
	"fmt"
	"net/http"
	"strings"

	"agentaccount/masterdata"
	"agentaccount/party"
	"agentaccount/tax"
)

type masterDataPage struct {
	basePage
	Items               []itemJSON
	ItemInput           itemInputJSON
	Projects            []projectJSON
	ProjectInput        projectInputJSON
	Categories          []categoryJSON
	CategoryInput       categoryInputJSON
	PaymentAccounts     []paymentAccountJSON
	PaymentAccountInput paymentAccountInputJSON
	Key                 string
}

func (s *Server) masterDataWebRoutes(r *webRouter) {
	register := func(kind string) {
		handler := func(w http.ResponseWriter, req *http.Request, current session) {
			s.webMasterData(w, req, current, kind)
		}
		r.Get("/"+kind, handler).Post("/"+kind, handler)
	}
	if s.items != nil {
		register("items")
	}
	if s.projects != nil {
		register("projects")
	}
	if s.categories != nil {
		register("categories")
	}
	if s.paymentAccounts != nil {
		register("payment-accounts")
	}
}

func (s *Server) webMasterData(w http.ResponseWriter, r *http.Request, current session, kind string) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	data := newMasterDataPage(kind)
	if r.Method == http.MethodPost {
		data = masterDataForm(r, kind)
		var id string
		var err error
		if !current.actor.CanPrepare() {
			err = party.ErrPermission
		} else if strings.TrimSpace(r.Form.Get("idempotency_key")) == "" {
			err = party.NewValidationError("idempotency_key", fmt.Errorf("%w: an idempotency key is required", party.ErrInvalid))
		} else {
			id, err = s.createMasterData(r, current.actor, data)
		}
		if err == nil {
			redirectWeb(w, r, "/"+kind+"?created="+id+"#"+masterDataAnchor(kind, id))
			return
		}
		s.renderMasterData(w, r, settingsWebStatus(err), current, data, err)
		return
	}
	s.renderMasterData(w, r, http.StatusOK, current, data, nil)
}

func newMasterDataPage(kind string) masterDataPage {
	data := masterDataPage{basePage: basePage{MasterDataKind: kind}}
	switch kind {
	case "items":
		data.ItemInput = itemInputJSON{DefaultSellPrice: "0.00", DefaultPurchasePrice: "0.00", DefaultVATTreatment: "none"}
	case "projects":
		data.ProjectInput.Active = true
	case "categories":
		data.CategoryInput.Active = true
	case "payment-accounts":
		data.PaymentAccountInput.MethodType = "cash"
	}
	return data
}

func masterDataForm(r *http.Request, kind string) masterDataPage {
	data := masterDataPage{basePage: basePage{MasterDataKind: kind}}
	switch kind {
	case "items":
		data.ItemInput = itemInputJSON{Description: r.Form.Get("description"), Unit: r.Form.Get("unit"), DefaultSellPrice: r.Form.Get("default_sell_price"),
			DefaultPurchasePrice: r.Form.Get("default_purchase_price"), DefaultVATTreatment: r.Form.Get("default_vat_treatment"), StockTracked: r.Form.Get("stock_tracked") == "true"}
	case "projects":
		data.ProjectInput = projectInputJSON{Name: r.Form.Get("name"), Code: r.Form.Get("code"), Active: r.Form.Get("active") == "true"}
	case "categories":
		data.CategoryInput = categoryInputJSON{Name: r.Form.Get("name"), Code: r.Form.Get("code"), AccountMapping: r.Form.Get("account_mapping"),
			Active: r.Form.Get("active") == "true", MappingValidFrom: r.Form.Get("mapping_valid_from"), MappingValidTo: r.Form.Get("mapping_valid_to")}
	case "payment-accounts":
		data.PaymentAccountInput = paymentAccountInputJSON{DisplayName: r.Form.Get("display_name"), MethodType: r.Form.Get("method_type")}
	}
	return data
}

func (s *Server) createMasterData(r *http.Request, actor party.Actor, data masterDataPage) (string, error) {
	key := r.Form.Get("idempotency_key")
	switch data.MasterDataKind {
	case "items":
		input := data.ItemInput
		sellPrice, err := masterDataMoney("default_sell_price", input.DefaultSellPrice)
		if err != nil {
			return "", err
		}
		purchasePrice, err := masterDataMoney("default_purchase_price", input.DefaultPurchasePrice)
		if err != nil {
			return "", err
		}
		record, err := s.items.Create(r.Context(), actor, masterdata.Item{Description: input.Description, Unit: input.Unit, DefaultSellPrice: sellPrice,
			DefaultPurchasePrice: purchasePrice, DefaultVATTreatment: tax.VATTreatment(input.DefaultVATTreatment), StockTracked: input.StockTracked}, key)
		return record.ID, err
	case "projects":
		input := data.ProjectInput
		record, err := s.projects.Create(r.Context(), actor, masterdata.Project{Name: input.Name, Code: input.Code, Active: input.Active}, key)
		return record.ID, err
	case "categories":
		input := data.CategoryInput
		validFrom, err := masterDataDate("mapping_valid_from", input.MappingValidFrom)
		if err != nil {
			return "", err
		}
		validTo, err := masterDataDate("mapping_valid_to", input.MappingValidTo)
		if err != nil {
			return "", err
		}
		record, err := s.categories.Create(r.Context(), actor, masterdata.Category{Name: input.Name, Code: input.Code, AccountMapping: input.AccountMapping,
			Active: input.Active, MappingValidFrom: validFrom, MappingValidTo: validTo}, key)
		return record.ID, err
	case "payment-accounts":
		input := data.PaymentAccountInput
		record, err := s.paymentAccounts.Create(r.Context(), actor, masterdata.PaymentAccount{DisplayName: input.DisplayName,
			MethodType: masterdata.PaymentMethodType(input.MethodType), BankDetails: r.Form.Get("bank_details")}, key)
		return record.ID, err
	}
	return "", fmt.Errorf("unknown master data type %q", data.MasterDataKind)
}

func (s *Server) renderMasterData(w http.ResponseWriter, r *http.Request, status int, current session, data masterDataPage, validation error) {
	var err error
	switch data.MasterDataKind {
	case "items":
		var records []masterdata.Item
		records, err = s.items.List(r.Context(), current.actor)
		data.Items = make([]itemJSON, len(records))
		for i, record := range records {
			data.Items[i] = fromItem(record)
		}
	case "projects":
		var records []masterdata.Project
		records, err = s.projects.List(r.Context(), current.actor)
		data.Projects = make([]projectJSON, len(records))
		for i, record := range records {
			data.Projects[i] = fromProject(record)
		}
	case "categories":
		var records []masterdata.Category
		records, err = s.categories.List(r.Context(), current.actor)
		data.Categories = make([]categoryJSON, len(records))
		for i, record := range records {
			data.Categories[i] = fromCategory(record)
		}
	case "payment-accounts":
		var records []masterdata.PaymentAccount
		records, err = s.paymentAccounts.List(r.Context(), current.actor)
		data.PaymentAccounts = make([]paymentAccountJSON, len(records))
		for i, record := range records {
			data.PaymentAccounts[i] = fromPaymentAccount(record)
		}
	}
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	data.Actor, data.CSRF, data.Section = current.actor, current.csrf, "master-data"
	data.Error, data.FieldErrors = settingsWebError(validation, status), companyFieldErrors(validation)
	data.Key = r.Form.Get("idempotency_key")
	if strings.TrimSpace(data.Key) == "" {
		data.Key = mustToken()
	}
	if r.Method == http.MethodGet && r.URL.Query().Get("created") != "" {
		data.Success = "Record created."
	}
	s.render(w, status, "master-data", data)
}

func masterDataAnchor(kind, id string) string {
	singular := map[string]string{"items": "item", "projects": "project", "categories": "category", "payment-accounts": "payment-account"}[kind]
	return singular + "-" + id
}
