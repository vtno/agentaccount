package httpapi_test

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

func TestRealBrowserSalesAdjustmentWorkflows(t *testing.T) {
	handler := testServer(t)
	invoice := adjustmentSourceFixture(t, handler, "invoice")
	taxInvoice := adjustmentSourceFixture(t, handler, "tax_invoice")
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	_, run := newPurchaseDraftBrowser(t)

	run(chromedp.Navigate(server.URL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", "demo-owner"),
		chromedp.Click("button[type=submit]"), chromedp.WaitVisible("#expense-results"))
	run(chromedp.Navigate(server.URL+"/sales/"+invoice["id"].(string)), chromedp.WaitVisible("#new-credit-note-link"), chromedp.Click("#new-credit-note-link"),
		chromedp.WaitVisible("#adjustment-editor"), chromedp.WaitVisible("#save-adjustment"))
	run(chromedp.Poll(`document.readyState === 'complete' && typeof htmx !== 'undefined' && !!document.querySelector('#adjustment-editor')['htmx-internal-data']`, nil))
	run(chromedp.SetValue("#reason", "Browser partial service return"), chromedp.SetValue("#tax_date", "2026-11-17"), chromedp.SetValue("#reference", "CN-REAL-BROWSER"),
		chromedp.SetValue("#line_0_quantity", "0.5"))
	run(chromedp.Evaluate(`document.querySelector('#preview-adjustment').click()`, nil),
		chromedp.Poll(`document.querySelector('#adjustment-signed-gross strong')?.textContent === '-267.50' && document.querySelectorAll('.htmx-request').length === 0 && !document.querySelector('#adjustment-editor').classList.contains('htmx-swapping')`, nil))
	assertPurchaseDraftBrowserText(t, run, "#adjustment-original-gross", "1160.00")
	assertPurchaseDraftBrowserText(t, run, "#adjustment-revised-gross", "892.50")
	assertPurchaseDraftBrowserText(t, run, "#adjustment-difference-gross", "267.50")
	assertPurchaseDraftBrowserText(t, run, "#adjustment-signed-net", "-260.00")
	run(chromedp.Evaluate(`document.querySelector('#adjustment-editor').requestSubmit(document.querySelector('#save-adjustment'))`, nil), chromedp.WaitVisible("#sales-detail .status-draft"))
	var detail, creditURL string
	run(chromedp.Location(&creditURL), chromedp.Text("#sales-detail", &detail))
	for _, expected := range []string{"Original source snapshot", "1070.00", "802.50", "267.50", "-267.50", "Browser partial service return"} {
		if !strings.Contains(detail, expected) {
			t.Fatalf("real browser credit review missing %q: %s", expected, detail)
		}
	}
	run(chromedp.Click("#issue-sale"), chromedp.WaitVisible("#sales-issue-form"))
	assertPurchaseDraftBrowserText(t, run, "#sales-issue-total", "-267.50 THB")
	run(chromedp.SetValue("#number", "CN-REAL-BROWSER-001"), chromedp.Evaluate(`document.querySelector('#sales-issue-form').requestSubmit()`, nil), chromedp.WaitVisible("#sales-detail .status-issued"))
	run(chromedp.Navigate(creditURL+"/issue"), chromedp.WaitVisible("#sales-issue-error-summary"))
	var invalid string
	run(chromedp.Text("#sales-issue", &invalid))
	if !strings.Contains(invalid, "No issue action available") {
		t.Fatalf("real browser invalid issue transition = %s", invalid)
	}
	run(chromedp.Navigate(creditURL), chromedp.WaitVisible("#void-sale"), chromedp.Click("#void-sale"), chromedp.WaitVisible("#sales-void-form"))
	assertPurchaseDraftBrowserText(t, run, "#sales-void-total", "-267.50 THB")
	run(chromedp.SetValue("#reason", "Browser credit correction"), chromedp.Evaluate(`document.querySelector('#sales-void-form').requestSubmit()`, nil), chromedp.WaitVisible("#sales-detail .status-void"))
	run(chromedp.Text("#sales-audit-history", &detail))
	for _, expected := range []string{"sales.create_adjustment", "sales.issue", "sales.void"} {
		if !strings.Contains(detail, expected) {
			t.Fatalf("real browser credit audit missing %q: %s", expected, detail)
		}
	}
	run(
		chromedp.Navigate(server.URL+"/sales?type=credit_note&status=void"),
		chromedp.WaitVisible("#sales-table"),
		chromedp.Poll(`document.readyState === 'complete' && !document.querySelector('[data-list-columns]').hidden`, nil),
		chromedp.Evaluate(`document.querySelector('#document-table-options-toggle').click()`, nil),
		chromedp.WaitVisible("#document-table-options"),
		chromedp.Evaluate(`document.querySelector('[data-list-columns] > summary').click()`, nil),
		chromedp.Evaluate(`document.querySelector('[data-list-columns] input[value="Signed adjustment impact THB"]').click()`, nil),
		chromedp.Poll(`!Array.from(document.querySelectorAll('#sales-table th')).find(cell => cell.textContent.trim() === 'Signed adjustment impact THB').hidden`, nil),
		chromedp.Evaluate(`document.querySelector('#document-table-options .payable-options-close').click()`, nil),
		chromedp.Text("#sales-results", &detail),
	)
	if !strings.Contains(detail, "CN-REAL-BROWSER-001") || !strings.Contains(detail, "-267.50") {
		t.Fatalf("real browser credit list = %s", detail)
	}

	run(chromedp.Navigate(server.URL+"/sales/"+taxInvoice["id"].(string)), chromedp.WaitVisible("#new-debit-note-link"), chromedp.Click("#new-debit-note-link"),
		chromedp.WaitVisible("#adjustment-editor"))
	run(chromedp.Poll(`document.readyState === 'complete' && typeof htmx !== 'undefined' && !!document.querySelector('#adjustment-editor')['htmx-internal-data']`, nil))
	run(chromedp.SetValue("#reason", "Browser additional tax-invoice service"), chromedp.SetValue("#tax_date", "2026-11-17"),
		chromedp.SetValue("#reference", "DN-REAL-BROWSER"), chromedp.SetValue("#line_0_quantity", "0.25"))
	run(chromedp.Evaluate(`document.querySelector('#add-adjustment-line').click()`, nil),
		chromedp.Poll(`!!document.querySelector('#line_1_description') && document.querySelector('#line_1_source_line_number')?.value === '0' && document.querySelectorAll('.htmx-request').length === 0 && !document.querySelector('#adjustment-editor').classList.contains('htmx-swapping')`, nil))
	setPurchaseDraftBrowserValues(run,
		[2]string{"#line_1_description", "Extra real browser manual"}, [2]string{"#line_1_quantity", "1"}, [2]string{"#line_1_unit", "book"},
		[2]string{"#line_1_unit_price", "40.00"}, [2]string{"#line_1_discount", "0.00"}, [2]string{"#line_1_vat_treatment", "none"}, [2]string{"#line_1_vat_rate", "0"})
	run(chromedp.Evaluate(`document.querySelector('#preview-adjustment').click()`, nil),
		chromedp.Poll(`document.querySelector('#adjustment-signed-gross strong')?.textContent === '173.75' && document.querySelectorAll('.htmx-request').length === 0 && !document.querySelector('#adjustment-editor').classList.contains('htmx-swapping')`, nil))
	assertPurchaseDraftBrowserText(t, run, "#adjustment-revised-gross", "1333.75")
	assertPurchaseDraftBrowserText(t, run, "#adjustment-difference-gross", "173.75")
	assertPurchaseDraftBrowserText(t, run, "#adjustment-signed-net", "168.80")
	run(chromedp.Evaluate(`document.querySelector('#adjustment-editor').requestSubmit(document.querySelector('#save-adjustment'))`, nil), chromedp.WaitVisible("#sales-detail .status-draft"))
	run(chromedp.Text("#adjustment-review", &detail))
	for _, expected := range []string{"New debit line", "Extra real browser manual", "173.75", "1333.75", "40.00"} {
		if !strings.Contains(detail, expected) {
			t.Fatalf("real browser debit review missing %q: %s", expected, detail)
		}
	}
	run(chromedp.Click("#issue-sale"), chromedp.WaitVisible("#sales-issue-form"))
	assertPurchaseDraftBrowserText(t, run, "#sales-issue-total", "173.75 THB")
	run(chromedp.SetValue("#number", "DN-REAL-BROWSER-001"), chromedp.Evaluate(`document.querySelector('#sales-issue-form').requestSubmit()`, nil), chromedp.WaitVisible("#sales-detail .status-issued"),
		chromedp.Click("#void-sale"), chromedp.WaitVisible("#sales-void-form"), chromedp.SetValue("#reason", "Browser debit correction"),
		chromedp.Evaluate(`document.querySelector('#sales-void-form').requestSubmit()`, nil), chromedp.WaitVisible("#sales-detail .status-void"))
	run(chromedp.Navigate(server.URL+"/sales?type=debit_note&status=void"), chromedp.WaitVisible("#sales-table"), chromedp.EmulateViewport(390, 844))
	var overflow bool
	run(chromedp.Evaluate(`document.documentElement.scrollWidth > window.innerWidth`, &overflow))
	if overflow {
		t.Fatal("sales adjustment browser workflow overflows mobile viewport")
	}
}
