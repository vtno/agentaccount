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

func TestRealBrowserSupplierPaymentWorkflow(t *testing.T) {
	browserPath, err := exec.LookPath("chromium")
	if err != nil {
		t.Skip("real-browser E2E unavailable: chromium executable was not found")
	}
	handler := testServer(t)
	expenseID := approvedExpenseForPayment(t, handler, paymentFixture(expenseInput, "BROWSER-PAYABLE"))
	withheldInput := strings.Replace(fullyWithheldFixture("BROWSER-WITHHELD"), `"supplier_id":"sup-001"`, `"supplier_id":"sup-wht"`, 1)
	withheldID := approvedExpenseForPayment(t, handler, withheldInput)
	filterRequests := make(chan url.Values, 20)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/payments") && r.Header.Get("HX-Request") != "true" {
			t.Errorf("browser payment workflow used native fallback for %s %s", r.Method, r.URL.Path)
		}
		handler.ServeHTTP(w, r)
		if r.Method == http.MethodGet && r.URL.Path == "/payables" && r.URL.Query().Get("party") != "" {
			if r.Header.Get("HX-Target") != "payable-results" {
				t.Error("browser payable filter did not target the results fragment")
			}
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
	bounded, cancelBounded := context.WithTimeout(allocator, 180*time.Second)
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
		t.Logf("payment browser step %d", step)
		stepContext, cancel := context.WithTimeout(browser, 15*time.Second)
		defer cancel()
		if err := chromedp.Run(stepContext, actions...); err != nil {
			var location, html string
			_ = chromedp.Run(browser, chromedp.Location(&location), chromedp.OuterHTML("html", &html))
			t.Fatalf("payment browser step %d at %s: %v\n%s", step, location, err, html)
		}
	}
	setValues := func(script string) { run(chromedp.Evaluate(script, nil)) }
	click := func(selector string) {
		t.Helper()
		setValues(fmt.Sprintf(`document.querySelector(%q).click()`, selector))
	}
	clickPayment := func(selector string) {
		t.Helper()
		run(chromedp.Poll(fmt.Sprintf(`!!document.querySelector(%q)['htmx-internal-data']`, selector), nil, chromedp.WithPollingTimeout(0)))
		click(selector)
	}
	waitFilter := func(party, status string) {
		t.Helper()
		select {
		case query := <-filterRequests:
			if query.Get("party") != party || query.Get("status") != status {
				t.Fatalf("completed payable filter = %s, want party=%s status=%s", query.Encode(), party, status)
			}
		case <-browser.Done():
			t.Fatalf("browser ended before payable filter completed: %v", browser.Err())
		}
	}
	toolbarReady := func() chromedp.Action {
		return chromedp.Poll(`(() => {
			const results = document.getElementById('payable-results');
			return results?.getBoundingClientRect().height > 0 && !!results.querySelector('.payable-toolbar')?.['htmx-internal-data'] &&
				!results.matches('.htmx-swapping, .htmx-settling');
		})()`, nil, chromedp.WithPollingTimeout(0))
	}
	filter := func(party, status, rowID string) {
		t.Helper()
		run(toolbarReady(), chromedp.Click("#payable-options-toggle"), chromedp.WaitVisible("#payable-options"), chromedp.Click("#payable-filter-options > summary"),
			chromedp.SetValue("#party", party), chromedp.SetValue("#status", status), chromedp.Click("#apply-payable-options"))
		waitFilter(party, status)
		run(chromedp.Poll(fmt.Sprintf(`new URLSearchParams(location.search).get('party') === %q && new URLSearchParams(location.search).get('status') === %q`, party, status), nil),
			toolbarReady(), chromedp.WaitVisible(`tr[data-expense-id="`+rowID+`"]`))
		var location string
		run(chromedp.Location(&location))
		if !strings.Contains(location, "party="+party) || !strings.Contains(location, "status="+status) {
			t.Fatalf("payable filter URL did not preserve state: %s", location)
		}
	}
	assertText := func(selector, expected string) {
		t.Helper()
		var actual string
		run(chromedp.Text(selector, &actual))
		if actual != expected {
			t.Fatalf("%s = %q, want %q", selector, actual, expected)
		}
	}
	preview := func(cash, allocated, difference, withholding string) {
		clickPayment("#preview-payment")
		run(chromedp.Poll(fmt.Sprintf(`document.querySelector('#preview-payment-cash').textContent === %q && document.querySelector('#preview-allocated-cash').textContent === %q && document.querySelector('#preview-cash-difference').textContent === %q && document.querySelector('#preview-confirmed-withholding').textContent === %q`, cash, allocated, difference, withholding), nil, chromedp.WithPollingTimeout(0)))
	}

	run(chromedp.EmulateViewport(1280, 800), chromedp.Navigate(server.URL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", "demo-approver"))
	var loginGap float64
	run(chromedp.Evaluate(`document.querySelector('.login button[type=submit]').getBoundingClientRect().top - document.querySelector('#identity').getBoundingClientRect().bottom`, &loginGap))
	if loginGap < 24 {
		t.Fatalf("login identity-to-button gap = %.2fpx, want at least 24px", loginGap)
	}
	var loginFooterGap float64
	run(chromedp.Evaluate(`document.querySelector('.login .login-card-foot').getBoundingClientRect().top - document.querySelector('.login button[type=submit]').getBoundingClientRect().bottom`, &loginFooterGap))
	if loginFooterGap < 24 {
		t.Fatalf("login button-to-footer gap = %.2fpx, want at least 24px", loginFooterGap)
	}
	click("button[type=submit]")
	run(chromedp.WaitVisible("#expense-results"), chromedp.Navigate(server.URL+"/payables"), toolbarReady())
	var payablesNavLines int
	run(chromedp.Evaluate(`(() => { const range = document.createRange(); range.selectNodeContents(document.querySelector('.nav-links a[href="/payables"]')); return range.getClientRects().length })()`, &payablesNavLines))
	if payablesNavLines != 1 {
		t.Fatalf("active Payables nav uses %d lines, want 1", payablesNavLines)
	}
	var cacheDisabled bool
	run(chromedp.Evaluate(`htmx.config.getCacheBusterParam === true && htmx.config.historyCacheSize === 0 && htmx.config.refreshOnHistoryMiss === true`, &cacheDisabled))
	if !cacheDisabled {
		t.Fatal("htmx cache configuration was not applied in the real browser")
	}
	var defaultTable struct {
		Columns string `json:"columns"`
		Fits    bool   `json:"fits"`
	}
	run(chromedp.Evaluate(`(() => {
		const ledger = document.querySelector('.payable-ledger');
		return {columns: Array.from(ledger.querySelectorAll('th:not([hidden])'), header => header.textContent.trim()).join('|'),
			fits: ledger.scrollWidth <= ledger.clientWidth};
	})()`, &defaultTable))
	if defaultTable.Columns != "Document date|Supplier / Bill|Status|Outstanding (THB)|Action" || !defaultTable.Fits {
		t.Fatalf("default payable table = %+v", defaultTable)
	}
	run(chromedp.Click("#payable-options-toggle"), chromedp.WaitVisible("#payable-options"),
		chromedp.Click(".payable-column-settings > summary"),
		chromedp.Click(`input[data-payable-column-toggle][value="date"]`),
		chromedp.Click(`input[data-payable-column-toggle][value="expected-withholding"]`),
		chromedp.Click(`input[data-payable-column-toggle][value="outstanding-withholding"]`),
		chromedp.Click(".payable-options-close"))
	assertText(`tr[data-expense-id="`+expenseID+`"] td[data-payable-column="expected-withholding"]`, "32.70")
	assertText(`tr[data-expense-id="`+withheldID+`"] td[data-payable-column="outstanding-withholding"]`, "1,090.00")
	run(chromedp.Reload(), chromedp.WaitVisible(`#payable-results th[data-payable-column="expected-withholding"]`),
		chromedp.WaitNotVisible(`#payable-results th[data-payable-column="date"]`))
	filter("sup-001", "unpaid", expenseID)
	var noiseCards int
	run(chromedp.Evaluate(`document.querySelectorAll('.summary, .metric').length`, &noiseCards))
	if noiseCards != 0 {
		t.Fatalf("payables page contains %d overview metric elements", noiseCards)
	}
	var compactControls bool
	run(chromedp.Evaluate(`document.querySelectorAll('form.search-bar').length === 1 && document.querySelectorAll('form.search-bar > .field').length === 0 && document.querySelector('#party').getBoundingClientRect().height === 34 && document.querySelectorAll('#payable-options-toggle').length === 1 && !document.querySelector('#payable-options').matches(':popover-open')`, &compactControls))
	if !compactControls {
		t.Fatal("payables toolbar does not keep its options behind a single control")
	}
	var mainTop float64
	run(chromedp.Evaluate(`document.querySelector('.main').getBoundingClientRect().top`, &mainTop))
	if mainTop != 0 {
		t.Fatalf("main content starts %.2fpx from the top, want 0", mainTop)
	}
	run(chromedp.Click("#payable-options-toggle"), chromedp.WaitVisible("#payable-options"), chromedp.SetValue("#payable-sort", "supplier_asc"))
	var selectedSort string
	run(chromedp.Evaluate(`new FormData(document.querySelector('form.search-bar')).get('sort')`, &selectedSort))
	if selectedSort != "supplier_asc" {
		t.Fatalf("custom sort FormData = %q, want supplier_asc", selectedSort)
	}
	run(chromedp.Click("#apply-payable-options"))
	waitFilter("sup-001", "unpaid")
	run(chromedp.Poll(`new URLSearchParams(location.search).get('sort') === 'supplier_asc'`, nil),
		toolbarReady(), chromedp.WaitVisible(`tr[data-expense-id="`+expenseID+`"]`))
	var sortLocation string
	run(chromedp.Location(&sortLocation))
	if !strings.Contains(sortLocation, "sort=supplier_asc") {
		t.Fatalf("custom sort did not update the URL: %s", sortLocation)
	}
	run(chromedp.WaitVisible(`#payable-results th[data-payable-column="expected-withholding"]`),
		chromedp.WaitNotVisible(`#payable-results th[data-payable-column="date"]`),
		chromedp.Click("#payable-options-toggle"), chromedp.Click(".payable-column-settings > summary"),
		chromedp.Click("#reset-payable-columns"), chromedp.Click(".payable-options-close"),
		chromedp.WaitVisible(`#payable-results th[data-payable-column="date"]`),
		chromedp.WaitNotVisible(`#payable-results th[data-payable-column="expected-withholding"]`))
	click(`tr[data-expense-id="` + expenseID + `"] a[href^='/payments/new']`)
	run(chromedp.WaitVisible("#payment-form"), chromedp.Poll(`document.readyState === 'complete' && typeof htmx !== 'undefined' && !!document.querySelector('#preview-payment')['htmx-internal-data']`, nil, chromedp.WithPollingTimeout(0)))
	setValues(`document.querySelector('#reference').value = 'BROWSER-PAYMENT-1'; document.querySelector('#cash').value = '100.00'; document.querySelector('#allocation_0_cash').value = '100.00';`)
	preview("100.00", "100.00", "0.00", "0.00")
	clickPayment("#record-payment")
	run(chromedp.WaitVisible("#payment-detail"))
	var firstPaymentURL string
	run(chromedp.Location(&firstPaymentURL))
	assertText("#payment-detail .total-row.grand strong", "100.00")

	run(chromedp.Navigate(server.URL+"/payments/new?kind=cash_payment&expense_id="+expenseID), chromedp.WaitVisible("#payment-form"), chromedp.Poll(`document.readyState === 'complete' && typeof htmx !== 'undefined' && !!document.querySelector('#preview-payment')['htmx-internal-data']`, nil, chromedp.WithPollingTimeout(0)))
	setValues(`document.querySelector('#reference').value = 'BROWSER-PAYMENT-2'; document.querySelector('#cash').value = '2000.00'; document.querySelector('#allocation_0_cash').value = '2000.00';`)
	clickPayment("#record-payment")
	run(chromedp.WaitVisible("#error-allocation_0_cash"), chromedp.WaitVisible(".nav"))
	setValues(`document.querySelector('#cash').value = '1027.30'; document.querySelector('#allocation_0_cash').value = '1027.30'; document.querySelector('#allocation_0_confirmed_withholding').value = '32.70'; document.querySelector('#allocation_0_withholding_reference').value = 'BROWSER-WHT-CERT';`)
	preview("1027.30", "1027.30", "0.00", "32.70")
	clickPayment("#record-payment")
	run(chromedp.WaitVisible("#payment-detail"))
	assertText("#payment-detail .total-row.grand strong", "1027.30")

	run(chromedp.Navigate(server.URL+"/payables"), toolbarReady())
	filter("sup-001", "settled", expenseID)
	assertText(".status-settled", "✓ Settled")
	run(chromedp.Click(`tr[data-expense-id="`+expenseID+`"] .payable-details > summary`),
		chromedp.WaitVisible(`a[href='/expenses/`+expenseID+`/payments']`))
	click(`a[href='/expenses/` + expenseID + `/payments']`)
	run(chromedp.WaitVisible(".payment-history-record"))
	var historyCount int
	run(chromedp.Evaluate(`document.querySelectorAll('.payment-history-record').length`, &historyCount))
	if historyCount != 2 {
		t.Fatalf("browser payment history count = %d, want 2", historyCount)
	}
	assertText("#history-expected-withholding", "32.70")
	assertText("#history-outstanding-cash", "0.00")
	assertText("#history-outstanding-withholding", "0.00")
	assertText("#history-outstanding-total", "0.00")

	run(chromedp.Navigate(firstPaymentURL), chromedp.WaitVisible("#reverse-payment-panel"))
	click("#reverse-payment-panel summary")
	run(chromedp.WaitVisible("#reason"), chromedp.SetValue("#reason", "Duplicate browser transfer"), chromedp.Click("#confirm"))
	clickPayment("#reverse-payment")
	run(chromedp.WaitVisible(".reversal-history"))
	assertText(".reversal-history .negative", "-100.00")
	var reversalText string
	run(chromedp.Text(".reversal-history", &reversalText))
	if !strings.Contains(reversalText, "Duplicate browser transfer") {
		t.Fatalf("browser reversal reason missing: %q", reversalText)
	}
	run(chromedp.Navigate(server.URL+"/expenses/"+expenseID+"/payments"), chromedp.WaitVisible(".reversal-reason"))
	assertText("#history-expected-withholding", "32.70")
	assertText("#history-outstanding-cash", "100.00")
	assertText("#history-outstanding-withholding", "0.00")
	assertText("#history-outstanding-total", "100.00")

	run(chromedp.Navigate(server.URL+"/payables"), toolbarReady())
	filter("sup-001", "partially_paid", expenseID)
	run(chromedp.Navigate(server.URL+"/payables"), toolbarReady())
	filter("sup-wht", "unpaid", withheldID)
	click(`tr[data-expense-id="` + withheldID + `"] a[href^='/payments/new']`)
	run(chromedp.WaitVisible("#payment-form"), chromedp.Poll(`document.readyState === 'complete' && typeof htmx !== 'undefined' && !!document.querySelector('#preview-payment')['htmx-internal-data']`, nil, chromedp.WithPollingTimeout(0)))
	setValues(`document.querySelector('#reference').value = 'BROWSER-WHT-SETTLEMENT'; document.querySelector('#allocation_0_withholding_reference').value = 'BROWSER-WHT-EVIDENCE';`)
	preview("0.00", "0.00", "0.00", "1090.00")
	clickPayment("#record-payment")
	run(chromedp.WaitVisible("#payment-detail"))
	var transferFields int
	run(chromedp.Evaluate(`document.querySelectorAll('#method, #cash').length`, &transferFields))
	if transferFields != 0 {
		t.Fatal("zero-cash withholding detail rendered cash transfer controls")
	}
	assertText("#payment-detail .total-row.grand strong", "0.00")
	run(chromedp.Navigate(server.URL+"/payables"), toolbarReady())
	filter("sup-wht", "settled", withheldID)

	click(".nav-footer button[type=submit]")
	run(chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", "demo-preparer"))
	click("button[type=submit]")
	run(chromedp.WaitVisible("#expense-results"), chromedp.Navigate(server.URL+"/payables"), toolbarReady())
	var paymentActions int
	run(chromedp.Evaluate(`document.querySelectorAll('a[href^="/payments/new"], #reverse-payment').length`, &paymentActions))
	if paymentActions != 0 {
		t.Fatalf("preparer saw %d payment actions", paymentActions)
	}
	run(chromedp.Navigate(server.URL + "/payments/new?expense_id=" + expenseID))
	var denial string
	run(chromedp.Text("body", &denial))
	if !strings.Contains(denial, "approver or owner role is required") {
		t.Fatalf("preparer direct payment route was not denied: %q", denial)
	}

	run(chromedp.EmulateViewport(390, 844), chromedp.Navigate(server.URL+"/payables"), toolbarReady())
	var mobileLayout struct {
		CardHeight  float64 `json:"cardHeight"`
		Overflow    bool    `json:"overflow"`
		DetailsOpen bool    `json:"detailsOpen"`
	}
	run(chromedp.Evaluate(`(() => {
		const row = document.querySelector('.payable-ledger tbody tr');
		return {cardHeight: row.getBoundingClientRect().height, overflow: document.documentElement.scrollWidth > innerWidth,
			detailsOpen: row.querySelector('.payable-details').open};
	})()`, &mobileLayout))
	if mobileLayout.CardHeight > 250 || mobileLayout.Overflow || mobileLayout.DetailsOpen {
		t.Fatalf("mobile payable cards are not compact: %+v", mobileLayout)
	}
	click("#payable-options-toggle")
	run(chromedp.WaitVisible("#payable-options"))
	var optionsAtBottom bool
	run(chromedp.Evaluate(`Math.abs(document.querySelector('#payable-options').getBoundingClientRect().bottom - innerHeight) <= 1`, &optionsAtBottom))
	if !optionsAtBottom {
		t.Fatal("mobile table options did not open as a bottom sheet")
	}
	run(chromedp.Click(".payable-options-close"), chromedp.WaitNotVisible("#payable-options"))
	for _, record := range []struct{ id, expected string }{{expenseID, "32.70"}, {withheldID, "1,090.00"}} {
		row := `tr[data-expense-id="` + record.id + `"]`
		run(chromedp.Click(row + " .payable-details > summary"))
		var breakdown map[string]string
		run(chromedp.Evaluate(fmt.Sprintf(`Object.fromEntries(Array.from(document.querySelectorAll(%q), label => [label.textContent, label.nextElementSibling.textContent]))`, row+" .payable-breakdown dt"), &breakdown))
		if breakdown["Expected withholding"] != record.expected || breakdown["Outstanding withholding"] != "0.00" {
			t.Fatalf("mobile balance details for %s = %+v", record.id, breakdown)
		}
	}
	var tooSmall []string
	run(chromedp.Evaluate(`
		Array.from(document.querySelectorAll('button,input:not([type=hidden]):not([type=radio]):not([type=checkbox]),select,textarea,summary,.nav-links a,.dropdown-option'))
			.filter(element => !element.matches('.nav-signout, .search-field input, .payable-options-toggle'))
			.filter(element => element.getBoundingClientRect().width > 0 && element.getBoundingClientRect().height > 0)
			.filter(element => element.getBoundingClientRect().width < 44 || element.getBoundingClientRect().height < 44)
			.map(element => element.id || element.tagName)
	`, &tooSmall))
	if len(tooSmall) != 0 {
		t.Fatalf("mobile payment controls below 44px: %v", tooSmall)
	}
}
