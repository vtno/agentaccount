package httpapi_test

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

func TestRealBrowserMasterDataCreatePendingSuccessAndReadOnly(t *testing.T) {
	handler := testServer(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	_, run := newPurchaseDraftBrowser(t)
	run(chromedp.Navigate(server.URL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", "demo-preparer"),
		chromedp.Click("button[type=submit]"), chromedp.WaitVisible("#expense-results"))
	selectSubmenu := func(resource string) {
		link := `.master-data-nav a[href="/` + resource + `"]`
		run(chromedp.Click(link), chromedp.Poll(`(() => {
			const menu = document.querySelector('.master-data-nav');
			const selected = document.querySelector('`+link+`');
			const current = menu.querySelectorAll('[aria-current="page"]');
			const underlined = Array.from(menu.querySelectorAll('a')).filter(link => getComputedStyle(link).textDecorationLine === 'underline');
			return menu.open && menu.querySelector('summary').classList.contains('active') &&
				current.length === 1 && current[0] === selected && underlined.length === 1 && underlined[0] === selected;
		})()`, nil))
	}
	run(chromedp.Click(".master-data-nav > summary"))
	selectSubmenu("items")
	run(chromedp.Click("#master-data-create-panel > summary"), chromedp.WaitVisible("#items-create-form"))
	var key string
	run(chromedp.Value(`#items-create-form input[name="idempotency_key"]`, &key))
	if key == "" {
		t.Fatal("item form has no idempotency key")
	}
	run(chromedp.Poll(`document.readyState === 'complete'`, nil), chromedp.SetValue("#item-description", "Pending item"), chromedp.Evaluate(`
		window.masterDataSubmitEvents = [];
		document.querySelector('#items-create-form').addEventListener('submit', event => {
			window.masterDataSubmitEvents.push(event.defaultPrevented);
			event.preventDefault();
		}, true);
	`, nil), chromedp.Click("#create-master-data"))
	var pending struct {
		Events   []bool `json:"events"`
		Busy     bool   `json:"busy"`
		Disabled bool   `json:"disabled"`
		Status   string `json:"status"`
		Key      string `json:"key"`
	}
	run(chromedp.Evaluate(`({
		events: window.masterDataSubmitEvents,
		busy: document.querySelector('#items-create-form').getAttribute('aria-busy') === 'true',
		disabled: document.querySelector('#create-master-data').disabled,
		status: document.querySelector('#master-data-create-pending').textContent,
		key: document.querySelector('#items-create-form input[name="idempotency_key"]').value
	})`, &pending))
	if len(pending.Events) != 1 || pending.Events[0] || !pending.Busy || !pending.Disabled || pending.Status != "Creating item…" || pending.Key != key {
		t.Fatalf("item pending state = %+v", pending)
	}

	run(chromedp.Navigate(server.URL+"/items"), chromedp.Click("#master-data-create-panel > summary"),
		chromedp.SetValue("#item-description", "Chromium Service"), chromedp.SetValue("#item-unit", "hour"),
		chromedp.SetValue("#item-sell-price", "1250.55"), chromedp.SetValue("#item-purchase-price", "900.01"),
		chromedp.SetValue("#item-vat", "included"), chromedp.Click("#item-stock"), chromedp.Click("#create-master-data"), chromedp.WaitVisible("#master-data-create-success"))
	assertPurchaseDraftBrowserText(t, run, "#item-exp-test-001 td a", "Chromium Service")

	selectSubmenu("projects")
	run(chromedp.Click("#master-data-create-panel > summary"),
		chromedp.SetValue("#project-name", "Chromium Project"), chromedp.SetValue("#project-code", "CHROMIUM"),
		chromedp.Click("#project-active"), chromedp.Click("#create-master-data"), chromedp.WaitVisible("#master-data-create-success"))
	assertPurchaseDraftBrowserText(t, run, "#project-exp-test-002 td:nth-child(3)", "Inactive")

	selectSubmenu("categories")
	run(chromedp.Click("#master-data-create-panel > summary"),
		chromedp.SetValue("#category-name", "Chromium Category"), chromedp.SetValue("#category-code", "CHROMIUM"),
		chromedp.SetValue("#category-account", "5200"), chromedp.SetValue("#category-valid-from", "2026-01-01"),
		chromedp.SetValue("#category-valid-to", "2026-12-31"), chromedp.Click("#create-master-data"), chromedp.WaitVisible("#master-data-create-success"))
	assertPurchaseDraftBrowserText(t, run, `#category-exp-test-003 td[data-label="Effective dates"]`, "2026-01-01 to 2026-12-31")

	selectSubmenu("payment-accounts")
	run(chromedp.Click("#master-data-create-panel > summary"),
		chromedp.SetValue("#payment-account-name", "Chromium Bank"), chromedp.SetValue("#payment-account-method", "bank"),
		chromedp.SetValue("#payment-account-bank", "private-chromium-account"), chromedp.Click("#create-master-data"), chromedp.WaitVisible("#master-data-create-success"))
	var bankBody string
	run(chromedp.Evaluate(`document.body.innerText`, &bankBody))
	if bankBody == "" || strings.Contains(bankBody, "private-chromium-account") {
		t.Fatal("bank details appeared after browser creation")
	}

	run(chromedp.Navigate(server.URL+"/items"), chromedp.Click("#master-data-create-panel > summary"),
		chromedp.Evaluate(`document.querySelector('#item-description').removeAttribute('required')`, nil),
		chromedp.SetValue("#item-unit", "Preserved unit"), chromedp.Click("#create-master-data"), chromedp.WaitVisible("#error-item-description"))
	assertPurchaseDraftBrowserValue(t, run, "#item-unit", "Preserved unit")
	run(chromedp.EmulateViewport(390, 844))
	var compact struct {
		Fits  bool     `json:"fits"`
		Small []string `json:"small"`
	}
	run(chromedp.Evaluate(`({
		fits: document.documentElement.scrollWidth <= window.innerWidth,
		small: Array.from(document.querySelectorAll('#items-create-form input:not([type=hidden]):not([type=checkbox]), #items-create-form select, #items-create-form button'))
			.filter(element => element.getBoundingClientRect().width < 44 || element.getBoundingClientRect().height < 44)
			.map(element => element.id + ':' + element.getBoundingClientRect().width + 'x' + element.getBoundingClientRect().height)
	})`, &compact))
	if !compact.Fits || len(compact.Small) != 0 {
		t.Fatalf("master-data mobile layout = %+v", compact)
	}
	run(chromedp.Navigate(server.URL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", "demo-approver"),
		chromedp.Click("button[type=submit]"), chromedp.WaitVisible("#expense-results"),
		chromedp.Navigate(server.URL+"/payment-accounts#payment-account-exp-test-004"), chromedp.WaitVisible("#master-data-read-only"), chromedp.WaitVisible("#payment-account-exp-test-004"))
}
