package httpapi

import (
	"net/http"
	"strings"

	"agentaccount/document"
)

func (s *Server) webSettingsCompany(w http.ResponseWriter, r *http.Request, current session) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	profile, err := s.settings.Profile(r.Context(), current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	s.render(w, http.StatusOK, "company-settings", pageData{
		Actor: current.actor, CSRF: current.csrf, Section: "settings", Company: fromCompany(profile),
	})
}

func (s *Server) webSettingsNumbering(w http.ResponseWriter, r *http.Request, current session, rawType string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	documentType := document.Type(strings.TrimSpace(rawType))
	if documentType != document.TypeExpense && documentType != document.TypePurchaseOrder {
		http.Error(w, "Unknown numbering document type.", http.StatusBadRequest)
		return
	}
	policy, err := s.settings.NumberingPolicy(r.Context(), current.actor, documentType)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	s.render(w, http.StatusOK, "numbering-settings", pageData{
		Actor: current.actor, CSRF: current.csrf, Section: "settings", Numbering: fromNumbering(policy),
	})
}
