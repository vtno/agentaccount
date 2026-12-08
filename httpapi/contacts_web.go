package httpapi

import (
	"fmt"
	"net/http"
	"strings"

	"agentaccount/party"
)

type contactsPage struct {
	basePage
	Contacts     []contactJSON
	ContactInput contactInputJSON
	Key          string
}

func (s *Server) contactsWebRoutes(r *webRouter) {
	if s.contacts == nil {
		return
	}
	r.Get("/contacts", s.webContacts).
		Post("/contacts", s.webContacts)
}

func (s *Server) webContacts(w http.ResponseWriter, r *http.Request, current session) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	input := contactInputJSON{Role: string(party.ContactRoleCustomer)}
	var err error
	if r.Method == http.MethodPost {
		input = contactForm(r)
		if !current.actor.CanPrepare() {
			err = party.ErrPermission
		} else if strings.TrimSpace(r.Form.Get("idempotency_key")) == "" {
			err = party.NewValidationError("idempotency_key", fmt.Errorf("%w: an idempotency key is required", party.ErrInvalid))
		} else {
			var contact party.Contact
			contact, err = s.contacts.Create(r.Context(), current.actor, party.Contact{
				Role: party.ContactRole(input.Role), LegalName: input.LegalName, DisplayName: input.DisplayName,
				TaxID: input.TaxID, Branch: input.Branch, Address: input.Address, Email: input.Email, Phone: input.Phone,
				DefaultPaymentTerms: input.DefaultPaymentTerms,
			}, r.Form.Get("idempotency_key"))
			if err == nil {
				redirectWeb(w, r, "/contacts?created="+contact.ID+"#contact-"+contact.ID)
				return
			}
		}
	}
	s.renderContacts(w, r, settingsWebStatus(err), current, input, err)
}

func (s *Server) renderContacts(w http.ResponseWriter, r *http.Request, status int, current session, input contactInputJSON, validation error) {
	contacts, err := s.contacts.List(r.Context(), current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	result := make([]contactJSON, len(contacts))
	for i, contact := range contacts {
		result[i] = fromContact(contact)
	}
	success := ""
	if r.Method == http.MethodGet && r.URL.Query().Get("created") != "" {
		success = "Contact created."
	}
	key := r.Form.Get("idempotency_key")
	if strings.TrimSpace(key) == "" {
		key = mustToken()
	}
	s.render(w, status, "contacts", contactsPage{
		basePage:     basePage{Actor: current.actor, CSRF: current.csrf, Section: "contacts", Error: settingsWebError(validation, status), FieldErrors: companyFieldErrors(validation), Success: success},
		Contacts:     result,
		ContactInput: input,
		Key:          key,
	})
}

func contactForm(r *http.Request) contactInputJSON {
	return contactInputJSON{
		Role: r.Form.Get("role"), LegalName: r.Form.Get("legal_name"), DisplayName: r.Form.Get("display_name"),
		TaxID: r.Form.Get("tax_id"), Branch: r.Form.Get("branch"), Address: r.Form.Get("address"),
		Email: r.Form.Get("email"), Phone: r.Form.Get("phone"), DefaultPaymentTerms: r.Form.Get("default_payment_terms"),
	}
}
