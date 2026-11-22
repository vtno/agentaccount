package httpapi

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"

	"agentaccount/masterdata"
	"agentaccount/party"
)

type selectOption struct {
	Value    string
	Label    string
	Code     string
	Name     string
	Selected bool
}

type editorMasterData struct {
	contacts      []contactJSON
	customers     []contactJSON
	categories    []selectOption
	projects      []selectOption
	salesProjects []selectOption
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
			if contact.Role == party.ContactRoleCustomer || contact.Role == party.ContactRoleBoth {
				result.customers = append(result.customers, fromContact(contact))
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
				result.categories = append(result.categories, selectOption{Value: category.ID, Label: category.Name + " (" + category.Code + ")", Code: category.Code, Name: category.Name})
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
				result.salesProjects = append(result.salesProjects, selectOption{Value: project.ID, Label: project.Name + " (" + project.Code + ")"})
			}
		}
	}
	return result, nil
}

func categoryOptions(options []selectOption, line *lineJSON) {
	line.CategoryOptions = append([]selectOption(nil), options...)
	selected := false
	for i := range line.CategoryOptions {
		line.CategoryOptions[i].Selected = line.CategoryOptions[i].Code == line.CategoryCode && line.CategoryOptions[i].Name == line.CategoryName
		selected = selected || line.CategoryOptions[i].Selected
	}
	if !selected && (line.CategoryCode != "" || line.CategoryName != "") {
		label := line.CategoryName
		if label != "" && line.CategoryCode != "" {
			label += " (" + line.CategoryCode + ")"
		} else if label == "" {
			label = line.CategoryCode
		}
		line.CategoryOptions = append([]selectOption{{Value: legacyCategoryValue(line.CategoryCode, line.CategoryName), Label: label + " (saved)", Selected: true}}, line.CategoryOptions...)
	}
}

const legacyCategoryPrefix = "legacy:"

func legacyCategoryValue(code, name string) string {
	encode := base64.RawURLEncoding.EncodeToString
	return legacyCategoryPrefix + encode([]byte(code)) + ":" + encode([]byte(name))
}

func parseCategoryValue(value string, categories []masterdata.Category) (string, string) {
	if encoded, ok := strings.CutPrefix(value, legacyCategoryPrefix); ok {
		code, name, _ := strings.Cut(encoded, ":")
		decodedCode, codeErr := base64.RawURLEncoding.DecodeString(code)
		decodedName, nameErr := base64.RawURLEncoding.DecodeString(name)
		if codeErr == nil && nameErr == nil {
			return string(decodedCode), string(decodedName)
		}
		return "", ""
	}
	for _, category := range categories {
		if category.Active && category.ID == value {
			return category.Code, category.Name
		}
	}
	code, name, _ := strings.Cut(value, "|")
	return code, name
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
	input, err := s.formDraft(r, current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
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
	input, err := s.formPurchaseDraft(r, current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	contact, err := s.supplierContact(r, current)
	if err == nil {
		input.Supplier = supplierSnapshot(contact)
	}
	s.renderPurchaseEditor(w, r, http.StatusOK, current, input, record, err, nil)
}
