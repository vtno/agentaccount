package httpapi

import (
	"errors"
	"mime"
	"net/http"
	"strconv"

	"agentaccount/accounting"
	"agentaccount/party"
)

type exportJSON struct {
	accounting.ExportJob
	NextActions []actionJSON `json:"next_actions"`
}

func fromExportJob(job accounting.ExportJob) exportJSON {
	actions := []actionJSON{{Action: "get", Method: http.MethodGet, Href: "/api/v1/exports/" + job.ID}}
	if job.Status == accounting.ExportSucceeded && !job.Expired {
		actions = append(actions, actionJSON{Action: "download", Method: http.MethodGet, Href: "/api/v1/exports/" + job.ID + "/content"})
	}
	return exportJSON{ExportJob: job, NextActions: actions}
}

func (s *Server) exportAPIRoutes(r *apiRouter) {
	if s.exports == nil {
		return
	}
	r.Group("/exports", func(r *apiRouter) {
		r.Post("/preview", s.apiExportPreview).
			Post("", s.apiExportCreate).
			Get("/{id}", s.apiGetExport).
			Get("/{id}/content", s.apiDownloadExport).
			Get("/{id}/audit", s.apiExportAudit)
	})
}

func (s *Server) apiExportPreview(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	var filter accounting.ExportFilter
	if err := decodeJSON(r, &filter); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_json", err.Error(), nil)
		return
	}
	preview, err := s.exports.Preview(r.Context(), actor, filter)
	if err != nil {
		writeExportError(w, err, accounting.ExportJob{})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"preview":      preview,
		"next_actions": []actionJSON{{Action: "create", Method: http.MethodPost, Href: "/api/v1/exports"}},
	})
}

func (s *Server) apiExportCreate(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	var filter accounting.ExportFilter
	if err := decodeJSON(r, &filter); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_json", err.Error(), nil)
		return
	}
	job, err := s.exports.Create(r.Context(), actor, filter, r.Header.Get("Idempotency-Key"))
	if err != nil {
		writeExportError(w, err, job)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"export": fromExportJob(job)})
}

func (s *Server) apiGetExport(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	job, err := s.exports.Get(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		writeExportError(w, err, job)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"export": fromExportJob(job)})
}

func (s *Server) apiDownloadExport(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	job, workbook, err := s.exports.Download(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		writeExportError(w, err, job)
		return
	}
	w.Header().Set("Content-Type", xlsxContentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": job.Filename}))
	w.Header().Set("Content-Length", strconv.Itoa(len(workbook)))
	w.Header().Set("X-Checksum-Sha256", job.ChecksumSHA256)
	_, _ = w.Write(workbook)
}

func (s *Server) apiExportAudit(w http.ResponseWriter, r *http.Request, actor party.Actor) {
	events, err := s.exports.Audit(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		writeExportError(w, err, accounting.ExportJob{})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"audit_events": fromAudit(events)})
}

func writeExportError(w http.ResponseWriter, err error, job accounting.ExportJob) {
	status, code := http.StatusInternalServerError, "internal_error"
	switch {
	case errors.Is(err, accounting.ErrExportPermission):
		status, code = http.StatusForbidden, "permission_denied"
	case errors.Is(err, accounting.ErrExportInvalid):
		status, code = http.StatusBadRequest, "validation_failed"
	case errors.Is(err, accounting.ErrExportTooLarge):
		status, code = http.StatusRequestEntityTooLarge, "export_too_large"
	case errors.Is(err, accounting.ErrExportExpired):
		status, code = http.StatusGone, "export_expired"
	case errors.Is(err, accounting.ErrExportNotReady):
		status, code = http.StatusConflict, "export_not_ready"
	case errors.Is(err, accounting.ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, accounting.ErrConflict), errors.Is(err, accounting.ErrIdempotencyConflict):
		status, code = http.StatusConflict, "conflict"
	}
	message := "The export could not be generated."
	if status < 500 {
		message = err.Error()
	}
	body := map[string]any{"error": errorDetail{Code: code, Message: message}}
	if job.ID != "" {
		body["export"] = fromExportJob(job)
	}
	writeJSON(w, status, body)
}
