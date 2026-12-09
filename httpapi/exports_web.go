package httpapi

import (
	"mime"
	"net/http"
	"strconv"
	"strings"

	"agentaccount/accounting"
	"agentaccount/money"
)

type exportCountView struct {
	Sheet string
	Rows  int
}

type exportSummaryView struct {
	Measure   string
	DateBasis string
	Count     int
	Amount    string
	Currency  string
}

type exportPage struct {
	basePage
	ExportInput      accounting.ExportFilter
	ExportPreview    *accounting.ExportPreview
	ExportJob        accounting.ExportJob
	ExportCounts     []exportCountView
	ExportSummary    []exportSummaryView
	ExportWorksheets []string
	ExportAudit      []auditJSON
	Key              string
}

func exportPageData(current session, input accounting.ExportFilter) exportPage {
	return exportPage{
		basePage:         basePage{Actor: current.actor, CSRF: current.csrf, Section: "exports"},
		ExportInput:      input,
		ExportWorksheets: append([]string(nil), accounting.ExportSheets...),
		Key:              mustToken(),
	}
}

func exportSummaryViews(rows []accounting.ExportSummary) []exportSummaryView {
	result := make([]exportSummaryView, len(rows))
	for i, row := range rows {
		result[i] = exportSummaryView{Measure: row.Measure, DateBasis: row.DateBasis, Count: row.Count, Amount: money.THB(row.AmountSatang).String(), Currency: row.Currency}
	}
	return result
}

func exportCountViews(counts map[string]int) []exportCountView {
	result := make([]exportCountView, len(accounting.ExportSheets))
	for i, sheet := range accounting.ExportSheets {
		result[i] = exportCountView{Sheet: sheet, Rows: counts[sheet]}
	}
	return result
}

func exportFilterForm(r *http.Request) accounting.ExportFilter {
	return accounting.ExportFilter{
		PeriodStart: r.Form.Get("period_start"), PeriodEnd: r.Form.Get("period_end"), DateBasis: r.Form.Get("date_basis"),
		TimeZone: strings.TrimSpace(r.Form.Get("time_zone")), DocumentTypes: append([]string(nil), r.Form["document_types"]...),
		Statuses: append([]string(nil), r.Form["statuses"]...), SchemaVersion: r.Form.Get("schema_version"), Granularity: r.Form.Get("granularity"),
		IncludeInternalNotes: r.Form.Get("include_internal_notes") != "", ConfirmInternalNotes: r.Form.Get("confirm_internal_notes") != "",
	}
}

func (s *Server) exportsWebRoutes(r *webRouter) {
	if s.exports == nil {
		return
	}
	r.Group("/exports", func(r *webRouter) {
		r.Get("", s.webExports).
			Post("", s.webExportCreate).
			Post("/preview", s.webExportPreview).
			Get("/{id}", s.webExportDetail).
			Get("/{id}/download", s.webExportDownload)
	})
}

func (s *Server) webExports(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanExport() {
		http.Error(w, "An owner or accountant role is required to export accounting data.", http.StatusForbidden)
		return
	}
	filter, err := s.exports.DefaultFilter(r.Context(), current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	s.render(w, http.StatusOK, "exports", exportPageData(current, filter))
}

func (s *Server) webExportPreview(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanExport() {
		http.Error(w, "An owner or accountant role is required to export accounting data.", http.StatusForbidden)
		return
	}
	input := exportFilterForm(r)
	data := exportPageData(current, input)
	actor := current.actor
	actor.AgentID = "browser-session"
	preview, err := s.exports.Preview(r.Context(), actor, input)
	if err != nil {
		data.Error = err.Error()
		status := http.StatusBadRequest
		if isHTMX(r) {
			status = http.StatusOK
		}
		s.render(w, status, "exports", data)
		return
	}
	data.ExportInput, data.ExportPreview = preview.Filter, &preview
	data.ExportCounts, data.ExportSummary = exportCountViews(preview.RowCounts), exportSummaryViews(preview.Summary)
	s.render(w, http.StatusOK, "exports", data)
}

func (s *Server) webExportCreate(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanExport() {
		http.Error(w, "An owner or accountant role is required to export accounting data.", http.StatusForbidden)
		return
	}
	input := exportFilterForm(r)
	actor := current.actor
	actor.AgentID = "browser-session"
	job, err := s.exports.Create(r.Context(), actor, input, r.Form.Get("idempotency_key"))
	if err != nil {
		if job.ID != "" && job.Status == accounting.ExportFailed {
			events, _ := s.exports.Audit(r.Context(), actor, job.ID)
			status := http.StatusInternalServerError
			if isHTMX(r) {
				status = http.StatusOK
				w.Header().Set("HX-Push-Url", "/exports/"+job.ID)
			}
			s.renderExportJob(w, r, current, job, fromAudit(events), status)
			return
		}
		data := exportPageData(current, input)
		data.Error = err.Error()
		status := http.StatusBadRequest
		if isHTMX(r) {
			status = http.StatusOK
		}
		s.render(w, status, "exports", data)
		return
	}
	if isHTMX(r) {
		events, auditErr := s.exports.Audit(r.Context(), actor, job.ID)
		if auditErr != nil {
			s.webError(w, r, current, auditErr)
			return
		}
		w.Header().Set("HX-Push-Url", "/exports/"+job.ID)
		s.renderExportJob(w, r, current, job, fromAudit(events), http.StatusOK)
		return
	}
	redirectWeb(w, r, "/exports/"+job.ID)
}

func (s *Server) webExportDetail(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanExport() {
		http.Error(w, "An owner or accountant role is required to export accounting data.", http.StatusForbidden)
		return
	}
	id := r.PathValue("id")
	actor := current.actor
	actor.AgentID = "browser-session"
	job, err := s.exports.Get(r.Context(), actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	events, err := s.exports.Audit(r.Context(), actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	s.renderExportJob(w, r, current, job, fromAudit(events), http.StatusOK)
}

func (s *Server) webExportDownload(w http.ResponseWriter, r *http.Request, current session) {
	if !current.actor.CanExport() {
		http.Error(w, "An owner or accountant role is required to export accounting data.", http.StatusForbidden)
		return
	}
	actor := current.actor
	actor.AgentID = "browser-session"
	job, workbook, err := s.exports.Download(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	w.Header().Set("Content-Type", xlsxContentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": job.Filename}))
	w.Header().Set("Content-Length", strconv.Itoa(len(workbook)))
	w.Header().Set("X-Checksum-Sha256", job.ChecksumSHA256)
	_, _ = w.Write(workbook)
}

func (s *Server) renderExportJob(w http.ResponseWriter, r *http.Request, current session, job accounting.ExportJob, events []auditJSON, status int) {
	data := exportPageData(current, job.Filter)
	data.ExportJob, data.ExportAudit = job, events
	data.ExportCounts, data.ExportSummary = exportCountViews(job.RowCounts), exportSummaryViews(job.Summary)
	if job.Status == accounting.ExportFailed {
		data.Error = job.Error
	}
	s.render(w, status, "export-detail", data)
}

const xlsxContentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
