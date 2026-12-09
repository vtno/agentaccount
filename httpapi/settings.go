package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"agentaccount/accounting"
	"agentaccount/document"
	"agentaccount/party"
)

type companyJSON struct {
	CompanyID        string `json:"company_id"`
	LegalName        string `json:"legal_name"`
	Address          string `json:"address"`
	TaxID            string `json:"tax_id"`
	Branch           string `json:"branch"`
	OutputLanguage   string `json:"output_language"`
	Currency         string `json:"currency"`
	TimeZone         string `json:"time_zone"`
	ContactEmail     string `json:"contact_email"`
	Website          string `json:"website"`
	IncludeSignature bool   `json:"include_signature"`
	IncludeStamp     bool   `json:"include_stamp"`
	LogoAssetID      string `json:"logo_asset_id,omitempty"`
	SignatureAssetID string `json:"signature_asset_id,omitempty"`
	StampAssetID     string `json:"stamp_asset_id,omitempty"`
	CreatedAt        string `json:"created_at"`
	UpdatedAt        string `json:"updated_at"`
	Version          uint64 `json:"version"`
}

type companyUpdateJSON struct {
	ExpectedVersion  uint64 `json:"expected_version"`
	LegalName        string `json:"legal_name"`
	Address          string `json:"address"`
	TaxID            string `json:"tax_id"`
	Branch           string `json:"branch"`
	OutputLanguage   string `json:"output_language"`
	Currency         string `json:"currency"`
	TimeZone         string `json:"time_zone"`
	ContactEmail     string `json:"contact_email"`
	Website          string `json:"website"`
	IncludeSignature bool   `json:"include_signature"`
	IncludeStamp     bool   `json:"include_stamp"`
}

type numberingJSON struct {
	ID            string `json:"id"`
	CompanyID     string `json:"company_id"`
	DocumentType  string `json:"document_type"`
	Prefix        string `json:"prefix"`
	PeriodRule    string `json:"period_rule"`
	NextValue     uint64 `json:"next_value"`
	Format        string `json:"format"`
	FormatVersion uint64 `json:"format_version"`
	Version       uint64 `json:"version"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

type numberingUpdateJSON struct {
	ExpectedVersion uint64 `json:"expected_version"`
	Prefix          string `json:"prefix"`
	PeriodRule      string `json:"period_rule"`
	NextValue       uint64 `json:"next_value"`
	Format          string `json:"format"`
	FormatVersion   uint64 `json:"format_version"`
}

func (s *Server) settingsAPIRoutes(r *apiRouter) {
	if s.settings == nil {
		return
	}
	r.Group("/settings", func(r *apiRouter) {
		r.Get("/company", s.apiGetCompanySettings).
			Patch("/company", s.apiUpdateCompanySettings).
			Get("/numbering/{type}", s.apiGetNumberingSettings).
			Patch("/numbering/{type}", s.apiUpdateNumberingSettings)
	})
}

func (s *Server) apiGetCompanySettings(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	profile, err := s.settings.Profile(r.Context(), actor)
	if err != nil {
		s.writeSettingsError(w, r, actor, "", err)
		return
	}
	writeJSON(w, http.StatusOK, companySettingsResponse(profile, actor))
}

func (s *Server) apiUpdateCompanySettings(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	var input companyUpdateJSON
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_json", err.Error(), nil)
		return
	}
	profile, err := s.settings.UpdateProfile(r.Context(), actor, input.ExpectedVersion, party.CompanyProfile{
		LegalName: input.LegalName, Address: input.Address, TaxID: input.TaxID, Branch: input.Branch,
		OutputLanguage: input.OutputLanguage, Currency: input.Currency, TimeZone: input.TimeZone,
		ContactEmail: input.ContactEmail, Website: input.Website, IncludeSignature: input.IncludeSignature,
		IncludeStamp: input.IncludeStamp,
	}, r.Header.Get("Idempotency-Key"))
	if err != nil {
		s.writeSettingsError(w, r, actor, "", err)
		return
	}
	writeJSON(w, http.StatusOK, companySettingsResponse(profile, actor))
}

func parseNumberingDocumentType(w http.ResponseWriter, rawType string) (document.Type, bool) {
	documentType := document.Type(strings.TrimSpace(rawType))
	if documentType != document.TypeExpense && documentType != document.TypePurchaseOrder {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: errorDetail{
			Code: "validation_failed", Message: "document_type must be expense or purchase_order", Field: "document_type",
		}})
		return "", false
	}
	return documentType, true
}

func (s *Server) apiGetNumberingSettings(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	documentType, ok := parseNumberingDocumentType(w, r.PathValue("type"))
	if !ok {
		return
	}
	policy, err := s.settings.NumberingPolicy(r.Context(), actor, documentType)
	if err != nil {
		s.writeSettingsError(w, r, actor, documentType, err)
		return
	}
	writeJSON(w, http.StatusOK, numberingSettingsResponse(policy, actor))
}

func (s *Server) apiUpdateNumberingSettings(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	documentType, ok := parseNumberingDocumentType(w, r.PathValue("type"))
	if !ok {
		return
	}
	var input numberingUpdateJSON
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_json", err.Error(), nil)
		return
	}
	policy, err := s.settings.UpdateNumberingPolicy(r.Context(), actor, input.ExpectedVersion, document.NumberingPolicy{
		DocumentType: documentType, Prefix: input.Prefix, PeriodRule: document.NumberingPeriodRule(input.PeriodRule),
		NextValue: input.NextValue, Format: input.Format, FormatVersion: input.FormatVersion,
	}, r.Header.Get("Idempotency-Key"))
	if err != nil {
		s.writeSettingsError(w, r, actor, documentType, err)
		return
	}
	writeJSON(w, http.StatusOK, numberingSettingsResponse(policy, actor))
}

func (s *Server) writeSettingsError(w http.ResponseWriter, r *http.Request, actor party.Actor, documentType document.Type, err error) {
	status, code := http.StatusInternalServerError, "internal_error"
	switch {
	case errors.Is(err, party.ErrPermission):
		status, code = http.StatusForbidden, "permission_denied"
	case errors.Is(err, party.ErrInvalid), errors.Is(err, document.ErrInvalid):
		status, code = http.StatusBadRequest, "validation_failed"
	case errors.Is(err, accounting.ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, accounting.ErrConflict), errors.Is(err, accounting.ErrIdempotencyConflict):
		status, code = http.StatusConflict, "conflict"
	}
	message := "The request could not be completed."
	if status < 500 {
		message = err.Error()
	}
	detail := errorDetail{Code: code, Message: message}
	var companyValidation *party.ValidationError
	if errors.As(err, &companyValidation) {
		detail.Field = companyValidation.Field
	}
	var numberingValidation *document.ValidationError
	if errors.As(err, &numberingValidation) {
		detail.Field = numberingValidation.Field
		if numberingValidation.Line >= 0 {
			detail.LineIndex = &numberingValidation.Line
		}
	}
	if status == http.StatusConflict {
		if documentType == "" {
			if current, getErr := s.settings.Profile(r.Context(), actor); getErr == nil {
				detail.CurrentVersion = current.Version
			}
		} else if current, getErr := s.settings.NumberingPolicy(r.Context(), actor, documentType); getErr == nil {
			detail.CurrentVersion = current.Version
		}
	}
	writeJSON(w, status, errorBody{Error: detail})
}

func companySettingsResponse(profile party.CompanyProfile, actor party.Actor) map[string]any {
	actions := []actionJSON{}
	if actor.Authenticated() && actor.Role == party.RoleOwner {
		actions = append(actions, actionJSON{
			Action: "update_company", Method: http.MethodPatch, Href: "/api/v1/settings/company", ExpectedVersion: profile.Version,
		})
	}
	return map[string]any{
		"company": fromCompany(profile), "summary": fmt.Sprintf("Company profile for %s", profile.LegalName),
		"web_url": "/settings/company", "next_actions": actions,
	}
}

func numberingSettingsResponse(policy document.NumberingPolicy, actor party.Actor) map[string]any {
	actions := []actionJSON{}
	path := "/settings/numbering/" + string(policy.DocumentType)
	if actor.Authenticated() && actor.Role == party.RoleOwner {
		actions = append(actions, actionJSON{
			Action: "update_numbering", Method: http.MethodPatch, Href: "/api/v1" + path, ExpectedVersion: policy.Version,
		})
	}
	return map[string]any{
		"numbering": fromNumbering(policy),
		"summary":   fmt.Sprintf("%s numbering uses prefix %s and next value %d.", policy.DocumentType, policy.Prefix, policy.NextValue),
		"web_url":   path, "next_actions": actions,
	}
}

func fromCompany(profile party.CompanyProfile) companyJSON {
	return companyJSON{
		CompanyID: profile.CompanyID, LegalName: profile.LegalName, Address: profile.Address, TaxID: profile.TaxID,
		Branch: profile.Branch, OutputLanguage: profile.OutputLanguage, Currency: profile.Currency, TimeZone: profile.TimeZone,
		ContactEmail: profile.ContactEmail, Website: profile.Website, IncludeSignature: profile.IncludeSignature,
		IncludeStamp: profile.IncludeStamp, LogoAssetID: profile.LogoAssetID, SignatureAssetID: profile.SignatureAssetID,
		StampAssetID: profile.StampAssetID, CreatedAt: profile.CreatedAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt: profile.UpdatedAt.UTC().Format(time.RFC3339Nano), Version: profile.Version,
	}
}

func fromNumbering(policy document.NumberingPolicy) numberingJSON {
	return numberingJSON{
		ID: policy.ID, CompanyID: policy.CompanyID, DocumentType: string(policy.DocumentType), Prefix: policy.Prefix,
		PeriodRule: string(policy.PeriodRule), NextValue: policy.NextValue, Format: policy.Format,
		FormatVersion: policy.FormatVersion, Version: policy.Version,
		CreatedAt: policy.CreatedAt.UTC().Format(time.RFC3339Nano), UpdatedAt: policy.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
}
