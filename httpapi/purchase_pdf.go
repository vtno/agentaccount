package httpapi

import (
	"net/http"
	"strconv"

	"agentaccount/party"
)

func (s *Server) apiPurchasePDF(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	id := r.PathValue("id")
	document, err := s.purchasePDFs.Render(r.Context(), actor, id)
	if err != nil {
		s.writeServiceError(w, r, actor, id, err)
		return
	}
	writePDF(w, document.Data, document.Filename)
}

func (s *Server) webPurchasePDF(w http.ResponseWriter, r *http.Request, current session, id string) {
	document, err := s.purchasePDFs.Render(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	writePDF(w, document.Data, document.Filename)
}

func writePDF(w http.ResponseWriter, data []byte, filename string) {
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `inline; filename="`+filename+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}
