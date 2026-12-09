package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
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
	server, filterRequests := newRealBrowserServer(t)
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
	setValues := func(script string) { run(chromedp.Evaluate(script, nil)) }
	click := func(selector string) {
		t.Helper()
		setValues(fmt.Sprintf(`document.querySelector(%q).click()`, selector))
	}
	login := func(identity string) {
		t.Helper()
		run(chromedp.Navigate(server.URL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", identity))
		click("button[type=submit]")
		run(chromedp.WaitVisible("#expense-results"))
	}

	login("demo-preparer")
	click("a[href='/expenses/new']")
	run(chromedp.WaitVisible("#expense-editor"), chromedp.Poll(`document.readyState === 'complete' && typeof htmx !== 'undefined'`, nil, chromedp.WithPollingTimeout(0)))
	var htmxType, accent string
	run(chromedp.Evaluate(`typeof htmx`, &htmxType), chromedp.Evaluate(`getComputedStyle(document.documentElement).getPropertyValue('--color-accent').trim()`, &accent))
	if htmxType != "object" && htmxType != "function" {
		t.Fatalf("vendored htmx did not initialize: %q", htmxType)
	}
	if accent != "#b7f500" {
		t.Fatalf("style token --color-accent = %q", accent)
	}

	setValues(`document.querySelector('#line_0_quantity').value = '-1';`)
	click("#save-expense")
	run(chromedp.WaitVisible("#error-line_0_quantity"))
	setValues(`document.querySelector('#line_0_vat_rate').value = 'bad';`)
	click("#preview-totals")
	run(chromedp.WaitVisible("#error-line_0_vat_rate"))
	setValues(`document.querySelector('#line_0_vat_rate').value = '7'; document.querySelector('#withholding_rate').value = 'bad';`)
	click("#preview-totals")
	run(chromedp.WaitVisible("#error-withholding_rate"))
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
			document.querySelector('#line_' + i + '_category').value = 'exp-test-001';
			document.querySelector('#line_' + i + '_quantity').value = '1';
			document.querySelector('#line_' + i + '_unit').value = 'item';
			document.querySelector('#line_' + i + '_unit_price').value = '100.00';
			document.querySelector('#line_' + i + '_discount').value = '0.00';
			document.querySelector('#line_' + i + '_vat_treatment').value = 'excluded';
			document.querySelector('#line_' + i + '_vat_rate').value = '7';
		}
	`)
	click("#preview-totals")
	run(chromedp.WaitVisible("#preview-gross"))
	var preview string
	run(chromedp.Text("#preview-gross", &preview))
	if preview != "642.00" {
		t.Fatalf("six-line server preview = %q, want 642.00", preview)
	}
	click("#save-expense")
	run(chromedp.WaitVisible("#expense-detail"))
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
	click("#submit-expense")
	run(chromedp.WaitVisible("#error-supplier_document_number"), chromedp.WaitVisible(".nav"))
	setValues(`document.querySelector('#supplier_document_number').value = 'BROWSER-001';`)
	click("#save-expense")
	run(chromedp.WaitVisible("#expense-detail"))
	click("#submit-expense")
	run(chromedp.WaitVisible("#expense-detail .status-submitted"))
	click(".nav-footer button[type=submit]")
	run(chromedp.WaitVisible("#identity"))
	login("demo-approver")
	run(chromedp.Navigate(detailURL), chromedp.WaitVisible("#approve-expense"))
	click("#approve-expense")
	run(chromedp.WaitVisible("#expense-detail .status-approved"))
	click(".nav-links a[href='/expenses']")
	run(chromedp.WaitVisible("#expense-results"))
	var condensedExpenseList bool
	run(chromedp.Evaluate(`document.querySelectorAll('.summary, .metric').length === 0 && document.querySelectorAll('form.search-bar').length === 1 && document.querySelectorAll('form.search-bar > .field').length === 0 && document.querySelectorAll('form.search-bar .filter-menu').length === 1`, &condensedExpenseList))
	if !condensedExpenseList {
		t.Fatal("expense list does not use a condensed toolbar without overview metrics")
	}
	waitForFilter := func(party, selector string) {
		t.Helper()
		select {
		case completedParty := <-filterRequests:
			if completedParty != party {
				t.Fatalf("completed filter request party = %q, want %q", completedParty, party)
			}
		case <-browser.Done():
			t.Fatalf("browser ended before %q filter completed: %v", party, browser.Err())
		}
		run(chromedp.WaitVisible(selector))
		var location, input, results string
		run(chromedp.Location(&location), chromedp.Value("#party", &input), chromedp.Text("#expense-results", &results))
		if !strings.Contains(location, "party="+party) || input != party {
			t.Fatalf("filter state mismatch: location=%q input=%q, want party %q", location, input, party)
		}
		if party == "no-such-party" && !strings.Contains(results, "No matching expenses") {
			t.Fatalf("empty filter result not rendered: %q", results)
		}
		if party == "sup-browser" && !strings.Contains(results, "exp-test-003") {
			t.Fatalf("restored supplier result not rendered: %q", results)
		}
	}
	setValues(`document.querySelector('#party').value = 'no-such-party';`)
	click(".filters button[type=submit]")
	waitForFilter("no-such-party", "#expense-results .empty")
	setValues(`document.querySelector('#party').value = 'sup-browser';`)
	click(".filters button[type=submit]")
	waitForFilter("sup-browser", "#expense-results tbody tr")

	run(chromedp.EmulateViewport(390, 844))
	var tooSmall []string
	run(chromedp.Evaluate(`
		Array.from(document.querySelectorAll('button,input:not([type=hidden]):not([type=radio]):not([type=checkbox]),select,textarea,.nav-links a,.dropdown-option'))
			.filter(element => !element.matches('.nav-signout, .search-field input, .payable-options-toggle'))
			.filter(element => element.getBoundingClientRect().width > 0 && element.getBoundingClientRect().height > 0)
			.filter(element => element.getBoundingClientRect().width < 44 || element.getBoundingClientRect().height < 44)
			.map(element => element.id || element.tagName)
	`, &tooSmall))
	if len(tooSmall) != 0 {
		t.Fatalf("mobile interactive targets below 44px: %v", tooSmall)
	}
}

func newRealBrowserServer(t *testing.T) (*httptest.Server, <-chan string) {
	t.Helper()
	requests := make(chan string, 10)
	handler := testServer(t)
	createEditorCategory(t, handler, "Software", "SOFTWARE", true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r)
		if r.Method == http.MethodGet && r.URL.Path == "/expenses" {
			if party := r.URL.Query().Get("party"); party != "" {
				requests <- party
			}
		}
	}))
	t.Cleanup(server.Close)
	return server, requests
}
