package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"agentaccount/accounting"
	"agentaccount/document"
	"agentaccount/party"
)

type numberingForm struct {
	Prefix        string
	PeriodRule    string
	NextValue     string
	Format        string
	FormatVersion string
}

func (s *Server) settingsWebRoutes(r *webRouter) {
	if s.settings == nil {
		return
	}
	r.Group("/settings", func(r *webRouter) {
		r.Get("/company", s.webSettingsCompanyForm).
			Post("/company", s.webSettingsCompanyUpdate).
			Get("/numbering/{type}", func(w http.ResponseWriter, req *http.Request, current session) {
				s.webSettingsNumberingForm(w, req, current, req.PathValue("type"))
			}).
			Post("/numbering/{type}", func(w http.ResponseWriter, req *http.Request, current session) {
				s.webSettingsNumberingUpdate(w, req, current, req.PathValue("type"))
			})
	})
}

func (s *Server) webSettingsCompanyForm(w http.ResponseWriter, r *http.Request, current session) {
	profile, err := s.settings.Profile(r.Context(), current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	view := fromCompany(profile)
	s.renderCompanySettings(w, r, http.StatusOK, current, view, view, nil)
}

func (s *Server) webSettingsCompanyUpdate(w http.ResponseWriter, r *http.Request, current session) {
	profile, err := s.settings.Profile(r.Context(), current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	input := fromCompany(profile)
	if err = s.settings.AuthorizeUpdate(current.actor); err != nil {
		s.renderCompanySettings(w, r, settingsWebStatus(err), current, fromCompany(profile), input, err)
		return
	}
	input = companyForm(r)
	if strings.TrimSpace(r.Form.Get("idempotency_key")) == "" {
		err = party.NewValidationError("idempotency_key", fmt.Errorf("%w: an idempotency key is required", party.ErrInvalid))
	}
	version, versionErr := expectedVersion(r.Form.Get("version"))
	if err == nil && versionErr != nil {
		err = party.NewValidationError("version", fmt.Errorf("%w: version must be a positive whole number", party.ErrInvalid))
	}
	if err == nil {
		_, err = s.settings.UpdateProfile(r.Context(), current.actor, version, party.CompanyProfile{
			LegalName: input.LegalName, Address: input.Address, TaxID: input.TaxID, Branch: input.Branch,
			OutputLanguage: input.OutputLanguage, Currency: input.Currency, TimeZone: input.TimeZone,
			ContactEmail: input.ContactEmail, Website: input.Website, IncludeSignature: input.IncludeSignature,
			IncludeStamp: input.IncludeStamp,
		}, r.Form.Get("idempotency_key"))
	}
	if err == nil {
		redirectWeb(w, r, "/settings/company?saved=1")
		return
	}
	if errors.Is(err, accounting.ErrConflict) || errors.Is(err, accounting.ErrIdempotencyConflict) {
		latest, getErr := s.settings.Profile(r.Context(), current.actor)
		if getErr != nil {
			s.webError(w, r, current, getErr)
			return
		}
		profile = latest
		r.Form.Set("idempotency_key", mustToken())
		err = fmt.Errorf("%w: company settings changed before this save; current version is %d; your submitted values are preserved and were not saved; review them before saving again", accounting.ErrConflict, profile.Version)
	}
	s.renderCompanySettings(w, r, settingsWebStatus(err), current, fromCompany(profile), input, err)
}

type companySettingsPage struct {
	basePage
	evidencePage
	Company      companyJSON
	CompanyInput companyJSON
	Key          string
}

type numberingSettingsPage struct {
	basePage
	Numbering      numberingJSON
	NumberingInput numberingForm
	Key            string
}

func (s *Server) renderCompanySettings(w http.ResponseWriter, r *http.Request, status int, current session, profile, input companyJSON, validation error) {
	success := ""
	if r.Method == http.MethodGet && r.URL.Query().Get("saved") == "1" {
		success = "Company profile saved."
	}
	if kind := r.URL.Query().Get("asset"); r.Method == http.MethodGet && document.ValidAssetKind(document.AssetKind(kind)) {
		success = "Company " + kind + " updated."
	}
	key := r.Form.Get("idempotency_key")
	if strings.TrimSpace(key) == "" {
		key = mustToken()
	}
	data := companySettingsPage{
		basePage:     basePage{Actor: current.actor, CSRF: current.csrf, Section: "settings", Error: settingsWebError(validation, status), FieldErrors: companyFieldErrors(validation), Success: success},
		Company:      profile,
		CompanyInput: input,
		Key:          key,
	}
	if s.attachments != nil {
		records, err := s.attachments.ListCompanyAssets(r.Context(), current.actor)
		if err != nil {
			s.webError(w, r, current, err)
			return
		}
		currentIDs := map[string]bool{profile.LogoAssetID: true, profile.SignatureAssetID: true, profile.StampAssetID: true}
		delete(currentIDs, "")
		current := make([]document.Attachment, 0, len(currentIDs))
		for _, record := range records {
			if currentIDs[record.ID] {
				current = append(current, record)
			}
		}
		data.EvidenceEnabled = true
		data.Attachments = attachmentViews(current)
	}
	s.render(w, status, "company-settings", data)
}

func companyForm(r *http.Request) companyJSON {
	return companyJSON{
		LegalName: r.Form.Get("legal_name"), Address: r.Form.Get("address"), TaxID: r.Form.Get("tax_id"), Branch: r.Form.Get("branch"),
		OutputLanguage: r.Form.Get("output_language"), Currency: r.Form.Get("currency"), TimeZone: r.Form.Get("time_zone"),
		ContactEmail: r.Form.Get("contact_email"), Website: r.Form.Get("website"),
		IncludeSignature: r.Form.Get("include_signature") == "on", IncludeStamp: r.Form.Get("include_stamp") == "on",
	}
}

func (s *Server) loadNumberingPolicy(w http.ResponseWriter, r *http.Request, current session, rawType string) (document.Type, document.NumberingPolicy, bool) {
	documentType := document.Type(strings.TrimSpace(rawType))
	if documentType != document.TypeExpense && documentType != document.TypePurchaseOrder {
		http.Error(w, "Unknown numbering document type.", http.StatusBadRequest)
		return "", document.NumberingPolicy{}, false
	}
	policy, err := s.settings.NumberingPolicy(r.Context(), current.actor, documentType)
	if err != nil {
		s.webError(w, r, current, err)
		return "", document.NumberingPolicy{}, false
	}
	return documentType, policy, true
}

func (s *Server) webSettingsNumberingForm(w http.ResponseWriter, r *http.Request, current session, rawType string) {
	_, policy, ok := s.loadNumberingPolicy(w, r, current, rawType)
	if !ok {
		return
	}
	view := fromNumbering(policy)
	s.renderNumberingSettings(w, r, http.StatusOK, current, view, numberingFormFromJSON(view), nil)
}

func (s *Server) webSettingsNumberingUpdate(w http.ResponseWriter, r *http.Request, current session, rawType string) {
	documentType, policy, ok := s.loadNumberingPolicy(w, r, current, rawType)
	if !ok {
		return
	}
	input := numberingFormFromJSON(fromNumbering(policy))
	err := s.settings.AuthorizeUpdate(current.actor)
	if err != nil {
		s.renderNumberingSettings(w, r, settingsWebStatus(err), current, fromNumbering(policy), input, err)
		return
	}
	input = numberingForm{
		Prefix: r.Form.Get("prefix"), PeriodRule: r.Form.Get("period_rule"), NextValue: r.Form.Get("next_value"),
		Format: r.Form.Get("format"), FormatVersion: r.Form.Get("format_version"),
	}
	if strings.TrimSpace(r.Form.Get("idempotency_key")) == "" {
		err = document.NewValidationError(-1, "idempotency_key", fmt.Errorf("%w: an idempotency key is required", document.ErrInvalid))
	}
	version, versionErr := expectedVersion(r.Form.Get("version"))
	if err == nil && versionErr != nil {
		err = document.NewValidationError(-1, "version", fmt.Errorf("%w: version must be a positive whole number", document.ErrInvalid))
	}
	nextValue, nextErr := strconv.ParseUint(input.NextValue, 10, 64)
	if err == nil && (nextErr != nil || nextValue == 0) {
		err = document.NewValidationError(-1, "next_value", fmt.Errorf("%w: next_value must be a positive whole number", document.ErrInvalid))
	}
	formatVersion, formatErr := strconv.ParseUint(input.FormatVersion, 10, 64)
	if err == nil && formatErr != nil {
		err = document.NewValidationError(-1, "format_version", fmt.Errorf("%w: format_version must be a whole number", document.ErrInvalid))
	}
	if err == nil {
		_, err = s.settings.UpdateNumberingPolicy(r.Context(), current.actor, version, document.NumberingPolicy{
			DocumentType: documentType, Prefix: input.Prefix, PeriodRule: document.NumberingPeriodRule(input.PeriodRule),
			NextValue: nextValue, Format: input.Format, FormatVersion: formatVersion,
		}, r.Form.Get("idempotency_key"))
	}
	if err == nil {
		redirectWeb(w, r, "/settings/numbering/"+string(documentType)+"?saved=1")
		return
	}
	if errors.Is(err, accounting.ErrConflict) || errors.Is(err, accounting.ErrIdempotencyConflict) {
		latest, getErr := s.settings.NumberingPolicy(r.Context(), current.actor, documentType)
		if getErr != nil {
			s.webError(w, r, current, getErr)
			return
		}
		policy = latest
		r.Form.Set("idempotency_key", mustToken())
		err = fmt.Errorf("%w: numbering settings changed before this save; current version is %d; your submitted values are preserved and were not saved; review them before saving again", accounting.ErrConflict, policy.Version)
	}
	s.renderNumberingSettings(w, r, settingsWebStatus(err), current, fromNumbering(policy), input, err)
}

func (s *Server) renderNumberingSettings(w http.ResponseWriter, r *http.Request, status int, current session, policy numberingJSON, input numberingForm, validation error) {
	success := ""
	if r.Method == http.MethodGet && r.URL.Query().Get("saved") == "1" {
		success = "Numbering settings saved."
	}
	key := r.Form.Get("idempotency_key")
	if strings.TrimSpace(key) == "" {
		key = mustToken()
	}
	s.render(w, status, "numbering-settings", numberingSettingsPage{
		basePage:       basePage{Actor: current.actor, CSRF: current.csrf, Section: "settings", Error: settingsWebError(validation, status), FieldErrors: numberingFieldErrors(validation), Success: success},
		Numbering:      policy,
		NumberingInput: input,
		Key:            key,
	})
}

func numberingFormFromJSON(policy numberingJSON) numberingForm {
	return numberingForm{
		Prefix: policy.Prefix, PeriodRule: policy.PeriodRule, NextValue: strconv.FormatUint(policy.NextValue, 10),
		Format: policy.Format, FormatVersion: strconv.FormatUint(policy.FormatVersion, 10),
	}
}

func settingsWebError(err error, status int) string {
	if err == nil {
		return ""
	}
	if status >= http.StatusInternalServerError {
		return "The settings could not be saved. Try again."
	}
	return err.Error()
}

func companyFieldErrors(err error) map[string]string {
	var validation *party.ValidationError
	if errors.As(err, &validation) {
		return map[string]string{validation.Field: err.Error()}
	}
	return nil
}

func numberingFieldErrors(err error) map[string]string {
	var validation *document.ValidationError
	if errors.As(err, &validation) {
		return map[string]string{validation.Field: err.Error()}
	}
	return nil
}

func settingsWebStatus(err error) int {
	switch {
	case err == nil:
		return http.StatusOK
	case errors.Is(err, party.ErrPermission):
		return http.StatusForbidden
	case errors.Is(err, accounting.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, accounting.ErrConflict), errors.Is(err, accounting.ErrIdempotencyConflict):
		return http.StatusConflict
	case errors.Is(err, party.ErrInvalid), errors.Is(err, document.ErrInvalid):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}
