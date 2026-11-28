package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	cdpbrowser "github.com/chromedp/cdproto/browser"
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
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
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
	run(chromedp.Click("#create-export"), chromedp.WaitVisible("#export-result"), chromedp.WaitVisible("#download-xlsx"))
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
