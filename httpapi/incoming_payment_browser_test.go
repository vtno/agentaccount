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

func TestRealBrowserIncomingPaymentWorkflow(t *testing.T) {
	browserPath, err := exec.LookPath("chromium")
	if err != nil {
		t.Skip("real-browser E2E unavailable: chromium executable was not found")
	}
	handler := testServer(t)
	invoice := issueSalesActionFixture(t, handler, "incoming-browser", "invoice")
	invoiceID := invoice["id"].(string)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	options := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(browserPath), chromedp.Flag("headless", true),
		chromedp.Flag("no-sandbox", true), chromedp.Flag("disable-gpu", true), chromedp.Flag("disable-dev-shm-usage", true), chromedp.Flag("no-first-run", true))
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
		stepContext, cancel := context.WithTimeout(browser, 15*time.Second)
		defer cancel()
		if err := chromedp.Run(stepContext, actions...); err != nil {
			var location, html string
			_ = chromedp.Run(browser, chromedp.Location(&location), chromedp.OuterHTML("html", &html))
			t.Fatalf("incoming browser step %d at %s: %v\n%s", step, location, err, html)
		}
	}
	setValues := func(script string) { run(chromedp.Evaluate(script, nil)) }
	click := func(selector string) { setValues(fmt.Sprintf(`document.querySelector(%q).click()`, selector)) }
	assertText := func(selector, expected string) {
		t.Helper()
		var actual string
		run(chromedp.Text(selector, &actual))
		if actual != expected {
			t.Fatalf("%s = %q, want %q", selector, actual, expected)
		}
	}
	waitForm := func() {
		run(chromedp.WaitVisible("#incoming-payment-form"), chromedp.Poll(`document.readyState === 'complete' && typeof htmx !== 'undefined' && !!document.querySelector('#preview-incoming-payment')['htmx-internal-data']`, nil, chromedp.WithPollingTimeout(0)))
	}

	run(chromedp.Navigate(server.URL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", "demo-approver"))
	click("button[type=submit]")
	run(chromedp.WaitVisible("#expense-results"), chromedp.Navigate(server.URL+"/sales/"+invoiceID), chromedp.WaitVisible("#invoice-cash-received"))
	assertText("#invoice-outstanding-cash", "1127.30")
	click("#record-incoming-payment-link")
	waitForm()
	setValues(`document.querySelector('#reference').value = 'BROWSER-INCOMING-1'; document.querySelector('#cash').value = '100.00'; document.querySelector('#allocation_0_cash').value = '100.00'; document.querySelector('#allocation_0_confirmed_withholding').value = '0.00'; document.querySelector('#allocation_0_withholding_reference').value = ''; document.querySelector('#confirm').checked = true;`)
	var incomingKey, paymentDate string
	run(chromedp.Evaluate(`document.querySelector('#incoming-payment-form input[name=idempotency_key]').value`, &incomingKey), chromedp.Evaluate(`document.querySelector('#payment_date').value`, &paymentDate))
	click("#preview-incoming-payment")
	run(chromedp.Poll(`document.querySelector('#preview-payment-cash').textContent === '100.00' && document.querySelector('#preview-cash-difference').textContent === '0.00'`, nil, chromedp.WithPollingTimeout(0)))
	setValues(`document.querySelector('#confirm').checked = true;`)
	click("#record-incoming-payment")
	run(chromedp.WaitVisible("#incoming-payment-detail"))
	var firstPaymentURL string
	run(chromedp.Location(&firstPaymentURL))
	assertText("#incoming-payment-detail .total-row.grand strong", "100.00")

	var replayURL string
	run(chromedp.Evaluate(`(() => { const form = document.querySelector('#incoming-payment-reverse-form'); const csrf = form.querySelector('[name=csrf]').value; const body = new URLSearchParams({csrf, idempotency_key: '`+incomingKey+`', payment_date: '`+paymentDate+`', method: 'bank_transfer', reference: 'BROWSER-INCOMING-1', cash: '100.00', allocation_0_present: '1', allocation_0_invoice_id: '`+invoiceID+`', allocation_0_cash: '100.00', allocation_0_confirmed_withholding: '0.00', allocation_0_withholding_reference: '', confirm: 'yes'}); const request = new XMLHttpRequest(); request.open('POST', '/payments/incoming', false); request.send(body); return request.responseURL })()`, &replayURL))
	if replayURL != firstPaymentURL {
		t.Fatalf("browser replay response = %q, want %s", replayURL, firstPaymentURL)
	}
	var historyCount int
	run(chromedp.Navigate(server.URL+"/sales/"+invoiceID+"/payments"), chromedp.WaitVisible(".payment-history-record"), chromedp.Evaluate(`document.querySelectorAll('.payment-history-record').length`, &historyCount))
	if historyCount != 1 {
		t.Fatalf("browser replay created %d payments, want 1", historyCount)
	}

	run(chromedp.Navigate(server.URL + "/payments/incoming/new?invoice_id=" + invoiceID))
	waitForm()
	var remainingCash string
	run(chromedp.Evaluate(`document.querySelector('#cash').value`, &remainingCash))
	if remainingCash != "1027.30" {
		t.Fatalf("remaining cash default = %q, want 1027.30", remainingCash)
	}
	setValues(`document.querySelector('#reference').value = 'BROWSER-INCOMING-2'; document.querySelector('#allocation_0_withholding_reference').value = 'BROWSER-WHT'; document.querySelector('#confirm').checked = true;`)
	click("#record-incoming-payment")
	run(chromedp.WaitVisible("#incoming-payment-detail"))
	run(chromedp.Navigate(server.URL+"/sales/"+invoiceID), chromedp.WaitVisible("#invoice-cash-received"))
	assertText("#invoice-cash-received", "1127.30")
	assertText("#invoice-confirmed-withholding", "32.70")
	assertText("#invoice-outstanding-cash", "0.00")
	var settledActions int
	run(chromedp.Evaluate(`document.querySelectorAll('#record-incoming-payment-link').length`, &settledActions))
	if settledActions != 0 {
		t.Fatal("settled invoice still offered payment recording")
	}

	run(chromedp.Navigate(server.URL + "/payments/incoming/new?invoice_id=" + invoiceID))
	waitForm()
	setValues(`document.querySelector('#reference').value = 'BROWSER-STALE'; document.querySelector('#cash').value = '1.00'; document.querySelector('#allocation_0_cash').value = '1.00'; document.querySelector('#allocation_0_confirmed_withholding').value = '0.00'; document.querySelector('#confirm').checked = true;`)
	click("#record-incoming-payment")
	run(chromedp.WaitVisible("#error-allocation_0_cash"))
	var staleReference string
	run(chromedp.Evaluate(`document.querySelector('#reference').value`, &staleReference))
	if staleReference != "BROWSER-STALE" {
		t.Fatalf("stale reference was not preserved: %q", staleReference)
	}

	run(chromedp.Navigate(firstPaymentURL), chromedp.WaitVisible("#reverse-incoming-payment-panel"))
	click("#reverse-incoming-payment-panel summary")
	run(chromedp.WaitVisible("#reason"), chromedp.SetValue("#reason", "Duplicate customer browser transfer"), chromedp.Click("#confirm"))
	click("#reverse-incoming-payment")
	run(chromedp.WaitVisible(".reversal-history"))
	assertText(".reversal-history .negative", "-100.00")
	run(chromedp.Navigate(server.URL+"/sales/"+invoiceID+"/payments"), chromedp.WaitVisible(".reversal-reason"))
	assertText("#invoice-cash-received", "1027.30")
	assertText("#invoice-outstanding-cash", "100.00")

	run(chromedp.EmulateViewport(390, 844))
	var overflow bool
	run(chromedp.Evaluate(`document.documentElement.scrollWidth > window.innerWidth`, &overflow))
	if overflow {
		t.Fatal("incoming payment history overflows mobile viewport")
	}
	if !strings.HasPrefix(firstPaymentURL, server.URL+"/payments/incoming/") {
		t.Fatalf("non-canonical browser payment URL: %s", firstPaymentURL)
	}
}
