package httpapi

import (
	"context"
	"errors"
	"net/http"

	"agentaccount/party"
)

type selectOption struct {
	Value    string
	Label    string
	Selected bool
}

type editorMasterData struct {
	contacts   []contactJSON
	categories []selectOption
	projects   []selectOption
}

func (s *Server) editorMasterData(ctx context.Context, actor party.Actor) (editorMasterData, error) {
	var result editorMasterData
	if s.contacts != nil {
		contacts, err := s.contacts.List(ctx, actor)
		if err != nil {
			return result, err
		}
		for _, contact := range contacts {
			if contact.Role == party.ContactRoleSupplier || contact.Role == party.ContactRoleBoth {
				result.contacts = append(result.contacts, fromContact(contact))
			}
		}
	}
	if s.categories != nil {
		categories, err := s.categories.List(ctx, actor)
		if err != nil {
			return result, err
		}
		for _, category := range categories {
			if category.Active {
				result.categories = append(result.categories, selectOption{Value: category.Code + "|" + category.Name, Label: category.Name + " (" + category.Code + ")"})
			}
		}
	}
	if s.projects != nil {
		projects, err := s.projects.List(ctx, actor)
		if err != nil {
			return result, err
		}
		for _, project := range projects {
			if project.Active {
				result.projects = append(result.projects, selectOption{Value: project.Name, Label: project.Name + " (" + project.Code + ")"})
			}
		}
	}
	return result, nil
}

func categoryOptions(options []selectOption, line *lineJSON) {
	line.CategoryOptions = append([]selectOption(nil), options...)
	selected := false
	for i := range line.CategoryOptions {
		line.CategoryOptions[i].Selected = line.CategoryOptions[i].Value == line.CategoryCode+"|"+line.CategoryName
		selected = selected || line.CategoryOptions[i].Selected
	}
	if !selected && (line.CategoryCode != "" || line.CategoryName != "") {
		label := line.CategoryName
		if label != "" && line.CategoryCode != "" {
			label += " (" + line.CategoryCode + ")"
		} else if label == "" {
			label = line.CategoryCode
		}
		line.CategoryOptions = append([]selectOption{{Value: line.CategoryCode + "|" + line.CategoryName, Label: label + " (saved)", Selected: true}}, line.CategoryOptions...)
	}
}

func projectOptions(options []selectOption, current string) []selectOption {
	result := append([]selectOption(nil), options...)
	selected := false
	for i := range result {
		result[i].Selected = result[i].Value == current
		selected = selected || result[i].Selected
	}
	if !selected && current != "" {
		result = append([]selectOption{{Value: current, Label: current + " (saved)", Selected: true}}, result...)
	}
	return result
}

func (s *Server) supplierContact(r *http.Request, current session) (party.Contact, error) {
	if s.contacts == nil {
		return party.Contact{}, errors.New("contacts are not available")
	}
	contacts, err := s.contacts.List(r.Context(), current.actor)
	if err != nil {
		return party.Contact{}, err
	}
	id := r.Form.Get("contact_id")
	if id == "" {
		return party.Contact{}, errors.New("choose a saved supplier, or continue entering supplier details manually")
	}
	for _, contact := range contacts {
		if contact.ID == id && (contact.Role == party.ContactRoleSupplier || contact.Role == party.ContactRoleBoth) {
			return contact, nil
		}
	}
	return party.Contact{}, errors.New("the selected supplier is not available; choose another supplier or enter details manually")
}

func supplierSnapshot(contact party.Contact) supplierJSON {
	return supplierJSON{SupplierID: contact.ID, LegalName: contact.LegalName, TaxID: contact.TaxID, Branch: contact.Branch, Address: contact.Address}
}

func (s *Server) webExpenseSupplierSelect(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanPrepare() {
		http.Error(w, "A preparer role is required to edit expenses.", http.StatusForbidden)
		return
	}
	input := formDraft(r)
	contact, err := s.supplierContact(r, current)
	if err == nil {
		input.Supplier = supplierSnapshot(contact)
	}
	s.renderEditor(w, r, http.StatusOK, current, input, expenseJSON{ID: r.Form.Get("id"), Version: versionForm(r)}, err, nil)
}

func (s *Server) webPurchaseSupplierSelect(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanPrepare() {
		http.Error(w, "A preparer role is required to edit purchase orders.", http.StatusForbidden)
		return
	}
	record, err := s.purchaseEditorActionRecord(r, current)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	input := formPurchaseDraft(r)
	contact, err := s.supplierContact(r, current)
	if err == nil {
		input.Supplier = supplierSnapshot(contact)
	}
	s.renderPurchaseEditor(w, r, http.StatusOK, current, input, record, err, nil)
}
