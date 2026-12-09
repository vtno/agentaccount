package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/chromedp/chromedp"
)

func TestRealBrowserContactsCreatePendingValidationRoleAndLink(t *testing.T) {
	handler := testServer(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	_, run := newPurchaseDraftBrowser(t)
	run(chromedp.Navigate(server.URL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", "demo-preparer"),
		chromedp.Click("button[type=submit]"), chromedp.WaitVisible("#expense-results"))
	run(chromedp.Click(`.nav-links a[href='/contacts']`), chromedp.WaitVisible("#contact-create-panel > summary"), chromedp.Click("#contact-create-panel > summary"), chromedp.WaitVisible("#contact-create-form"))
	var key string
	run(chromedp.Value(`#contact-create-form input[name="idempotency_key"]`, &key))
	if key == "" {
		t.Fatal("contact form has no per-submission idempotency key")
	}
	run(chromedp.Poll(`document.readyState === 'complete'`, nil), chromedp.Evaluate(`
		window.contactSubmitEvents = [];
		document.querySelector('#contact-create-form').addEventListener('submit', event => {
			window.contactSubmitEvents.push(event.defaultPrevented);
			event.preventDefault();
		}, true);
	`, nil), chromedp.Click("#create-contact"))
	var pending struct {
		Events   []bool `json:"events"`
		Busy     bool   `json:"busy"`
		Disabled bool   `json:"disabled"`
		Status   string `json:"status"`
		Key      string `json:"key"`
	}
	run(chromedp.Evaluate(`({
		events: window.contactSubmitEvents,
		busy: document.querySelector('#contact-create-form').getAttribute('aria-busy') === 'true',
		disabled: document.querySelector('#create-contact').disabled,
		status: document.querySelector('#contact-create-pending').textContent,
		key: document.querySelector('#contact-create-form input[name="idempotency_key"]').value
	})`, &pending))
	if len(pending.Events) != 1 || pending.Events[0] || !pending.Busy || !pending.Disabled || pending.Status != "Creating contact…" || pending.Key != key {
		t.Fatalf("contact pending state = %+v", pending)
	}
	run(chromedp.Evaluate(`document.querySelector('#contact-create-form').requestSubmit()`, nil))
	var duplicateEvents []bool
	run(chromedp.Evaluate(`window.contactSubmitEvents`, &duplicateEvents))
	if len(duplicateEvents) != 2 || duplicateEvents[0] || !duplicateEvents[1] {
		t.Fatalf("duplicate pending submissions = %v, want [false true]", duplicateEvents)
	}

	run(chromedp.Navigate(server.URL+"/contacts"), chromedp.Click("#contact-create-panel > summary"), chromedp.WaitVisible("#contact-create-form"),
		chromedp.SetValue("#contact-role", "both"), chromedp.SetValue("#contact-legal-name", "Chromium Partner Co."),
		chromedp.SetValue("#contact-display-name", "Chromium Partner"), chromedp.SetValue("#contact-email", "chromium@example.test"),
		chromedp.SetValue("#contact-phone", "02-111-1111"), chromedp.SetValue("#contact-payment-terms", "15 days"),
		chromedp.Click("#create-contact"), chromedp.WaitVisible("#contact-create-success"))
	var linkedName string
	run(chromedp.Text("#contact-exp-test-001 td a", &linkedName))
	if linkedName != "Chromium Partner" {
		t.Fatalf("contact link text = %q", linkedName)
	}
	run(chromedp.Click("#contact-exp-test-001 td a"), chromedp.WaitVisible("#contact-exp-test-001"))

	run(chromedp.Navigate(server.URL+"/contacts"), chromedp.Click("#contact-create-panel > summary"),
		chromedp.Evaluate(`document.querySelector('#contact-legal-name').removeAttribute('required')`, nil),
		chromedp.SetValue("#contact-display-name", "Preserved Invalid Contact"), chromedp.Click("#create-contact"), chromedp.WaitVisible("#error-contact-legal-name"))
	assertPurchaseDraftBrowserValue(t, run, "#contact-display-name", "Preserved Invalid Contact")

	run(chromedp.EmulateViewport(390, 844))
	var compact bool
	run(chromedp.Evaluate(`
		document.documentElement.scrollWidth <= window.innerWidth &&
		Array.from(document.querySelectorAll('#contact-create-form input:not([type=hidden]), #contact-create-form select, #contact-create-form textarea, #contact-create-form button'))
			.every(element => element.getBoundingClientRect().width >= 44 && element.getBoundingClientRect().height >= 44)
	`, &compact))
	if !compact {
		t.Fatal("contact form overflows or has small mobile targets")
	}

	run(chromedp.Navigate(server.URL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", "demo-approver"),
		chromedp.Click("button[type=submit]"), chromedp.WaitVisible("#expense-results"),
		chromedp.Navigate(server.URL+"/contacts#contact-exp-test-001"), chromedp.WaitVisible("#contacts-read-only"), chromedp.WaitVisible("#contact-exp-test-001"))
	_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/contacts", "approver-token", "", "")
	if body["count"] != float64(1) || body["contacts"].([]any)[0].(map[string]any)["web_url"] != "/contacts#contact-exp-test-001" {
		t.Fatalf("API after Chromium workflow = %+v", body)
	}
}
