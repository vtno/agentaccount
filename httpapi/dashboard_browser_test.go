package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"
)

func TestRealBrowserDashboardWorkflowHTMXDrilldownsRolesAndMobile(t *testing.T) {
	handler := testServer(t)
	_, _ = seedHTTPDashboardScenario(t, handler)

	htmxFilterRequests := make(chan string, 4)
	paymentHTMXRequests := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet && request.URL.Path == "/overview" && request.Header.Get("HX-Target") == "dashboard-content" {
			htmxFilterRequests <- request.URL.Query().Get("date_basis")
		}
		if request.Method == http.MethodGet && request.URL.Path == "/payments" && request.Header.Get("HX-Target") == "payment-activity-content" {
			paymentHTMXRequests <- request.URL.Query().Get("direction")
		}
		handler.ServeHTTP(writer, request)
	}))
	t.Cleanup(server.Close)

	_, run := newPurchaseDraftBrowser(t)
	login := func(identity string) {
		t.Helper()
		run(chromedp.Navigate(server.URL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", identity),
			chromedp.Click("button[type=submit]"), chromedp.WaitVisible("#expense-results"))
	}

	login("demo-owner")
	run(
		chromedp.EmulateViewport(1280, 800),
		emulation.SetEmulatedMedia().WithFeatures([]*emulation.MediaFeature{{Name: "prefers-reduced-motion", Value: "no-preference"}}),
		chromedp.Evaluate(`window.cspViolations = []; document.addEventListener('securitypolicyviolation', e => window.cspViolations.push(e.violatedDirective))`, nil),
		chromedp.Evaluate(`window.navHeightTransitions = new Set();
			document.addEventListener('transitionend', event => {
				if (event.target.matches('.nav-links a') && event.propertyName.startsWith('padding-')) {
					window.navHeightTransitions.add(event.target.id);
				}
			})`, nil),
		chromedp.Click(`.nav-links a[href="/overview"]`),
		chromedp.WaitVisible("#dashboard-content"),
		chromedp.WaitVisible("#metric-commitments"),
		chromedp.WaitVisible("#queue-exports"),
		chromedp.Poll(`window.navHeightTransitions.has('nav-overview') && window.navHeightTransitions.has('nav-expenses') &&
			document.querySelector('#nav-overview').offsetHeight === 42 && document.querySelector('#nav-expenses').offsetHeight === 36`, nil),
	)

	var overviewCheck struct {
		AccentCount     int      `json:"accent_count"`
		OverviewActive  bool     `json:"overview_active"`
		ExpensesActive  bool     `json:"expenses_active"`
		TrendBars       int      `json:"trend_bars"`
		CSPViolations   []string `json:"csp_violations"`
		CommitmentsText string   `json:"commitments_text"`
		NetCashText     string   `json:"net_cash_text"`
	}
	run(chromedp.Evaluate(`({
		accent_count: document.querySelectorAll('.metric-accent').length,
		overview_active: document.querySelector('.nav-links a[href="/overview"]').classList.contains('active'),
		expenses_active: document.querySelector('.nav-links a[href="/expenses"]').classList.contains('active'),
		trend_bars: document.querySelectorAll('#dashboard-trend svg.trend-bar').length,
		csp_violations: window.cspViolations || [],
		commitments_text: document.querySelector('#metric-commitments').innerText,
		net_cash_text: document.querySelector('#metric-net-cash').innerText
	})`, &overviewCheck))

	if overviewCheck.AccentCount != 1 || !overviewCheck.OverviewActive || overviewCheck.ExpensesActive ||
		overviewCheck.TrendBars == 0 || len(overviewCheck.CSPViolations) != 0 ||
		!strings.Contains(overviewCheck.CommitmentsText, "Excluded from approved expenses") ||
		!strings.Contains(overviewCheck.NetCashText, "Not a bank balance") {
		t.Fatalf("overview check failed: %+v", overviewCheck)
	}

	run(chromedp.Click("#dashboard-trend .table-column-toolbar > button"),
		chromedp.Click(`#dashboard-trend input[value="Issued sales THB"]`))
	var tableOptionsWork bool
	run(chromedp.Evaluate(`(() => {
		const table = document.querySelector('#dashboard-trend table');
		return !!document.querySelector('#dashboard-trend > .table-card-header > h2 + .table-column-toolbar') &&
			table.tHead.rows[0].cells[0].matches('[data-table-date]') &&
			getComputedStyle(table.tBodies[0].rows[0].cells[0]).whiteSpace === 'nowrap' &&
			table.tHead.rows[0].cells[2].hidden && table.tBodies[0].rows[0].cells[2].hidden;
	})()`, &tableOptionsWork))
	if !tableOptionsWork {
		t.Fatal("table options did not hide the selected column or preserve the date column")
	}
	run(chromedp.Click("#dashboard-trend [data-reset-list-columns]"), chromedp.Click("#dashboard-trend .payable-options-close"))

	// HTMX filter swap preserves focus/page and pushes URL cleanly.
	run(
		chromedp.Poll(`document.readyState === 'complete' && typeof htmx !== 'undefined' && !!document.querySelector('#dashboard-filters')?.['htmx-internal-data'] && document.querySelectorAll('.htmx-request').length === 0`, nil, chromedp.WithPollingTimeout(0)),
		chromedp.Click("#dashboard-period > summary"),
		chromedp.SetValue("#dashboard-from", "2026-11-17"),
		chromedp.SetValue("#dashboard-to", "2026-11-17"),
		chromedp.SetValue("#dashboard-date-basis", "tax_date"),
		chromedp.Click("#apply-dashboard-filters"),
		chromedp.ActionFunc(func(ctx context.Context) error {
			select {
			case basis := <-htmxFilterRequests:
				if basis != "tax_date" {
					return fmt.Errorf("htmx date_basis = %q", basis)
				}
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}),
		chromedp.Poll(`window.location.search.includes('date_basis=tax_date')`, nil),
		chromedp.WaitVisible("#dashboard-meaning"),
	)
	var pushedURL, salesText string
	run(chromedp.Location(&pushedURL), chromedp.Click("#metric-issued-sales summary"), chromedp.Text("#metric-issued-sales", &salesText))
	if !strings.Contains(pushedURL, "date_basis=tax_date") || !strings.Contains(salesText, "1 CN") {
		t.Fatalf("htmx filtered dashboard url=%q sales=%q", pushedURL, salesText)
	}

	// Native fallback works identically without JS interception.
	run(
		chromedp.Navigate(server.URL+"/overview?from=2026-11-01&to=2026-11-30&date_basis=document_date&time_zone=Asia/Bangkok"),
		chromedp.Poll(`document.readyState === 'complete'`, nil, chromedp.WithPollingTimeout(0)),
		chromedp.WaitVisible("#dashboard-content"),
	)
	run(chromedp.Click("#metric-issued-sales summary"), chromedp.Text("#metric-issued-sales", &salesText))
	if !strings.Contains(salesText, "1 inv / 1 CN") {
		t.Fatalf("native filtered sales = %q", salesText)
	}

	// Click-through from dashboard measures lands on the underlying filtered records.
	run(chromedp.Click("#metric-issued-sales a.metric-link"), chromedp.Poll(`window.location.pathname === '/sales'`, nil), chromedp.WaitVisible(".table-wrap"))
	// Reveal the optional signed adjustment impact column via Table options to verify invoice+CN signed totals.
	run(
		chromedp.Click("#document-table-options-toggle"),
		chromedp.WaitVisible("#document-table-options"),
		chromedp.WaitVisible("[data-list-columns] > summary"),
		chromedp.Click("[data-list-columns] > summary"),
		chromedp.Click(`[data-list-columns] input[value="Signed adjustment impact THB"]`),
		chromedp.Click("#document-table-options .payable-options-close"),
	)
	var drillLocation, salesTableText string
	run(chromedp.Location(&drillLocation), chromedp.Text("#sales-results", &salesTableText))
	if !strings.Contains(drillLocation, "/sales?") || !strings.Contains(drillLocation, "scope=recognized") || !strings.Contains(drillLocation, "status=issued") {
		t.Fatalf("sales drilldown location = %q", drillLocation)
	}
	if !strings.Contains(salesTableText, "892.50") || !strings.Contains(salesTableText, "1160.00") || !strings.Contains(salesTableText, "-267.50") {
		t.Fatalf("sales drilldown missing invoice+CN signed totals: %q", salesTableText)
	}

	run(chromedp.Navigate(server.URL+"/overview?from=2026-11-01&to=2026-11-30"), chromedp.Poll(`document.readyState === 'complete'`, nil, chromedp.WithPollingTimeout(0)), chromedp.WaitVisible("#metric-net-cash"))
	run(chromedp.Click("#metric-net-cash a.metric-link"), chromedp.Poll(`window.location.pathname === '/payments'`, nil), chromedp.WaitVisible("#payment-activity-results"))
	var paymentsText string
	run(chromedp.Location(&drillLocation), chromedp.Text("#payment-activity-results", &paymentsText))
	if !strings.Contains(drillLocation, "/payments?") || !strings.Contains(paymentsText, "200.00") || !strings.Contains(paymentsText, "100.00") {
		t.Fatalf("payments drilldown url=%q text=%q", drillLocation, paymentsText)
	}
	run(
		chromedp.Poll(`document.readyState === 'complete' && typeof htmx !== 'undefined' && !!document.querySelector('#payment-activity-filters')?.['htmx-internal-data'] && document.querySelectorAll('.htmx-request').length === 0`, nil, chromedp.WithPollingTimeout(0)),
		chromedp.Click("#payment-activity-period > summary"),
		chromedp.SetValue(`#pay-direction`, "incoming"),
		chromedp.Click("#apply-payment-activity-filters"),
		chromedp.ActionFunc(func(ctx context.Context) error {
			select {
			case dir := <-paymentHTMXRequests:
				if dir != "incoming" {
					return fmt.Errorf("htmx payment direction = %q", dir)
				}
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}),
		chromedp.Poll(`window.location.search.includes('direction=incoming') && document.querySelectorAll('.htmx-request').length === 0 && !document.querySelector('#payment-activity-content').classList.contains('htmx-swapping') && !!document.querySelector('#payment-activity-results') && document.querySelector('#payment-activity-results').innerText.includes('Allocations and reversals (1)')`, nil, chromedp.WithPollingTimeout(0)),
	)
	run(chromedp.Text("#payment-activity-results", &paymentsText))
	if !strings.Contains(paymentsText, "200.00") || strings.Contains(paymentsText, "OUT-DASH-001") {
		t.Fatalf("filtered incoming payments = %q", paymentsText)
	}

	run(chromedp.Navigate(server.URL+"/overview?from=2026-11-01&to=2026-11-30"), chromedp.Poll(`document.readyState === 'complete'`, nil, chromedp.WithPollingTimeout(0)), chromedp.WaitVisible("#metric-payables"))
	run(chromedp.Click("#metric-payables a.metric-link"), chromedp.Poll(`window.location.pathname === '/payables/outstanding' &&
		document.querySelector('#payable-records')?.getBoundingClientRect().height > 0`, nil))
	run(chromedp.Location(&drillLocation))
	if !strings.Contains(drillLocation, "/payables/outstanding") {
		t.Fatalf("payables drilldown location = %q", drillLocation)
	}

	// A short desktop viewport keeps Sign out visible while the menu and page scroll separately.
	run(chromedp.EmulateViewport(1024, 540),
		chromedp.Navigate(server.URL+"/overview?from=2026-11-01&to=2026-11-30"), chromedp.WaitVisible("#dashboard-content"))
	var sidebar struct {
		FooterVisible bool `json:"footer_visible"`
		MenuScrolled  bool `json:"menu_scrolled"`
		FooterPinned  bool `json:"footer_pinned"`
	}
	run(chromedp.Evaluate(`(() => {
		const links = document.querySelector('.nav-links');
		const footer = document.querySelector('.nav-footer');
		const initialFooter = footer.getBoundingClientRect();
		const initialPageScroll = window.scrollY;
		links.querySelector('details').open = true;
		links.scrollTop = links.scrollHeight;
		const settings = links.querySelector('a[href="/settings/company"]').getBoundingClientRect();
		const menu = links.getBoundingClientRect();
		const menuScrolled = links.scrollTop > 0 && window.scrollY === initialPageScroll &&
			settings.top >= menu.top && settings.bottom <= menu.bottom + 1;
		window.scrollBy(0, 450);
		return {
			footer_visible: initialFooter.top >= 0 && initialFooter.bottom <= window.innerHeight,
			menu_scrolled: menuScrolled,
			footer_pinned: window.scrollY > initialPageScroll &&
				Math.abs(footer.getBoundingClientRect().top - initialFooter.top) < 1
		};
	})()`, &sidebar))
	if !sidebar.FooterVisible || !sidebar.MenuScrolled || !sidebar.FooterPinned {
		t.Fatalf("desktop sidebar layout issues: %+v", sidebar)
	}

	// Mobile viewport responsiveness: zero horizontal overflow and >=44px interactive touch targets.
	run(chromedp.EmulateViewport(390, 844),
		chromedp.Navigate(server.URL+"/overview?from=2026-11-01&to=2026-11-30"), chromedp.WaitVisible("#dashboard-content"))
	var mobileIssues struct {
		Overflow      bool     `json:"overflow"`
		Width         int      `json:"scroll_width"`
		TooSmall      []string `json:"too_small"`
		FooterVisible bool     `json:"footer_visible"`
	}
	run(chromedp.Evaluate(`({
		overflow: document.documentElement.scrollWidth > window.innerWidth,
		scroll_width: document.documentElement.scrollWidth,
		footer_visible: document.querySelector('.nav-footer').getBoundingClientRect().bottom <= window.innerHeight,
		too_small: Array.from(document.querySelectorAll('button,input:not([type=hidden]):not([type=radio]):not([type=checkbox]),select,textarea,.nav-links a,#dashboard-content a'))
			.filter(el => !el.matches('.nav-signout, .search-field input, .payable-options-toggle'))
			.filter(el => el.getBoundingClientRect().width > 0 && el.getBoundingClientRect().height > 0)
			.filter(el => el.getBoundingClientRect().width < 44 || el.getBoundingClientRect().height < 44)
			.map(el => el.id || el.textContent.trim() || el.tagName)
	})`, &mobileIssues))
	if mobileIssues.Overflow || len(mobileIssues.TooSmall) != 0 || !mobileIssues.FooterVisible {
		t.Fatalf("mobile layout issues: %+v", mobileIssues)
	}

	// Sign out and confirm preparer does not see Recent exports queue.
	run(chromedp.Click(".nav-footer button[type=submit]"), chromedp.WaitVisible("#identity"))
	login("demo-preparer")
	run(chromedp.Click(`.nav-links a[href="/overview"]`), chromedp.Poll(`window.location.pathname === '/overview'`, nil), chromedp.WaitVisible("#dashboard-content"))
	var exportQueueCount int
	run(chromedp.Evaluate(`document.querySelectorAll('#queue-exports').length`, &exportQueueCount))
	if exportQueueCount != 0 {
		t.Fatalf("preparer saw %d export queues", exportQueueCount)
	}
}
