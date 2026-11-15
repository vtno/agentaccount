package httpapi

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

var indexedFieldError = regexp.MustCompile(`lines\[(\d+)\]\.([a-z_]+)`)
var numberedLineError = regexp.MustCompile(`line (\d+)`)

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

func editorFieldErrors(message string) map[string]string {
	if message == "" {
		return nil
	}
	result := map[string]string{}
	lower := strings.ToLower(message)
	if match := indexedFieldError.FindStringSubmatch(lower); len(match) == 3 {
		result["line_"+match[1]+"_"+match[2]] = message
	}
	if match := numberedLineError.FindStringSubmatch(lower); len(match) == 2 {
		index, _ := strconv.Atoi(match[1])
		field := "description"
		for _, candidate := range []string{"quantity", "unit_price", "unit", "discount", "vat"} {
			if strings.Contains(lower, candidate) {
				field = candidate
				break
			}
		}
		result[fmt.Sprintf("line_%d_%s", index-1, field)] = message
	}
	for _, field := range []string{"supplier_name", "supplier_id", "document_date", "supplier_document_number", "withholding_rate"} {
		if strings.Contains(lower, field) {
			result[field] = message
		}
	}
	if strings.Contains(lower, "supplier") && !strings.Contains(lower, "supplier document") {
		result["supplier_name"] = message
	}
	if strings.Contains(lower, "document date") {
		result["document_date"] = message
	}
	return result
}

func (s *Server) webAddLine(w http.ResponseWriter, r *http.Request, current session) {
	input := formDraft(r)
	input.Lines = append(input.Lines, lineJSON{Number: len(input.Lines) + 1, Discount: "0.00", VATTreatment: "none", VATRate: "0.00"})
	s.renderLineChange(w, r, current, input)
}

func (s *Server) webRemoveLine(w http.ResponseWriter, r *http.Request, current session) {
	input := formDraft(r)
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
		s.render(w, http.StatusOK, "lines", pageData{Actor: current.actor, CSRF: current.csrf, Input: input})
		return
	}
	s.renderEditor(w, r, http.StatusOK, current, input, expenseJSON{ID: r.Form.Get("id"), Version: versionForm(r)}, "", nil)
}
