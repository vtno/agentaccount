package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"agentaccount/expense"
)

func isHTMX(r *http.Request) bool { return r.Header.Get("HX-Request") == "true" }

func redirectWeb(w http.ResponseWriter, r *http.Request, location string) {
	if isHTMX(r) {
		w.Header().Set("HX-Redirect", location)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, location, http.StatusSeeOther)
}

func (d pageData) ErrorFor(field string) string { return d.FieldErrors[field] }

func editorFieldErrors(err error) map[string]string {
	var validation *expense.ValidationError
	if !errors.As(err, &validation) {
		return nil
	}
	field := validation.Field
	if validation.Line >= 0 {
		field = fmt.Sprintf("line_%d_%s", validation.Line, validation.Field)
	}
	return map[string]string{field: err.Error()}
}

func (s *Server) webAddLine(w http.ResponseWriter, r *http.Request, current session) {
	input, err := s.formDraft(r, current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	input.Lines = append(input.Lines, lineJSON{Number: len(input.Lines) + 1, Discount: "0.00", VATTreatment: "none", VATRate: "0.00"})
	s.renderLineChange(w, r, current, input)
}

func (s *Server) webRemoveLine(w http.ResponseWriter, r *http.Request, current session) {
	input, err := s.formDraft(r, current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	index, err := strconv.Atoi(r.URL.Query().Get("index"))
	if err == nil && index >= 0 && index < len(input.Lines) {
		input.Lines = append(input.Lines[:index], input.Lines[index+1:]...)
	}
	s.renderLineChange(w, r, current, input)
}

func (s *Server) renderLineChange(w http.ResponseWriter, r *http.Request, current session, input draftJSON) {
	for i := range input.Lines {
		input.Lines[i].Number = i + 1
	}
	if isHTMX(r) {
		masterData, err := s.editorMasterData(r.Context(), current.actor)
		if err != nil {
			s.webError(w, r, current, err)
			return
		}
		for i := range input.Lines {
			categoryOptions(masterData.categories, &input.Lines[i])
		}
		s.render(w, http.StatusOK, "lines", pageData{Actor: current.actor, CSRF: current.csrf, Input: input})
		return
	}
	s.renderEditor(w, r, http.StatusOK, current, input, expenseJSON{ID: r.Form.Get("id"), Version: versionForm(r)}, nil, nil)
}
