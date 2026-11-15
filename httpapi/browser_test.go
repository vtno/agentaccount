package httpapi_test

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

func TestRealBrowserHTMXMultiLineWorkflowAndUIStandards(t *testing.T) {
	browserPath, err := exec.LookPath("chromium")
	if err != nil {
		t.Skip("real-browser E2E unavailable: chromium executable was not found")
	}
	server := NewRealBrowserServer(t)
	options := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(browserPath), chromedp.Flag("headless", true), chromedp.Flag("no-sandbox", true),
		chromedp.Flag("disable-gpu", true), chromedp.Flag("disable-dev-shm-usage", true), chromedp.Flag("no-first-run", true),
	)
	allocator, cancelAllocator := chromedp.NewExecAllocator(context.Background(), options...)
	defer cancelAllocator()
	bounded, cancelBounded := context.WithTimeout(allocator, 120*time.Second)
	defer cancelBounded()
	browser, cancelBrowser := chromedp.NewContext(bounded, chromedp.WithErrorf(t.Logf))
	defer cancelBrowser()
	if err := chromedp.Run(browser); err != nil {
		t.Fatal(err)
	}
	step := 0
	run := func(actions ...chromedp.Action) {
		t.Helper()
		step++
		t.Logf("browser step %d", step)
		stepContext, cancel := context.WithTimeout(browser, 10*time.Second)
		defer cancel()
		if err := chromedp.Run(stepContext, actions...); err != nil {
			var location, html string
			_ = chromedp.Run(browser, chromedp.Location(&location), chromedp.OuterHTML("html", &html))
			t.Fatalf("browser step %d at %s: %v\n%s", step, location, err, html)
		}
	}
	login := func(identity string) {
		t.Helper()
		run(chromedp.Navigate(server.URL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", identity),
			chromedp.Click("button[type=submit]"), chromedp.WaitVisible("#expense-results"))
	}
	setValues := func(script string) { run(chromedp.Evaluate(script, nil)) }

	login("demo-preparer")
	run(chromedp.Click("a[href='/expenses/new']"), chromedp.WaitVisible("#expense-editor"), chromedp.Poll(`document.readyState === 'complete' && typeof htmx !== 'undefined'`, nil, chromedp.WithPollingTimeout(0)))
	var htmxType, accent string
	run(chromedp.Evaluate(`typeof htmx`, &htmxType), chromedp.Evaluate(`getComputedStyle(document.documentElement).getPropertyValue('--color-accent').trim()`, &accent))
	if htmxType != "object" && htmxType != "function" {
		t.Fatalf("vendored htmx did not initialize: %q", htmxType)
	}
	if accent != "#b7f500" {
		t.Fatalf("style token --color-accent = %q", accent)
	}

	setValues(`document.querySelector('#line_0_quantity').value = '-1';`)
	run(chromedp.Click("#save-expense"), chromedp.WaitVisible("#error-line_0_quantity"))
	setValues(`document.querySelector('#line_0_vat_rate').value = 'bad';`)
	run(chromedp.Click("#preview-totals"), chromedp.WaitVisible("#error-line_0_vat_rate"))
	setValues(`document.querySelector('#line_0_vat_rate').value = '7'; document.querySelector('#withholding_rate').value = 'bad';`)
	run(chromedp.Click("#preview-totals"), chromedp.WaitVisible("#error-withholding_rate"))
	for line := 1; line < 6; line++ {
		run(chromedp.Evaluate(`document.querySelector('#add-expense-line').click()`, nil), chromedp.WaitVisible(fmt.Sprintf("#line_%d_description", line)))
	}
	setValues(`
		document.querySelector('#supplier_id').value = 'sup-browser';
		document.querySelector('#supplier_name').value = 'Browser Supplier บริษัท สมมุติ';
		document.querySelector('#document_date').value = '2026-11-14';
		document.querySelector('#supplier_document_number').value = '';
		document.querySelector('#withholding_rate').value = '3';
		for (let i = 0; i < 6; i++) {
			document.querySelector('#line_' + i + '_description').value = 'Browser line ' + (i + 1);
			document.querySelector('#line_' + i + '_category').value = 'SOFTWARE|Software';
			document.querySelector('#line_' + i + '_quantity').value = '1';
			document.querySelector('#line_' + i + '_unit').value = 'item';
			document.querySelector('#line_' + i + '_unit_price').value = '100.00';
			document.querySelector('#line_' + i + '_discount').value = '0.00';
			document.querySelector('#line_' + i + '_vat_treatment').value = 'excluded';
			document.querySelector('#line_' + i + '_vat_rate').value = '7';
		}
	`)
	run(chromedp.Click("#preview-totals"), chromedp.WaitVisible("#preview-gross"))
	var preview string
	run(chromedp.Text("#preview-gross", &preview))
	if preview != "642.00" {
		t.Fatalf("six-line server preview = %q, want 642.00", preview)
	}
	run(chromedp.Click("#save-expense"), chromedp.WaitVisible("#expense-detail"))
	var detailURL string
	run(chromedp.Location(&detailURL))
	if !strings.Contains(detailURL, "/expenses/") {
		t.Fatalf("draft detail URL = %q", detailURL)
	}
	var lineCount int
	run(chromedp.Evaluate(`document.querySelectorAll('#expense-detail tbody tr').length`, &lineCount))
	if lineCount != 6 {
		t.Fatalf("saved browser line count = %d, want 6", lineCount)
	}
	run(chromedp.Click("#submit-expense"), chromedp.WaitVisible("#error-supplier_document_number"), chromedp.WaitVisible(".nav"))
	setValues(`document.querySelector('#supplier_document_number').value = 'BROWSER-001';`)
	run(chromedp.Click("#save-expense"), chromedp.WaitVisible("#expense-detail"))
	run(chromedp.Click("#submit-expense"), chromedp.WaitVisible("#expense-detail .status-submitted"))
	run(chromedp.Click(".nav-footer button[type=submit]"), chromedp.WaitVisible("#identity"))
	login("demo-approver")
	run(chromedp.Navigate(detailURL), chromedp.WaitVisible("#approve-expense"), chromedp.Click("#approve-expense"), chromedp.WaitVisible("#expense-detail .status-approved"))
	run(chromedp.Click(".nav-links a[href='/expenses']"), chromedp.WaitVisible("#expense-results"))
	setValues(`document.querySelector('#party').value = 'no-such-party';`)
	run(chromedp.Click(".filters button[type=submit]"), chromedp.WaitVisible("#expense-results .empty"))
	setValues(`document.querySelector('#party').value = 'sup-browser';`)
	run(chromedp.Click(".filters button[type=submit]"), chromedp.WaitVisible("#expense-results tbody tr"))

	run(chromedp.EmulateViewport(390, 844))
	var tooSmall []string
	run(chromedp.Evaluate(`
		Array.from(document.querySelectorAll('button,input:not([type=hidden]),select,textarea,.nav-links a'))
			.filter(element => element.getBoundingClientRect().width > 0 && element.getBoundingClientRect().height > 0)
			.filter(element => element.getBoundingClientRect().width < 44 || element.getBoundingClientRect().height < 44)
			.map(element => element.id || element.tagName)
	`, &tooSmall))
	if len(tooSmall) != 0 {
		t.Fatalf("mobile interactive targets below 44px: %v", tooSmall)
	}
}

func NewRealBrowserServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(testServer(t))
}
