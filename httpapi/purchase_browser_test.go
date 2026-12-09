package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

func TestRealBrowserPurchaseReadWorkflow(t *testing.T) {
	browserPath, err := exec.LookPath("chromium")
	if err != nil {
		t.Skip("real-browser E2E unavailable: chromium executable was not found")
	}
	handler, purchases := testServerWithPurchases(t)
	webURL, created := issuedPurchaseWithReceipts(t, handler, purchases, "browser-purchase")
	id := created["id"].(string)
	noiseInput := strings.NewReplacer(
		`"supplier_id":"sup-001"`, `"supplier_id":"sup-noise"`,
		`"legal_name":"บริษัท จำลอง จำกัด"`, `"legal_name":"Noise Supplier"`,
		`"project":"Office"`, `"project":"Noise"`,
		`"reference":"PO-REF-042"`, `"reference":"NOISE-REF"`,
	).Replace(purchaseInput)
	noise := createPurchaseForWeb(t, handler, noiseInput, "browser-purchase-noise")
	noiseID := noise["id"].(string)
	filterRequests := make(chan url.Values, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r)
		if r.Method == http.MethodGet && r.URL.Path == "/purchases" && r.URL.Query().Get("q") != "" {
			filterRequests <- r.URL.Query()
		}
	}))
	t.Cleanup(server.Close)

	options := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(browserPath), chromedp.Flag("headless", true), chromedp.Flag("no-sandbox", true),
		chromedp.Flag("disable-gpu", true), chromedp.Flag("disable-dev-shm-usage", true), chromedp.Flag("no-first-run", true),
	)
	allocator, cancelAllocator := chromedp.NewExecAllocator(context.Background(), options...)
	defer cancelAllocator()
	bounded, cancelBounded := context.WithTimeout(allocator, 150*time.Second)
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
		t.Logf("purchase browser step %d", step)
		stepContext, cancel := context.WithTimeout(browser, 15*time.Second)
		defer cancel()
		if err := chromedp.Run(stepContext, actions...); err != nil {
			var location, html string
			_ = chromedp.Run(browser, chromedp.Location(&location), chromedp.OuterHTML("html", &html))
			t.Fatalf("purchase browser step %d at %s: %v\n%s", step, location, err, html)
		}
	}
	setValues := func(script string) { run(chromedp.Evaluate(script, nil)) }
	click := func(selector string) {
		t.Helper()
		setValues(fmt.Sprintf(`document.querySelector(%q).click()`, selector))
	}
	assertText := func(selector, expected string) {
		t.Helper()
		var actual string
		run(chromedp.Text(selector, &actual))
		if actual != expected {
			t.Fatalf("%s = %q, want %q", selector, actual, expected)
		}
	}
	assertSort := func(expected string) {
		t.Helper()
		var label string
		run(chromedp.Evaluate(`document.querySelector('.sort-menu summary').textContent.trim()`, &label))
		if label != expected {
			t.Fatalf("purchase sort = %q, want %q", label, expected)
		}
		var closed bool
		run(chromedp.Evaluate(`!document.querySelector('.sort-menu').open`, &closed))
		if !closed {
			t.Fatal("purchase sort menu is open while checking its selected label")
		}
	}
	assertSingleLinePurchaseNav := func() {
		t.Helper()
		var lines int
		run(chromedp.Evaluate(`(() => { const range = document.createRange(); range.selectNodeContents(document.querySelector('.nav-links a[href="/purchases"]')); return range.getClientRects().length })()`, &lines))
		if lines != 1 {
			t.Fatalf("Purchases navigation uses %d lines, want 1", lines)
		}
	}
	waitFilter := func() {
		t.Helper()
		select {
		case query := <-filterRequests:
			for name, expected := range map[string]string{"q": "PO-REF-042", "party": "sup-001", "project": "Office", "status": "issued", "from": "2026-11-14", "to": "2026-11-14", "page_size": "50"} {
				if query.Get(name) != expected {
					t.Fatalf("purchase filter %s = %q, want %q (%s)", name, query.Get(name), expected, query.Encode())
				}
			}
		case <-browser.Done():
			t.Fatalf("browser ended before purchase filter completed: %v", browser.Err())
		}
		run(chromedp.WaitVisible(`tr[data-purchase-id="` + id + `"]`))
	}

	run(chromedp.Navigate(server.URL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", "demo-preparer"))
	click("button[type=submit]")
	run(chromedp.WaitVisible("#expense-results"))
	click(".nav-links a[href='/purchases']")
	run(chromedp.WaitVisible("#purchase-results"))
	assertSingleLinePurchaseNav()
	assertSort("Sort: Newest")
	var compactReadOnlyList bool
	run(chromedp.Evaluate(`
		parseFloat(getComputedStyle(document.documentElement).fontSize) === 12 &&
		document.querySelectorAll('.summary, .metric, select#sort').length === 0 &&
		document.querySelectorAll('a[href="/purchases/new"]').length === 1 &&
		document.querySelectorAll('#purchase-results form.search-bar').length === 1 &&
		document.querySelectorAll('#purchase-results form.search-bar > .field').length === 0 &&
		document.querySelectorAll('#purchase-results .dropdown').length === 2 &&
		document.querySelector('#active-purchase-filters') === null &&
		document.querySelector('#q').getBoundingClientRect().height === 34 &&
		!document.querySelector('#document-table-options').matches(':popover-open') &&
		Array.from(['q','party','project','status','from','to','page_size']).every(id => !!document.querySelector('label[for="' + id + '"]'))
	`, &compactReadOnlyList))
	if !compactReadOnlyList {
		t.Fatal("purchase list does not reuse the compact, labeled, read-only filter system")
	}

	setValues(`
		document.querySelector('#q').value = 'PO-REF-042';
		document.querySelector('#party').value = 'sup-001';
		document.querySelector('#project').value = 'Office';
		document.querySelector('#status').value = 'issued';
		document.querySelector('#from').value = '2026-11-14';
		document.querySelector('#to').value = '2026-11-14';
		document.querySelector('#page_size').value = '50';
	`)
	click("#apply-purchase-filters")
	waitFilter()
	run(chromedp.Poll(`location.search.includes('q=PO-REF-042') && location.search.includes('status=issued') && location.search.includes('project=Office')`, nil, chromedp.WithPollingTimeout(0)))
	assertSort("Sort: Newest")
	var activeFilterText string
	run(chromedp.Text("#active-purchase-filters", &activeFilterText))
	for _, expected := range []string{"Search: PO-REF-042", "Status: Issued", "Supplier: sup-001", "Project: Office", "From: 2026-11-14", "To: 2026-11-14", "Rows per page: 50", "Clear all"} {
		if !strings.Contains(activeFilterText, expected) {
			t.Fatalf("visible purchase filters missing %q: %s", expected, activeFilterText)
		}
	}
	var filteredRows int
	run(chromedp.Evaluate(`document.querySelectorAll('#purchase-results tr[data-purchase-id]').length`, &filteredRows))
	if filteredRows != 1 {
		t.Fatalf("filtered purchase row count = %d, want 1 (noise %s)", filteredRows, noiseID)
	}
	assertText(`tr[data-purchase-id="`+id+`"] td[data-label="Gross THB"]`, "1160.00")
	assertText(`#purchase-filtered-totals dd[data-total="gross"]`, "1160.00")
	assertText(`#purchase-filtered-totals dd[data-total="withholding"]`, "32.70")

	click("#document-table-options-toggle")
	run(chromedp.WaitVisible("#document-table-options"))
	click("[data-list-columns] > summary")
	run(chromedp.Poll(`document.querySelector('.list-table th[data-column-optional]').hidden`, nil))
	click(`[data-list-columns] input[value="Expected net THB"]`)
	run(chromedp.Poll(`!Array.from(document.querySelectorAll('.list-table th')).find(cell => cell.textContent.trim() === 'Expected net THB').hidden`, nil))
	click("[data-reset-list-columns]")
	click(".sort-menu summary")
	run(chromedp.WaitVisible(".sort-menu .dropdown-panel"))
	click(`input[name="sort"][value="document_date_asc"]`)
	var selectedSort string
	run(chromedp.Evaluate(`new FormData(document.querySelector('#purchase-results form.search-bar')).get('sort')`, &selectedSort))
	if selectedSort != "document_date_asc" {
		t.Fatalf("purchase custom sort = %q", selectedSort)
	}
	click(".sort-menu .dropdown-apply")
	waitFilter()
	run(chromedp.Poll(`location.search.includes('sort=document_date_asc')`, nil, chromedp.WithPollingTimeout(0)))
	assertSort("Sort: Oldest")

	run(chromedp.EmulateViewport(390, 844), chromedp.WaitVisible(`tr[data-purchase-id="`+id+`"]`))
	assertSingleLinePurchaseNav()
	var mobileListValid bool
	run(chromedp.Evaluate(`
		getComputedStyle(document.querySelector('.purchase-table tbody tr')).display === 'block' &&
		document.documentElement.scrollWidth <= window.innerWidth &&
		Array.from(document.querySelectorAll('button,input:not([type=hidden]):not([type=radio]),select,summary,.nav-links a,.active-filters a'))
			.filter(element => !element.matches('.nav-signout, .search-field input, .payable-options-toggle'))
			.filter(element => element.getBoundingClientRect().width > 0 && element.getBoundingClientRect().height > 0)
			.every(element => element.getBoundingClientRect().width >= 44 && element.getBoundingClientRect().height >= 44)
	`, &mobileListValid))
	if !mobileListValid {
		t.Fatal("mobile purchase list has overflow, a non-card table, small controls, or wrapped navigation")
	}

	click(`[data-remove-filter="project"]`)
	run(chromedp.WaitNotPresent(`[data-active-filter="project"]`), chromedp.WaitVisible(`[data-active-filter="party"]`))
	run(chromedp.Poll(`['q=PO-REF-042','party=sup-001','status=issued','from=2026-11-14','to=2026-11-14','page_size=50','sort=document_date_asc'].every(value => location.search.includes(value)) && !location.search.includes('project=Office')`, nil, chromedp.WithPollingTimeout(0)))
	assertSort("Sort: Oldest")
	run(chromedp.Text("#active-purchase-filters", &activeFilterText))
	for _, expected := range []string{"Search: PO-REF-042", "Status: Issued", "Supplier: sup-001", "From: 2026-11-14", "To: 2026-11-14", "Rows per page: 50"} {
		if !strings.Contains(activeFilterText, expected) {
			t.Fatalf("removing project dropped %q: %s", expected, activeFilterText)
		}
	}
	if strings.Contains(activeFilterText, "Project:") {
		t.Fatalf("removed project filter remains visible: %s", activeFilterText)
	}

	click("#clear-purchase-filters")
	run(chromedp.WaitNotPresent("#active-purchase-filters"))
	run(chromedp.Poll(`location.pathname === '/purchases' && location.search === ''`, nil, chromedp.WithPollingTimeout(0)))
	assertSort("Sort: Newest")
	var filtersReset bool
	run(chromedp.Evaluate(`
		['q','party','project','status','from','to'].every(id => document.querySelector('#' + id).value === '') &&
		document.querySelector('#page_size').value === '20' &&
		document.querySelector('input[name="sort"][value="document_date_desc"]').checked
	`, &filtersReset))
	if !filtersReset {
		t.Fatal("clear all did not reset purchase filters, page size, and sort")
	}

	click(`tr[data-purchase-id="` + id + `"] a[href="` + webURL + `"]`)
	run(chromedp.WaitVisible("#purchase-detail"), chromedp.WaitVisible(`[data-receipt-id="gr-web-002"]`))
	assertText(`[data-remaining="1"]`, "1 day")
	assertText(`[data-remaining="2"]`, "0.25 book")
	assertSingleLinePurchaseNav()
	var receivingText, issuerText, auditText string
	run(chromedp.Text("#receiving-history", &receivingText), chromedp.Text("#purchase-issuer-snapshot", &issuerText), chromedp.Text("#purchase-audit-history", &auditText))
	for _, expected := range []string{"gr-web-001", "gr-web-002", "รับสินค้าบางส่วน", "Received remaining goods", "0.75", "0.50"} {
		if !strings.Contains(receivingText, expected) {
			t.Fatalf("browser receiving history missing %q: %s", expected, receivingText)
		}
	}
	if !strings.Contains(issuerText, "Fictional Buyer Co.") || !strings.Contains(issuerText, "123 Fictional Road") {
		t.Fatalf("browser issuer snapshot incomplete: %s", issuerText)
	}
	if strings.Count(auditText, "purchase.receive") != 2 || !strings.Contains(auditText, "purchase.issue") {
		t.Fatalf("browser audit reconstruction incomplete: %s", auditText)
	}
	var mutationControls, horizontalOverflow int
	var smallTargets, overflowing []string
	run(chromedp.Evaluate(`document.querySelectorAll('#purchase-detail form, #purchase-detail button:not(.table-column-toolbar button), #purchase-detail a[href$="/edit"], #purchase-detail a[href$="/issue"]').length`, &mutationControls),
		chromedp.Evaluate(`document.documentElement.scrollWidth - window.innerWidth`, &horizontalOverflow),
		chromedp.Evaluate(`Array.from(document.querySelectorAll('.nav-links a, .nav-footer button:not(.nav-signout)')).filter(element => element.getBoundingClientRect().width < 44 || element.getBoundingClientRect().height < 44).map(element => element.textContent)`, &smallTargets),
		chromedp.Evaluate(`Array.from(document.querySelectorAll('body *')).filter(element => element.getBoundingClientRect().right > window.innerWidth + 1).slice(0, 20).map(element => element.tagName + '.' + element.className + '#' + element.id + ' right=' + element.getBoundingClientRect().right + ' width=' + element.getBoundingClientRect().width)`, &overflowing))
	if mutationControls != 0 || horizontalOverflow > 0 || len(smallTargets) != 0 {
		t.Fatalf("mobile purchase detail: mutation controls=%d overflow=%d small targets=%v overflowing=%v", mutationControls, horizontalOverflow, smallTargets, overflowing)
	}
}
