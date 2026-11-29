package httpapi

import (
	"net/http"
	"time"

	"agentaccount/party"
)

type contactJSON struct {
	ID                  string `json:"id"`
	CompanyID           string `json:"company_id"`
	Role                string `json:"role"`
	LegalName           string `json:"legal_name"`
	DisplayName         string `json:"display_name"`
	TaxID               string `json:"tax_id"`
	Branch              string `json:"branch"`
	Address             string `json:"address"`
	Email               string `json:"email"`
	Phone               string `json:"phone"`
	DefaultPaymentTerms string `json:"default_payment_terms"`
	CreatedAt           string `json:"created_at"`
	UpdatedAt           string `json:"updated_at"`
	Version             uint64 `json:"version"`
	WebURL              string `json:"web_url"`
}

type contactInputJSON struct {
	Role                string `json:"role"`
	LegalName           string `json:"legal_name"`
	DisplayName         string `json:"display_name"`
	TaxID               string `json:"tax_id"`
	Branch              string `json:"branch"`
	Address             string `json:"address"`
	Email               string `json:"email"`
	Phone               string `json:"phone"`
	DefaultPaymentTerms string `json:"default_payment_terms"`
}

func (s *Server) apiContacts(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	switch r.Method {
	case http.MethodGet:
		contacts, err := s.contacts.List(r.Context(), actor)
		if err != nil {
			s.writeServiceError(w, r, actor, "", err)
			return
		}
		result := make([]contactJSON, len(contacts))
		for i, contact := range contacts {
			result[i] = fromContact(contact)
		}
		writeJSON(w, http.StatusOK, map[string]any{"contacts": result, "count": len(result)})
	case http.MethodPost:
		var input contactInputJSON
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_json", err.Error(), nil)
			return
		}
		contact, err := s.contacts.Create(r.Context(), actor, party.Contact{
			Role: party.ContactRole(input.Role), LegalName: input.LegalName, DisplayName: input.DisplayName,
			TaxID: input.TaxID, Branch: input.Branch, Address: input.Address, Email: input.Email, Phone: input.Phone,
			DefaultPaymentTerms: input.DefaultPaymentTerms,
		}, r.Header.Get("Idempotency-Key"))
		if err != nil {
			s.writeServiceError(w, r, actor, "", err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"contact": fromContact(contact)})
	default:
		w.Header().Set("Allow", "GET, POST")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
	}
}

func fromContact(contact party.Contact) contactJSON {
	return contactJSON{
		ID: contact.ID, CompanyID: contact.CompanyID, Role: string(contact.Role), LegalName: contact.LegalName,
		DisplayName: contact.DisplayName, TaxID: contact.TaxID, Branch: contact.Branch, Address: contact.Address,
		Email: contact.Email, Phone: contact.Phone, DefaultPaymentTerms: contact.DefaultPaymentTerms,
		CreatedAt: contact.CreatedAt.UTC().Format(time.RFC3339Nano), UpdatedAt: contact.UpdatedAt.UTC().Format(time.RFC3339Nano),
		Version: contact.Version, WebURL: "/contacts#contact-" + contact.ID,
	}
}
