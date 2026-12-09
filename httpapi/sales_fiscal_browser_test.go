package httpapi_test

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

func TestRealBrowserFiscalDocumentWorkflows(t *testing.T) {
	handler := testServer(t)
	invoice := issueSalesActionFixture(t, handler, "fiscal-real-browser", "invoice")
	invoiceID := invoice["id"].(string)
	_, allocation := fiscalPaymentFixture(t, handler, invoiceID, "fiscal-real-browser-payment", "100.00")
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	_, run := newPurchaseDraftBrowser(t)

	run(chromedp.Navigate(server.URL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", "demo-owner"),
		chromedp.Click("button[type=submit]"), chromedp.WaitVisible("#expense-results"), chromedp.Navigate(server.URL+"/sales/"+invoiceID), chromedp.WaitVisible("#new-receipt-link"))
	run(chromedp.Click("#new-receipt-link"), chromedp.WaitVisible("#fiscal-editor"), chromedp.WaitVisible(`[data-receipt-allocation-id="`+allocation["id"].(string)+`"]`),
		chromedp.Evaluate(`document.querySelector('#allocation_0').click()`, nil), chromedp.Poll(`document.querySelector('#allocation_0').checked === true`, nil))
	run(chromedp.SetValue("#document_date", "2026-11-15"), chromedp.SetValue("#reference", "BROWSER-RECEIPT-001"), chromedp.Evaluate(`document.querySelector('#fiscal-editor').requestSubmit(document.querySelector('#save-fiscal'))`, nil), chromedp.WaitVisible("#sales-detail .status-draft"))
	assertPurchaseDraftBrowserText(t, run, "#receipt-received-cash", "100.00")
	var detail string
	run(chromedp.Text("#sales-detail", &detail))
	for _, expected := range []string{"BROWSER-RECEIPT-001", "Source invoice snapshot", "Receipt payment snapshots", "sales.create_receipt"} {
		if !strings.Contains(detail, expected) {
			t.Fatalf("browser receipt detail missing %q: %s", expected, detail)
		}
	}
	run(chromedp.Click("#issue-sale"), chromedp.WaitVisible("#sales-issue-form"), chromedp.SetValue("#number", "RC-BROWSER-001"),
		chromedp.Evaluate(`document.querySelector('#sales-issue-form').requestSubmit()`, nil), chromedp.WaitVisible("#sales-detail .status-issued"),
		chromedp.Click("#void-sale"), chromedp.WaitVisible("#sales-void-form"), chromedp.SetValue("#reason", "Browser receipt correction"),
		chromedp.Evaluate(`document.querySelector('#sales-void-form').requestSubmit()`, nil), chromedp.WaitVisible("#sales-detail .status-void"))
	run(chromedp.Text("#sales-audit-history", &detail))
	if !strings.Contains(detail, "sales.issue") || !strings.Contains(detail, "sales.void") {
		t.Fatalf("browser receipt audit = %s", detail)
	}

	run(chromedp.Navigate(server.URL+"/sales/"+invoiceID), chromedp.WaitVisible("#new-tax-invoice-link"), chromedp.Click("#new-tax-invoice-link"),
		chromedp.WaitVisible("#fiscal-editor"), chromedp.SetValue("#document_date", "2026-11-15"), chromedp.SetValue("#tax_date", "2026-11-15"), chromedp.SetValue("#reference", "BROWSER-TAX-001"),
		chromedp.Evaluate(`document.querySelector('#fiscal-editor').requestSubmit(document.querySelector('#save-fiscal'))`, nil), chromedp.WaitVisible("#sales-detail .status-draft"))
	run(chromedp.Text("#sales-detail", &detail))
	for _, expected := range []string{"BROWSER-TAX-001", "2026-11-15", "user-owner", "sales.create_tax_invoice"} {
		if !strings.Contains(detail, expected) {
			t.Fatalf("browser tax detail missing %q: %s", expected, detail)
		}
	}
	run(chromedp.Click("#issue-sale"), chromedp.WaitVisible("#sales-issue-form"), chromedp.SetValue("#number", "TX-BROWSER-001"),
		chromedp.Evaluate(`document.querySelector('#sales-issue-form').requestSubmit()`, nil), chromedp.WaitVisible("#sales-detail .status-issued"),
		chromedp.Click("#void-sale"), chromedp.WaitVisible("#sales-void-form"), chromedp.SetValue("#reason", "Browser tax correction"),
		chromedp.Evaluate(`document.querySelector('#sales-void-form').requestSubmit()`, nil), chromedp.WaitVisible("#sales-detail .status-void"))
	run(chromedp.Navigate(server.URL+"/sales?type=tax_invoice&status=void"), chromedp.WaitVisible("#sales-table"), chromedp.Text("#sales-results", &detail))
	if !strings.Contains(detail, "TX-BROWSER-001") || !strings.Contains(detail, "1 matching sales documents") {
		t.Fatalf("browser fiscal list = %s", detail)
	}
	run(chromedp.EmulateViewport(390, 844))
	var overflow bool
	run(chromedp.Evaluate(`document.documentElement.scrollWidth > window.innerWidth`, &overflow))
	if overflow {
		t.Fatal("fiscal browser workflow overflows mobile viewport")
	}
}
