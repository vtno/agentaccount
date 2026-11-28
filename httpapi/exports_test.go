package httpapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/httpapi"
	"agentaccount/party"
	"agentaccount/sqlite"
	"agentaccount/xlsxexport"

	"github.com/xuri/excelize/v2"
)

const exportAPIFilter = `{"period_start":"2026-11-01","period_end":"2026-11-30","date_basis":"document_date","time_zone":"Asia/Bangkok","schema_version":"1.0","granularity":"document_and_lines"}`

func exportFromBody(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	job, ok := body["export"].(map[string]any)
	if !ok {
		t.Fatalf("missing export: %+v", body)
	}
	return job
}

func approveExpenseForExport(t *testing.T, handler http.Handler) {
	t.Helper()
	response, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "export-expense-create", expenseInput)
	if response.Code != http.StatusCreated {
		t.Fatalf("expense create = %d %s", response.Code, response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/exp-test-001/submit", "preparer-token", "export-expense-submit", `{"expected_version":1}`)
	if response.Code != http.StatusOK {
		t.Fatalf("expense submit = %d %s", response.Code, response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/exp-test-001/approve", "approver-token", "export-expense-approve", `{"expected_version":2}`)
	if response.Code != http.StatusOK {
		t.Fatalf("expense approve = %d %s", response.Code, response.Body.String())
	}
}

func rawExportContent(t *testing.T, handler http.Handler, token, id string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/exports/"+id+"/content", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("X-Agent-ID", "agent-e2e")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func openExportWorkbook(t *testing.T, content []byte) *excelize.File {
	t.Helper()
	file, err := excelize.OpenReader(bytes.NewReader(content))
	if err != nil {
		t.Fatalf("open XLSX: %v", err)
	}
	t.Cleanup(func() { file.Close() })
	return file
}

func TestHTTPAccountantExportLifecycleAuthorizationAndWorkbook(t *testing.T) {
	handler := testServer(t)
	approveExpenseForExport(t, handler)

	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/exports/preview", "owner-token", "", exportAPIFilter)
	if response.Code != http.StatusOK {
		t.Fatalf("preview = %d %s", response.Code, response.Body.String())
	}
	preview := body["preview"].(map[string]any)
	counts := preview["row_counts"].(map[string]any)
	if preview["reconciled"] != true || counts["ExpenseReport"] != float64(1) || counts["ExpenseLines"] != float64(2) || counts["Tax"] != float64(2) || counts["Manifest"] != float64(20) || len(preview["worksheets"].([]any)) != 7 {
		t.Fatalf("preview = %+v", preview)
	}
	for _, token := range []string{"preparer-token", "approver-token"} {
		response, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/exports/preview", token, "", exportAPIFilter)
		if response.Code != http.StatusForbidden {
			t.Fatalf("%s preview = %d", token, response.Code)
		}
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/exports/preview", "owner-token", "", `{"include_internal_notes":true}`)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("unconfirmed notes = %d %s", response.Code, response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/exports/preview", "owner-token", "", `{"period_start":"bad"}`)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("invalid filter = %d", response.Code)
	}

	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/exports", "accountant-token", "export-api-job", exportAPIFilter)
	if response.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", response.Code, response.Body.String())
	}
	job := exportFromBody(t, body)
	id := job["id"].(string)
	if job["status"] != "succeeded" || job["row_counts"].(map[string]any)["ExpenseReport"] != float64(1) || job["source_revision"] == "" || len(job["next_actions"].([]any)) != 2 {
		t.Fatalf("created job = %+v", job)
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/exports", "accountant-token", "export-api-job", exportAPIFilter)
	if response.Code != http.StatusCreated || exportFromBody(t, body)["id"] != id {
		t.Fatalf("replay = %d %s", response.Code, response.Body.String())
	}
	changed := strings.Replace(exportAPIFilter, "2026-11-01", "2026-11-02", 1)
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/exports", "accountant-token", "export-api-job", changed)
	if response.Code != http.StatusConflict {
		t.Fatalf("changed replay = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/exports/"+id, "owner-token", "", "")
	if response.Code != http.StatusOK || exportFromBody(t, body)["status"] != "succeeded" {
		t.Fatalf("get = %d %s", response.Code, response.Body.String())
	}
	for _, suffix := range []string{"", "/content", "/audit"} {
		response, _ = apiRequest(t, handler, http.MethodGet, "/api/v1/exports/"+id+suffix, "other-owner-token", "", "")
		if response.Code != http.StatusNotFound {
			t.Fatalf("cross-company %s = %d", suffix, response.Code)
		}
	}

	download := rawExportContent(t, handler, "owner-token", id)
	if download.Code != http.StatusOK || download.Header().Get("Content-Type") != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" || !strings.Contains(download.Header().Get("Content-Disposition"), ".xlsx") {
		t.Fatalf("download = %d headers %+v body %s", download.Code, download.Header(), download.Body.String())
	}
	checksum := fmt.Sprintf("%x", sha256.Sum256(download.Body.Bytes()))
	if download.Header().Get("X-Checksum-Sha256") != checksum || job["checksum_sha256"] != checksum {
		t.Fatalf("download checksum = %s, job = %+v", download.Header().Get("X-Checksum-Sha256"), job)
	}
	file := openExportWorkbook(t, download.Body.Bytes())
	if value, _ := file.GetCellValue("ExpenseReport", "C7"); value != "exp-test-001" {
		t.Fatalf("expense document = %q", value)
	}
	if value, _ := file.GetCellValue("ExpenseReport", "H7", excelize.Options{RawCellValue: true}); value != "1090.00" {
		t.Fatalf("expense amount = %q", value)
	}
	if value, _ := file.GetCellValue("ExpenseReport", "T7"); value != "" {
		t.Fatalf("default internal notes = %q", value)
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/exports/"+id+"/audit", "owner-token", "", "")
	events := body["audit_events"].([]any)
	if response.Code != http.StatusOK || len(events) != 4 || events[3].(map[string]any)["action"] != "export.downloaded" || events[3].(map[string]any)["agent_id"] != "agent-e2e" {
		t.Fatalf("audit = %d %+v", response.Code, body)
	}

	withNotes := strings.TrimSuffix(exportAPIFilter, "}") + `,"include_internal_notes":true,"confirm_internal_notes":true}`
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/exports", "owner-token", "export-api-notes", withNotes)
	if response.Code != http.StatusCreated {
		t.Fatalf("notes create = %d %s", response.Code, response.Body.String())
	}
	notesID := exportFromBody(t, body)["id"].(string)
	notesDownload := rawExportContent(t, handler, "owner-token", notesID)
	notesFile := openExportWorkbook(t, notesDownload.Body.Bytes())
	if value, _ := notesFile.GetCellValue("ExpenseReport", "T7"); value != "Internal only" {
		t.Fatalf("confirmed internal notes = %q", value)
	}
}

type exportHTTPTestClock struct{ now time.Time }

func (c *exportHTTPTestClock) Now() time.Time { return c.now }

type failingExportRenderer struct{}

func (failingExportRenderer) Render(context.Context, accounting.ExportData) ([]byte, error) {
	return nil, errors.New("synthetic renderer failure")
}

func exportHTTPTestServer(t *testing.T, renderer accounting.ExportRenderer, clock accounting.Clock) http.Handler {
	t.Helper()
	store, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.CreateCompanyProfile(context.Background(), party.CompanyProfile{CompanyID: "export-company", LegalName: "Export Failure Fixture", Address: "1 Fictional Road", TaxID: "0105551111111", Branch: "00000", OutputLanguage: "en", TimeZone: "Asia/Bangkok"}); err != nil {
		t.Fatal(err)
	}
	ids := &testIDs{}
	auth := httpapi.NewDemoAuth(map[string]party.Actor{"owner": {UserID: "owner", CompanyID: "export-company", Role: party.RoleOwner}})
	exports := accounting.NewAccountingExports(store, renderer, store, clock, ids)
	server, err := httpapi.NewWithServices(httpapi.Services{Exports: exports, Auth: auth})
	if err != nil {
		t.Fatal(err)
	}
	return server.Handler()
}

func TestHTTPExportFailedGenerationIsPersistedAndNotDownloadable(t *testing.T) {
	clock := &exportHTTPTestClock{now: time.Date(2026, 11, 15, 10, 30, 0, 0, time.UTC)}
	handler := exportHTTPTestServer(t, failingExportRenderer{}, clock)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/exports", "owner", "failed-export", `{}`)
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("failed create = %d %s", response.Code, response.Body.String())
	}
	job := exportFromBody(t, body)
	id := job["id"].(string)
	if job["status"] != "failed" || job["content_url"] != nil && job["content_url"] != "" {
		t.Fatalf("failed job = %+v", job)
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/exports/"+id, "owner", "", "")
	if response.Code != http.StatusOK || exportFromBody(t, body)["status"] != "failed" {
		t.Fatalf("failed get = %d %s", response.Code, response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodGet, "/api/v1/exports/"+id+"/content", "owner", "", "")
	if response.Code != http.StatusConflict {
		t.Fatalf("failed download = %d %s", response.Code, response.Body.String())
	}
	_, body = apiRequest(t, handler, http.MethodGet, "/api/v1/exports/"+id+"/audit", "owner", "", "")
	events := body["audit_events"].([]any)
	if len(events) != 3 || events[2].(map[string]any)["action"] != "export.failed" {
		t.Fatalf("failed audit = %+v", events)
	}
}

func TestHTTPExportExpiryRemovesDownloadActionAndReturnsGone(t *testing.T) {
	clock := &exportHTTPTestClock{now: time.Date(2026, 11, 15, 10, 30, 0, 0, time.UTC)}
	handler := exportHTTPTestServer(t, xlsxexport.NewRenderer(), clock)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/exports", "owner", "expiring-export", `{}`)
	if response.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", response.Code, response.Body.String())
	}
	job := exportFromBody(t, body)
	id := job["id"].(string)
	clock.now = clock.now.Add(24 * time.Hour)
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/exports/"+id, "owner", "", "")
	job = exportFromBody(t, body)
	if response.Code != http.StatusOK || job["expired"] != true || len(job["next_actions"].([]any)) != 1 {
		t.Fatalf("expired get = %d %+v", response.Code, job)
	}
	response, _ = apiRequest(t, handler, http.MethodGet, "/api/v1/exports/"+id+"/content", "owner", "", "")
	if response.Code != http.StatusGone {
		t.Fatalf("expired download = %d %s", response.Code, response.Body.String())
	}
	_, body = apiRequest(t, handler, http.MethodGet, "/api/v1/exports/"+id+"/audit", "owner", "", "")
	if len(body["audit_events"].([]any)) != 3 {
		t.Fatalf("expired download wrote audit: %+v", body)
	}
}

func TestWebAccountantExportHTMXPreviewValidationAndCreate(t *testing.T) {
	handler := testServer(t)
	owner := loginWeb(t, handler, "demo-owner")
	page := webRequest(t, handler, http.MethodGet, "/exports", owner, nil)
	form := url.Values{
		"csrf": {extractCSRF(t, page.Body.String())}, "idempotency_key": {"htmx-export-create"},
		"period_start": {"2026-11-01"}, "period_end": {"2026-11-30"}, "date_basis": {"document_date"},
		"time_zone": {"Asia/Bangkok"}, "schema_version": {"1.0"}, "granularity": {"document_and_lines"},
		"document_types": {"expense", "invoice", "credit_note", "debit_note"}, "statuses": {"approved", "issued"},
	}
	invalid := url.Values{}
	for key, values := range form {
		invalid[key] = append([]string(nil), values...)
	}
	invalid.Set("include_internal_notes", "true")
	response := webRequest(t, handler, http.MethodPost, "/exports/preview", owner, invalid)
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "confirm_internal_notes") {
		t.Fatalf("native validation = %d %s", response.Code, response.Body.String())
	}
	htmxHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("HX-Request", "true")
		handler.ServeHTTP(w, r)
	})
	response = webRequest(t, htmxHandler, http.MethodPost, "/exports/preview", owner, invalid)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "confirm_internal_notes") || !strings.Contains(response.Body.String(), `id="export-workflow"`) {
		t.Fatalf("htmx validation = %d %s", response.Code, response.Body.String())
	}
	invalid.Set("csrf", "invalid")
	response = webRequest(t, htmxHandler, http.MethodPost, "/exports/preview", owner, invalid)
	if response.Code != http.StatusForbidden || response.Body.String() != "The form expired. Return to the record and try again.\n" {
		t.Fatalf("htmx CSRF = %d %q", response.Code, response.Body.String())
	}
	response = webRequest(t, htmxHandler, http.MethodPost, "/exports", owner, form)
	if response.Code != http.StatusOK || !strings.HasPrefix(response.Header().Get("HX-Push-Url"), "/exports/") ||
		!strings.Contains(response.Body.String(), `id="download-xlsx"`) || strings.Contains(response.Body.String(), `id="export-builder"`) {
		t.Fatalf("htmx create = %d push %q %s", response.Code, response.Header().Get("HX-Push-Url"), response.Body.String())
	}
	form.Set("idempotency_key", "native-export-create")
	response = webRequest(t, handler, http.MethodPost, "/exports", owner, form)
	if response.Code != http.StatusSeeOther || !strings.HasPrefix(response.Header().Get("Location"), "/exports/") {
		t.Fatalf("native create = %d location %q", response.Code, response.Header().Get("Location"))
	}
}

func TestWebAccountantExportCSRFAndRoleStatus(t *testing.T) {
	handler := testServer(t)
	owner := loginWeb(t, handler, "demo-owner")
	page := webRequest(t, handler, http.MethodGet, "/exports", owner, nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `id="export-builder"`) {
		t.Fatalf("owner export page = %d %s", page.Code, page.Body.String())
	}
	accountant := loginWeb(t, handler, "demo-accountant")
	page = webRequest(t, handler, http.MethodGet, "/exports", accountant, nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `id="export-builder"`) {
		t.Fatalf("accountant export page = %d %s", page.Code, page.Body.String())
	}
	response := webRequest(t, handler, http.MethodPost, "/exports/preview", owner, url.Values{"csrf": {"invalid"}})
	if response.Code != http.StatusForbidden {
		t.Fatalf("invalid CSRF preview = %d %s", response.Code, response.Body.String())
	}

	preparer := loginWeb(t, handler, "demo-preparer")
	expenses := webRequest(t, handler, http.MethodGet, "/expenses", preparer, nil)
	response = webRequest(t, handler, http.MethodPost, "/exports/preview", preparer, url.Values{"csrf": {extractCSRF(t, expenses.Body.String())}})
	if response.Code != http.StatusForbidden || !strings.Contains(response.Body.String(), "An owner or accountant role is required") {
		t.Fatalf("preparer preview = %d %s", response.Code, response.Body.String())
	}
	response = webRequest(t, handler, http.MethodGet, "/exports", preparer, nil)
	if response.Code != http.StatusForbidden || !strings.Contains(response.Body.String(), "An owner or accountant role is required") {
		t.Fatalf("preparer export page = %d %s", response.Code, response.Body.String())
	}
}
