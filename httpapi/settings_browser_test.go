package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/chromedp/chromedp"
)

func TestRealBrowserSettingsOwnerEditorWorkflow(t *testing.T) {
	handler := testServer(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	_, run := newPurchaseDraftBrowser(t)
	run(chromedp.Navigate(server.URL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", "demo-owner"),
		chromedp.Click("button[type=submit]"), chromedp.WaitVisible("#expense-results"))

	run(chromedp.Navigate(server.URL+"/settings/company"), chromedp.WaitVisible("#company-settings-form"))
	var key string
	run(chromedp.Value(`#company-settings-form input[name="idempotency_key"]`, &key))
	if key == "" {
		t.Fatal("company form has no per-submission idempotency key")
	}
	run(chromedp.Evaluate(`
		window.settingsSubmitEvents = [];
		document.querySelector('#company-settings-form').addEventListener('submit', event => {
			window.settingsSubmitEvents.push(event.defaultPrevented);
			event.preventDefault();
		}, true);
	`, nil), chromedp.Click("#save-company-settings"))
	var pending struct {
		Events   []bool `json:"events"`
		Busy     bool   `json:"busy"`
		Disabled bool   `json:"disabled"`
		Status   string `json:"status"`
		Key      string `json:"key"`
	}
	run(chromedp.Evaluate(`({
		events: window.settingsSubmitEvents,
		busy: document.querySelector('#company-settings-form').getAttribute('aria-busy') === 'true',
		disabled: document.querySelector('#save-company-settings').disabled,
		status: document.querySelector('#company-settings-pending').textContent,
		key: document.querySelector('#company-settings-form input[name="idempotency_key"]').value
	})`, &pending))
	if len(pending.Events) != 1 || pending.Events[0] || !pending.Busy || !pending.Disabled || pending.Status != "Saving company profile…" || pending.Key != key {
		t.Fatalf("company pending state = %+v", pending)
	}
	run(chromedp.Evaluate(`document.querySelector('#company-settings-form').requestSubmit()`, nil))
	var duplicateEvents []bool
	run(chromedp.Evaluate(`window.settingsSubmitEvents`, &duplicateEvents))
	if len(duplicateEvents) != 2 || duplicateEvents[0] || !duplicateEvents[1] {
		t.Fatalf("duplicate pending submissions = %v, want [false true]", duplicateEvents)
	}

	run(chromedp.Navigate(server.URL+"/settings/company"), chromedp.WaitVisible("#company-settings-form"),
		chromedp.SetValue("#legal_name", "Chromium Settings Co."), chromedp.SetValue("#contact_email", "chromium@example.test"),
		chromedp.SetValue("#website", "https://chromium.example.test"), chromedp.Click("#include_signature"),
		chromedp.Click("#save-company-settings"), chromedp.WaitVisible("#company-settings-success"))
	assertPurchaseDraftBrowserValue(t, run, "#legal_name", "Chromium Settings Co.")
	assertPurchaseDraftBrowserValue(t, run, `input[name="version"]`, "2")

	run(chromedp.Evaluate(`document.querySelector('#legal_name').value = ''`, nil), chromedp.Click("#save-company-settings"), chromedp.WaitVisible("#error-legal_name"))
	var accessibleError bool
	run(chromedp.Evaluate(`
		document.querySelector('#legal_name').getAttribute('aria-invalid') === 'true' &&
		document.querySelector('#legal_name').getAttribute('aria-describedby') === 'error-legal_name' &&
		document.querySelector('#company-settings-error').getAttribute('role') === 'alert'
	`, &accessibleError))
	if !accessibleError {
		t.Fatal("company validation error is not associated with its input and alert")
	}

	run(chromedp.Navigate(server.URL+"/settings/numbering/purchase_order"), chromedp.WaitVisible("#numbering-settings-form"),
		chromedp.SetValue("#prefix", "CHROME"), chromedp.SetValue("#period_rule", "yearly"), chromedp.SetValue("#next_value", "7"),
		chromedp.Click("#save-numbering-settings"), chromedp.WaitVisible("#numbering-settings-success"))
	assertPurchaseDraftBrowserValue(t, run, "#prefix", "CHROME")
	assertPurchaseDraftBrowserValue(t, run, "#next_value", "7")
	assertPurchaseDraftBrowserValue(t, run, `input[name="version"]`, "2")

	_, companyBody := apiRequest(t, handler, http.MethodGet, "/api/v1/settings/company", "owner-token", "", "")
	company := companyBody["company"].(map[string]any)
	if company["legal_name"] != "Chromium Settings Co." || company["contact_email"] != "chromium@example.test" || company["include_signature"] != false {
		t.Fatalf("API does not reflect Chromium company save: %+v", company)
	}
	_, numberingBody := apiRequest(t, handler, http.MethodGet, "/api/v1/settings/numbering/purchase_order", "owner-token", "", "")
	numbering := numberingBody["numbering"].(map[string]any)
	if numbering["prefix"] != "CHROME" || numbering["period_rule"] != "yearly" || numbering["next_value"] != float64(7) {
		t.Fatalf("API does not reflect Chromium numbering save: %+v", numbering)
	}

	run(chromedp.EmulateViewport(390, 844))
	var compact bool
	run(chromedp.Evaluate(`
		document.documentElement.scrollWidth <= window.innerWidth &&
		Array.from(document.querySelectorAll('#numbering-settings-form input:not([type=hidden]), #numbering-settings-form select, #numbering-settings-form button'))
			.every(element => element.getBoundingClientRect().width >= 44 && element.getBoundingClientRect().height >= 44) &&
		Array.from(document.querySelectorAll('#numbering-settings-form input:not([type=hidden]), #numbering-settings-form select'))
			.every(element => !!document.querySelector('label[for="' + element.id + '"]'))
	`, &compact))
	if !compact {
		t.Fatal("numbering settings form overflows, has small targets, or lacks labels on mobile")
	}
}
