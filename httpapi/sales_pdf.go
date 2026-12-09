package httpapi

import (
	"fmt"
	"net/http"
	"strconv"

	"agentaccount/party"
	"agentaccount/sales"
)

func (s *Server) apiSalesPDF(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	id := r.PathValue("id")
	copy, err := salesPDFCopy(r)
	if err != nil {
		s.writeServiceError(w, r, actor, id, err)
		return
	}
	document, err := s.salesPDFs.Render(r.Context(), actor, id, copy)
	if err != nil {
		s.writeServiceError(w, r, actor, id, err)
		return
	}
	writePDF(w, document.Data, document.Filename)
}

func (s *Server) webSalesPDF(w http.ResponseWriter, r *http.Request, current session, id string) {
	copy, err := salesPDFCopy(r)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	document, err := s.salesPDFs.Render(r.Context(), current.actor, id, copy)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	writePDF(w, document.Data, document.Filename)
}

func salesPDFCopy(r *http.Request) (bool, error) {
	values, present := r.URL.Query()["copy"]
	if !present {
		return false, nil
	}
	if len(values) != 1 {
		return false, sales.NewValidationError(-1, "copy", fmt.Errorf("%w: copy must be a single boolean value", sales.ErrInvalid))
	}
	copy, err := strconv.ParseBool(values[0])
	if err != nil {
		return false, sales.NewValidationError(-1, "copy", fmt.Errorf("%w: copy must be true or false", sales.ErrInvalid))
	}
	return copy, nil
}
