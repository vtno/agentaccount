package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/httpapi"
	"agentaccount/party"
	"agentaccount/sqlite"
	"agentaccount/xlsxexport"

	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"
	"github.com/xuri/excelize/v2"
)

type exportStatusWriter struct {
	http.ResponseWriter
	status int
}

func (w *exportStatusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func TestRealBrowserAccountantExportWorkflowCSRFAndRoleDenial(t *testing.T) {
	handler := testServer(t)
	approveExpenseForExport(t, handler)
	previewStatuses := make(chan int, 1)
	createRequests := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodPost && request.URL.Path == "/exports" {
			createRequests <- request.Header.Get("HX-Request")
		}
		if request.Method != http.MethodPost || request.URL.Path != "/exports/preview" {
			handler.ServeHTTP(writer, request)
			return
		}
		capture := &exportStatusWriter{ResponseWriter: writer, status: http.StatusOK}
		handler.ServeHTTP(capture, request)
		if capture.status == http.StatusForbidden {
			previewStatuses <- capture.status
		}
	}))
	t.Cleanup(server.Close)
	browser, run := newPurchaseDraftBrowser(t)

	login := func(identity string) {
		t.Helper()
		run(chromedp.Navigate(server.URL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", identity),
			chromedp.Click("button[type=submit]"), chromedp.WaitVisible("#expense-results"))
	}
	login("demo-owner")
	run(chromedp.Navigate(server.URL+"/exports"), chromedp.WaitVisible("#export-builder"))
	run(chromedp.Evaluate(`document.querySelector('#export-builder input[name="csrf"]').value = 'invalid'`, nil), chromedp.Click("#preview-export"),
		chromedp.ActionFunc(func(ctx context.Context) error {
			select {
			case status := <-previewStatuses:
				if status != http.StatusForbidden {
					return fmt.Errorf("CSRF preview status = %d", status)
				}
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}))
	run(chromedp.Navigate(server.URL+"/exports"), chromedp.WaitVisible("#export-builder"), chromedp.Click("#include-internal-notes"), chromedp.Click("#preview-export"))
	var validationText string
	run(chromedp.WaitVisible(".alert"), chromedp.Text(".alert", &validationText))
	if !strings.Contains(validationText, "confirm_internal_notes") {
		t.Fatalf("browser validation error = %q", validationText)
	}
	run(chromedp.Navigate(server.URL+"/exports"), chromedp.WaitVisible("#export-builder"), chromedp.Click("#preview-export"), chromedp.WaitVisible("#export-reconciled"))
	var previewText string
	run(chromedp.Text("#export-counts", &previewText), chromedp.Text("#export-summary", &previewText))
	if !strings.Contains(previewText, "Approved expenses") || !strings.Contains(previewText, "1160.00") {
		t.Fatalf("browser preview summary = %q", previewText)
	}
	var expenseCount string
	run(chromedp.Evaluate(`Array.from(document.querySelectorAll('#export-counts tbody tr')).find(row => row.cells[0].textContent === 'ExpenseReport').cells[1].textContent`, &expenseCount))
	if expenseCount != "1" {
		t.Fatalf("browser ExpenseReport count = %q", expenseCount)
	}
	run(chromedp.Poll(`document.querySelectorAll('.htmx-request').length === 0`, nil))
	run(chromedp.Click("#create-export"), chromedp.WaitVisible("#export-result"), chromedp.WaitVisible("#download-xlsx"))
	run(chromedp.ActionFunc(func(ctx context.Context) error {
		select {
		case htmx := <-createRequests:
			if htmx != "true" {
				return fmt.Errorf("create HX-Request = %q", htmx)
			}
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}))
	var jobURL, resultText, auditText string
	run(chromedp.Location(&jobURL), chromedp.Text("#export-result", &resultText), chromedp.Text(".audit", &auditText))
	if !strings.Contains(jobURL, "/exports/") || !strings.Contains(resultText, "Schema: 1.0") || !strings.Contains(resultText, "Source revision:") || !strings.Contains(resultText, "Expires:") || !strings.Contains(resultText, "SHA-256:") {
		t.Fatalf("browser export result = %q at %q", resultText, jobURL)
	}
	for _, expected := range []string{"export.create", "export.generate_started", "export.generated", "browser-session"} {
		if !strings.Contains(auditText, expected) {
			t.Fatalf("browser audit lacks %q: %q", expected, auditText)
		}
	}
	var downloadLinks int
	run(chromedp.Evaluate(`document.querySelectorAll('a[href$="/download"]').length`, &downloadLinks))
	if downloadLinks != 1 {
		t.Fatalf("browser download links = %d", downloadLinks)
	}

	downloadDirectory := t.TempDir()
	began := make(chan *cdpbrowser.EventDownloadWillBegin, 2)
	completed := make(chan *cdpbrowser.EventDownloadProgress, 2)
	chromedp.ListenTarget(browser, func(event any) {
		switch value := event.(type) {
		case *cdpbrowser.EventDownloadWillBegin:
			began <- value
		case *cdpbrowser.EventDownloadProgress:
			if value.State == cdpbrowser.DownloadProgressStateCompleted {
				completed <- value
			}
		}
	})
	run(chromedp.ActionFunc(func(ctx context.Context) error {
		return cdpbrowser.SetDownloadBehavior(cdpbrowser.SetDownloadBehaviorBehaviorAllow).WithDownloadPath(downloadDirectory).WithEventsEnabled(true).Do(ctx)
	}), chromedp.Click("#download-xlsx"))
	var suggestedFilename string
	run(chromedp.ActionFunc(func(ctx context.Context) error {
		select {
		case event := <-began:
			suggestedFilename = event.SuggestedFilename
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}))
	var downloadedPath string
	run(chromedp.ActionFunc(func(ctx context.Context) error {
		select {
		case event := <-completed:
			downloadedPath = event.FilePath
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}))
	if downloadedPath == "" {
		downloadedPath = filepath.Join(downloadDirectory, suggestedFilename)
	}
	if len(began) != 0 || !strings.HasSuffix(suggestedFilename, ".xlsx") {
		t.Fatalf("unexpected browser downloads; suggested filename = %q", suggestedFilename)
	}
	file, err := excelize.OpenFile(downloadedPath)
	if err != nil {
		t.Fatalf("open Chromium download %q: %v", downloadedPath, err)
	}
	defer file.Close()
	if value, _ := file.GetCellValue("ExpenseReport", "C7"); value != "exp-test-001" {
		t.Fatalf("Chromium workbook expense = %q", value)
	}
	if value, _ := file.GetCellValue("ExpenseReport", "J7", excelize.Options{RawCellValue: true}); value != "1160.00" {
		t.Fatalf("Chromium workbook gross = %q", value)
	}
	run(chromedp.Navigate(jobURL), chromedp.WaitVisible("#export-result"), chromedp.Text(".audit", &auditText))
	if !strings.Contains(auditText, "export.downloaded") {
		t.Fatalf("browser download audit = %q", auditText)
	}

	run(chromedp.Navigate(server.URL+"/expenses"), chromedp.WaitVisible(".nav-footer button[type=submit]"), chromedp.Click(".nav-footer button[type=submit]"), chromedp.WaitVisible("#identity"))
	login("demo-preparer")
	run(chromedp.Navigate(server.URL+"/exports"), chromedp.Poll(`document.body.innerText.includes('An owner or accountant role is required')`, nil))
}

func TestRealBrowserAccountantExportDuplicateSubmitAndIdempotentRetry(t *testing.T) {
	handler := testServer(t)
	createRequests := make(chan int, 8)
	releaseFirst := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseFirst) }) }
	var requestsMu sync.Mutex
	requestCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodPost && request.URL.Path == "/exports" {
			requestsMu.Lock()
			requestCount++
			number := requestCount
			requestsMu.Unlock()
			createRequests <- number
			if number == 1 {
				<-releaseFirst
			}
		}
		handler.ServeHTTP(writer, request)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(release)
	countRequests := func() int {
		requestsMu.Lock()
		defer requestsMu.Unlock()
		return requestCount
	}
	_, run := newPurchaseDraftBrowser(t)
	run(chromedp.Navigate(server.URL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", "demo-owner"),
		chromedp.Click("button[type=submit]"), chromedp.WaitVisible("#expense-results"))
	run(chromedp.Navigate(server.URL+"/exports"), chromedp.WaitVisible("#export-builder"))
	var key string
	run(chromedp.Value(`#export-builder input[name="idempotency_key"]`, &key), chromedp.Evaluate(`
		window.exportSubmitEvents = [];
		window.exportRetryBody = new URLSearchParams(new FormData(document.querySelector('#export-builder')));
		document.querySelector('#export-builder').addEventListener('submit', event => {
			window.exportSubmitEvents.push(event.defaultPrevented);
		}, true);
	`, nil))
	if key == "" {
		t.Fatal("export form has no idempotency key")
	}
	run(chromedp.Click("#create-export"))
	run(chromedp.ActionFunc(func(ctx context.Context) error {
		select {
		case number := <-createRequests:
			if number != 1 {
				return fmt.Errorf("first create request number = %d", number)
			}
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}))
	var pending struct {
		Events   []bool `json:"events"`
		Busy     bool   `json:"busy"`
		Disabled bool   `json:"disabled"`
		Status   string `json:"status"`
	}
	run(chromedp.Evaluate(`({
		events: window.exportSubmitEvents,
		busy: document.querySelector('#export-builder').getAttribute('aria-busy') === 'true',
		disabled: document.querySelector('#create-export').disabled,
		status: document.querySelector('#export-create-pending').textContent
	})`, &pending))
	if len(pending.Events) != 1 || pending.Events[0] || !pending.Busy || !pending.Disabled || pending.Status != "Generating XLSX…" {
		t.Fatalf("export pending state = %+v", pending)
	}
	run(chromedp.Evaluate(`document.querySelector('#export-builder').requestSubmit(document.querySelector('#create-export'))`, nil))
	var duplicateEvents []bool
	run(chromedp.Evaluate(`window.exportSubmitEvents`, &duplicateEvents))
	if len(duplicateEvents) != 2 || duplicateEvents[0] || !duplicateEvents[1] || countRequests() != 1 {
		t.Fatalf("duplicate export submissions = %v, HTTP requests = %d", duplicateEvents, countRequests())
	}

	release()
	run(chromedp.WaitVisible("#export-result"), chromedp.WaitVisible("#download-xlsx"))
	var jobURL string
	run(chromedp.Location(&jobURL))
	jobID := strings.TrimPrefix(jobURL, server.URL+"/exports/")
	if jobID == "" || jobID == jobURL {
		t.Fatalf("export job URL = %q", jobURL)
	}
	var retry struct {
		Status int    `json:"status"`
		Body   string `json:"body"`
	}
	run(chromedp.Evaluate(`(() => {
		const request = new XMLHttpRequest();
		request.open('POST', '/exports', false);
		request.setRequestHeader('HX-Request', 'true');
		request.setRequestHeader('Content-Type', 'application/x-www-form-urlencoded;charset=UTF-8');
		request.send(window.exportRetryBody);
		return {status: request.status, body: request.responseText};
	})()`, &retry))
	if retry.Status != http.StatusOK || !strings.Contains(retry.Body, `id="download-xlsx"`) || !strings.Contains(retry.Body, jobID) || countRequests() != 2 {
		t.Fatalf("same-key retry = status %d, HTTP requests %d, body %s", retry.Status, countRequests(), retry.Body)
	}
	run(chromedp.Navigate(jobURL), chromedp.WaitVisible("#export-result"))
	var audit string
	run(chromedp.Text(".audit", &audit))
	for _, action := range []string{"export.create", "export.generate_started", "export.generated"} {
		if strings.Count(audit, action) != 1 {
			t.Fatalf("retry audit %s count = %d in %q", action, strings.Count(audit, action), audit)
		}
	}
	if strings.Contains(audit, "export.failed") {
		t.Fatalf("retry failed healthy export: %q", audit)
	}
}

func TestRealBrowserAccountantExportNativeSubmission(t *testing.T) {
	handler := testServer(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	_, run := newPurchaseDraftBrowser(t)
	run(chromedp.Navigate(server.URL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", "demo-owner"),
		chromedp.Click("button[type=submit]"), chromedp.WaitVisible("#expense-results"))
	run(emulation.SetScriptExecutionDisabled(true), chromedp.Navigate(server.URL+"/exports"), chromedp.WaitVisible("#export-builder"),
		chromedp.Click("#create-export"), chromedp.WaitVisible("#export-result"), chromedp.WaitVisible("#download-xlsx"))
	var location, audit string
	run(chromedp.Location(&location), chromedp.Text(".audit", &audit))
	if !strings.Contains(location, server.URL+"/exports/") || strings.Count(audit, "export.generated") != 1 {
		t.Fatalf("native export location = %q, audit = %q", location, audit)
	}
}

type interruptedExportJobs struct{ *sqlite.Store }

func (interruptedExportJobs) StartExportJob(context.Context, accounting.ExportJob, accounting.AuditEvent) error {
	return errors.New("synthetic interrupted worker")
}

func TestRealBrowserAccountantExportPendingJobUpdatesWithoutRefresh(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	owner := party.Actor{UserID: "owner", CompanyID: "export-company", Role: party.RoleOwner}
	if err := store.CreateCompanyProfile(ctx, party.CompanyProfile{CompanyID: owner.CompanyID, LegalName: "Export Browser Fixture", Address: "1 Fictional Road", TaxID: "0105551111111", Branch: "00000", OutputLanguage: "en", TimeZone: "Asia/Bangkok"}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 15, 10, 30, 0, 0, time.UTC)
	clock := &exportHTTPTestClock{now: now}
	ids := &testIDs{}
	renderer := xlsxexport.NewRenderer()
	interrupted := interruptedExportJobs{Store: store}
	exports := accounting.NewAccountingExports(store, renderer, interrupted, clock, ids)
	queued, err := exports.Create(ctx, owner, accounting.ExportFilter{}, "browser-pending-key")
	if err == nil || queued.Status != accounting.ExportQueued {
		t.Fatalf("queued browser fixture = %+v, %v", queued, err)
	}
	auth := httpapi.NewDemoAuth(map[string]party.Actor{"demo-owner": owner})
	webServer, err := httpapi.NewWithServices(httpapi.Services{Exports: exports, Auth: auth})
	if err != nil {
		t.Fatal(err)
	}
	handler := webServer.Handler()
	recovery := accounting.NewAccountingExports(store, renderer, store, clock, ids)
	recoveryResults := make(chan error, 1)
	var recoverOnce sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet && (request.URL.Path == "/" || request.URL.Path == "/expenses") {
			http.Redirect(writer, request, "/exports/"+queued.ID, http.StatusSeeOther)
			return
		}
		if request.Method == http.MethodGet && request.URL.Path == "/exports/"+queued.ID && request.Header.Get("HX-Request") == "true" {
			recoverOnce.Do(func() {
				_, recoverErr := recovery.Create(context.Background(), owner, queued.Filter, "browser-pending-key")
				recoveryResults <- recoverErr
			})
		}
		handler.ServeHTTP(writer, request)
	}))
	t.Cleanup(server.Close)
	_, run := newPurchaseDraftBrowser(t)
	run(chromedp.Navigate(server.URL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", "demo-owner"),
		chromedp.Click("button[type=submit]"), chromedp.WaitNotPresent("#identity"))
	run(chromedp.Navigate(server.URL+"/exports/"+queued.ID), chromedp.WaitVisible("#export-pending"))
	var polling bool
	run(chromedp.Evaluate(`document.querySelector('#export-workflow').getAttribute('hx-trigger') === 'every 1s'`, &polling))
	if !polling {
		t.Fatal("pending export does not poll for status")
	}
	run(chromedp.WaitVisible("#download-xlsx"), chromedp.WaitNotPresent("#export-pending"))
	if err := <-recoveryResults; err != nil {
		t.Fatalf("polled recovery = %v", err)
	}
	var terminal, auditGenerated bool
	run(chromedp.Evaluate(`!document.querySelector('#export-workflow').hasAttribute('hx-trigger')`, &terminal),
		chromedp.Evaluate(`document.querySelector('.audit').innerText.includes('export.generated')`, &auditGenerated))
	if !terminal || !auditGenerated {
		t.Fatalf("updated job: terminal polling stopped = %v, generated audit = %v", terminal, auditGenerated)
	}
}
