package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

func TestRealBrowserSalesDraftLifecycleWorkflow(t *testing.T) {
	handler := testServer(t)
	input := salesFixture(t, handler)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/sales", "preparer-token", "browser-sales-fixture", input)
	if response.Code != http.StatusCreated {
		t.Fatalf("browser fixture = %d %s", response.Code, response.Body.String())
	}
	fixture := salesFrom(t, body)
	customerID := fixture["customer"].(map[string]any)["customer_id"].(string)
	projectID := fixture["project_id"].(string)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	_, run := newPurchaseDraftBrowser(t)
	run(chromedp.Navigate(server.URL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", "demo-owner"), chromedp.Click("button[type=submit]"), chromedp.WaitVisible("#expense-results"))
	run(chromedp.Navigate(server.URL+"/sales/new?type=quotation"), chromedp.WaitVisible("#sales-editor"))
	setPurchaseDraftBrowserValues(run,
		[2]string{"#customer_id", customerID}, [2]string{"#customer_name", "Browser Fictional Customer"}, [2]string{"#customer_tax_id", "0105558888888"}, [2]string{"#customer_branch", "00000"},
		[2]string{"#due_date", "2026-11-30"}, [2]string{"#reference", "QT-BROWSER-001"}, [2]string{"#withholding_rate", "3"},
		[2]string{"#line_0_description", "Browser planning workshop"}, [2]string{"#line_0_quantity", "1.5"}, [2]string{"#line_0_unit", "day"}, [2]string{"#line_0_unit_price", "500.00"},
		[2]string{"#line_0_discount", "0.00"}, [2]string{"#line_0_vat_treatment", "excluded"}, [2]string{"#line_0_vat_rate", "7.00"})
	run(chromedp.SetValue("#project_id", projectID), chromedp.Click("#preview-sales-totals"), chromedp.Poll(`document.querySelector('#sales-preview-gross')?.textContent === '802.50'`, nil))
	assertPurchaseDraftBrowserText(t, run, "#sales-preview-gross", "802.50")
	var quotationURL string
	run(chromedp.Click("#save-sale"), chromedp.WaitVisible("#sales-detail .status-draft"), chromedp.Location(&quotationURL), chromedp.Click("#issue-sale"), chromedp.WaitVisible("#sales-issue-form"))
	assertPurchaseDraftBrowserText(t, run, "#sales-issue-total", "802.50 THB")
	assertPurchaseDraftBrowserText(t, run, "#sales-issue-version", "1")
	var pendingKey string
	run(chromedp.Value(`input[name="idempotency_key"]`, &pendingKey), chromedp.Evaluate(`
		window.salesSubmitEvents = [];
		document.querySelector('#sales-issue-form').addEventListener('submit', event => {
			window.salesSubmitEvents.push(event.defaultPrevented);
			event.preventDefault();
		});
	`, nil), chromedp.SetValue("#number", "QT-BROWSER-001"), chromedp.Click("#confirm-issue-sale"))
	var pending struct {
		Events   []bool `json:"events"`
		Busy     bool   `json:"busy"`
		Disabled bool   `json:"disabled"`
		Status   string `json:"status"`
		Key      string `json:"key"`
	}
	run(chromedp.Evaluate(`({
		events: window.salesSubmitEvents,
		busy: document.querySelector('#sales-issue-form').getAttribute('aria-busy') === 'true',
		disabled: document.querySelector('#confirm-issue-sale').disabled,
		status: document.querySelector('#sales-issue-pending').textContent,
		key: document.querySelector('input[name="idempotency_key"]').value
	})`, &pending))
	if len(pending.Events) != 1 || pending.Events[0] || !pending.Busy || !pending.Disabled || pending.Status != "Issuing sales document…" || pending.Key != pendingKey || pendingKey == "" {
		t.Fatalf("sales pending state = %+v", pending)
	}
	run(chromedp.Navigate(quotationURL+"/issue"), chromedp.WaitVisible("#sales-issue-form"), chromedp.SetValue("#number", "QT-BROWSER-001"), chromedp.Evaluate(`document.querySelector('#sales-issue-form').requestSubmit()`, nil), chromedp.WaitVisible("#sales-detail .status-sent"))
	var audit string
	run(chromedp.Text("#sales-audit-history", &audit))
	if !strings.Contains(audit, "sales.issue") {
		t.Fatalf("issue audit = %s", audit)
	}
	run(chromedp.Click("#accept-sale"), chromedp.WaitVisible("#sales-accept-form"), chromedp.Evaluate(`document.querySelector('#sales-accept-form').requestSubmit()`, nil), chromedp.WaitVisible("#sales-detail .status-accepted"))
	run(chromedp.Click("#convert-sale"), chromedp.WaitVisible("#sales-convert-form"), chromedp.Evaluate(`document.querySelector('#sales-convert-form').requestSubmit()`, nil), chromedp.WaitVisible("#sales-detail .status-draft"))
	var invoiceURL, relationships string
	run(chromedp.Location(&invoiceURL), chromedp.Text("#sales-relationships", &relationships))
	if !strings.Contains(relationships, "QT-BROWSER-001") {
		t.Fatalf("converted invoice relationship = %s", relationships)
	}
	run(chromedp.Click("#edit-sale"), chromedp.WaitVisible("#sales-editor"), chromedp.SetValue("#reference", "INV-BROWSER-001"), chromedp.Evaluate(`HTMLFormElement.prototype.submit.call(document.querySelector('#sales-editor'))`, nil), chromedp.WaitVisible("#sales-detail"))
	run(chromedp.Click("#issue-sale"), chromedp.WaitVisible("#sales-issue-form"), chromedp.SetValue("#number", "INV-BROWSER-001"), chromedp.Evaluate(`document.querySelector('#sales-issue-form').requestSubmit()`, nil), chromedp.WaitVisible("#sales-detail .status-issued"))
	run(chromedp.Click("#void-sale"), chromedp.WaitVisible("#sales-void-form"), chromedp.SetValue("#reason", "Browser cancellation"), chromedp.Evaluate(`document.querySelector('#sales-void-form').requestSubmit()`, nil), chromedp.WaitVisible("#sales-detail .status-void"))
	var detail string
	run(chromedp.Text("#sales-detail", &detail), chromedp.Text("#sales-audit-history", &audit))
	if !strings.Contains(detail, "Browser cancellation") || !strings.Contains(audit, "sales.void") {
		t.Fatalf("void detail/audit incomplete: %s / %s", detail, audit)
	}

	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/sales", "preparer-token", "browser-sales-reject-create", input)
	rejected := salesFrom(t, body)
	rejectID := rejected["id"].(string)
	apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+rejectID+"/issue", "preparer-token", "browser-sales-reject-issue", `{"expected_version":1}`)
	run(chromedp.Navigate(server.URL+"/sales/"+rejectID+"/reject"), chromedp.WaitVisible("#sales-reject-form"), chromedp.EmulateViewport(390, 844))
	var accessible bool
	run(chromedp.Evaluate(`
		document.documentElement.scrollWidth <= window.innerWidth &&
		Array.from(document.querySelectorAll('#sales-reject button, #sales-reject textarea, #sales-reject a.button'))
			.filter(element => element.getBoundingClientRect().width > 0 && element.getBoundingClientRect().height > 0)
			.every(element => element.getBoundingClientRect().width >= 44 && element.getBoundingClientRect().height >= 44) &&
		document.querySelector('#reason').required
	`, &accessible))
	if !accessible {
		t.Fatal("sales rejection confirmation is not accessible at mobile width")
	}
	run(chromedp.SetValue("#reason", "Customer declined in browser"), chromedp.Evaluate(`document.querySelector('#sales-reject-form').requestSubmit()`, nil), chromedp.WaitVisible("#sales-detail .status-rejected"))
	run(chromedp.Text("#sales-detail", &detail))
	if !strings.Contains(detail, "Customer declined in browser") {
		t.Fatalf("rejection detail = %s", detail)
	}
	if !strings.HasPrefix(invoiceURL, server.URL+"/sales/") {
		t.Fatalf("converted invoice URL = %q", invoiceURL)
	}
}
