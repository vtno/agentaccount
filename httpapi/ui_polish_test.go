package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

func TestNavigationLinksAndErrorBackLinksForPaymentsAndSettings(t *testing.T) {
	handler := testServer(t)
	owner := loginWeb(t, handler, "demo-owner")

	paymentsPage := webRequest(t, handler, http.MethodGet, "/payments", owner, nil)
	if paymentsPage.Code != http.StatusOK {
		t.Fatalf("GET /payments = %d", paymentsPage.Code)
	}
	if !strings.Contains(paymentsPage.Body.String(), `class="active" aria-current="page" href="/payments"`) ||
		!strings.Contains(paymentsPage.Body.String(), `href="/settings/company"`) {
		t.Fatalf("payments nav missing expected links/active state")
	}

	settingsPage := webRequest(t, handler, http.MethodGet, "/settings/company", owner, nil)
	if settingsPage.Code != http.StatusOK {
		t.Fatalf("GET /settings/company = %d", settingsPage.Code)
	}
	if !strings.Contains(settingsPage.Body.String(), `class="active" aria-current="page" href="/settings/company"`) ||
		!strings.Contains(settingsPage.Body.String(), `href="/payments"`) {
		t.Fatalf("settings nav missing expected links/active state")
	}

	missingPayment := webRequest(t, handler, http.MethodGet, "/payments/does-not-exist", owner, nil)
	if missingPayment.Code != http.StatusNotFound || !strings.Contains(missingPayment.Body.String(), `href="/payments">Back to payments</a>`) {
		t.Fatalf("missing payment error = %d body=%s", missingPayment.Code, missingPayment.Body.String())
	}
}

func TestRealBrowserDesktopNoMetricOrTableClipping(t *testing.T) {
	handler := testServer(t)
	_, _ = seedHTTPDashboardScenario(t, handler)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	_, run := newPurchaseDraftBrowser(t)
	run(
		chromedp.EmulateViewport(1280, 900),
		chromedp.Navigate(server.URL+"/login"),
		chromedp.WaitVisible("#identity"),
		chromedp.SetValue("#identity", "demo-owner"),
		chromedp.Click("button[type=submit]"),
		chromedp.WaitVisible("#expense-results"),
	)

	// Verify Overview desktop metrics and tables do not overflow at 1280px.
	run(
		chromedp.Click(`.nav-links a[href="/overview"]`),
		chromedp.WaitVisible("#dashboard-content"),
		chromedp.WaitVisible("#dashboard-trend"),
		chromedp.WaitVisible("#queue-exports"),
		chromedp.Evaluate(`document.querySelectorAll('details.dashboard-queue').forEach(d => { d.open = true; })`, nil),
	)
	var overviewOverflow []string
	run(chromedp.Evaluate(`
		Array.from(document.querySelectorAll('.summary .card, .summary .metric, #dashboard-trend .table-wrap, #queue-drafts .table-wrap, #queue-awaiting-review .table-wrap, #queue-overdue .table-wrap, #queue-exports .table-wrap'))
			.filter(el => el.scrollWidth > el.clientWidth + 1)
			.map(el => (el.id || el.className) + ':' + el.scrollWidth + '>' + el.clientWidth)
	`, &overviewOverflow))
	if len(overviewOverflow) != 0 {
		t.Fatalf("overview desktop overflow at 1280px: %v", overviewOverflow)
	}

	var draftHeadline string
	run(chromedp.Text("#queue-drafts tbody tr td strong", &draftHeadline, chromedp.ByQuery))
	if !strings.HasPrefix(strings.TrimSpace(draftHeadline), "Draft ") && !strings.HasPrefix(strings.TrimSpace(draftHeadline), "BILL-") {
		t.Fatalf("unexpected draft queue headline %q", draftHeadline)
	}

	// Verify Sales list table and sales detail line items table do not overflow at 1280px.
	run(
		chromedp.Navigate(server.URL+"/sales?scope=all"),
		chromedp.WaitVisible("#sales-table"),
	)
	var salesOverflow []string
	run(chromedp.Evaluate(`
		Array.from(document.querySelectorAll('#sales-results .table-wrap'))
			.filter(el => el.scrollWidth > el.clientWidth + 1)
			.map(el => (el.id || el.className) + ':' + el.scrollWidth + '>' + el.clientWidth)
	`, &salesOverflow))
	if len(salesOverflow) != 0 {
		t.Fatalf("sales list desktop overflow at 1280px: %v", salesOverflow)
	}

	run(
		chromedp.Navigate(server.URL+"/sales?type=invoice"),
		chromedp.WaitVisible("#sales-table"),
		chromedp.Click(`#sales-table tbody tr a`),
		chromedp.WaitVisible("#sales-lines"),
	)
	var salesDetailOverflow []string
	run(chromedp.Evaluate(`
		Array.from(document.querySelectorAll('.detail-grid .table-wrap'))
			.filter(el => el.scrollWidth > el.clientWidth + 1)
			.map(el => (el.id || el.className) + ':' + el.scrollWidth + '>' + el.clientWidth)
	`, &salesDetailOverflow))
	if len(salesDetailOverflow) != 0 {
		t.Fatalf("sales detail desktop overflow at 1280px: %v", salesDetailOverflow)
	}

	// Verify sidebar links navigate cleanly to Payments and Settings.
	run(
		chromedp.Click(`.nav-links a[href="/payments"]`),
		chromedp.WaitVisible("#payment-activity-results"),
		chromedp.Click(`.nav-links a[href="/settings/company"]`),
		chromedp.WaitVisible("#company-settings-form"),
	)
}
