package httpapi_test

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/accessibility"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

func TestRealBrowserPurchaseIssueWithoutJavaScript(t *testing.T) {
	handler := testServer(t)
	created := createPurchaseForWeb(t, handler, purchaseInput, "browser-native-issue-create")
	id := created["id"].(string)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	browser, run := newPurchaseDraftBrowser(t)
	loginPurchaseDraftBrowser(t, server.URL, browser, run)

	run(emulation.SetScriptExecutionDisabled(true), chromedp.Navigate(server.URL+"/purchases/"+id+"/issue"), chromedp.WaitVisible("#purchase-issue-form"))
	var key string
	run(chromedp.Value(`input[name="idempotency_key"]`, &key))
	if key == "" {
		t.Fatal("native issue confirmation has no idempotency key")
	}
	const reason = "Native issue without JavaScript"
	run(chromedp.SetValue("#reason", reason), chromedp.Click("#confirm-issue-purchase"), chromedp.WaitVisible("#purchase-detail .status-issued"))
	assertPurchaseDraftBrowserText(t, run, "#purchase-detail h1", "PO-202611-0001")
	assertPurchaseDraftBrowserText(t, run, "#purchase-detail .totals .total-row.grand strong", "1160.00")
	var audit string
	run(chromedp.Text("#purchase-audit-history", &audit))
	if strings.Count(audit, "purchase.issue") != 1 || !strings.Contains(audit, reason) {
		t.Fatalf("native browser issue audit incomplete or duplicated: %s", audit)
	}
}

func TestRealBrowserPurchaseIssueWorkflow(t *testing.T) {
	handler := testServer(t)
	created := createPurchaseForWeb(t, handler, purchaseInput, "browser-issue-valid-create")
	id := created["id"].(string)
	incomplete := createPurchaseForWeb(t, handler, `{}`, "browser-issue-incomplete-create")
	incompleteID := incomplete["id"].(string)
	permission := createPurchaseForWeb(t, handler, purchaseInput, "browser-issue-permission-create")
	permissionID := permission["id"].(string)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	browser, run := newPurchaseDraftBrowser(t)
	loginPurchaseDraftBrowser(t, server.URL, browser, run)

	issueURL := server.URL + "/purchases/" + id + "/issue"
	run(chromedp.Navigate(server.URL+"/purchases/"+id), chromedp.WaitVisible("#issue-purchase"), chromedp.Click("#issue-purchase"), chromedp.WaitVisible("#purchase-issue-form"))
	assertPurchaseDraftBrowserText(t, run, "#purchase-issue-total", "1160.00 THB")
	assertPurchaseDraftBrowserText(t, run, "#purchase-issue-version", "1")
	assertPurchaseDraftBrowserValue(t, run, `input[name="version"]`, "1")
	var number, key, review string
	run(chromedp.Value("#number", &number), chromedp.Value(`input[name="idempotency_key"]`, &key), chromedp.Text("#purchase-issue", &review))
	if number != "" || key == "" {
		t.Fatalf("automatic numbering/key defaults = %q, %q", number, key)
	}
	for _, expected := range []string{"Document type", "Purchase order", "บริษัท จำลอง จำกัด", "Issuing freezes the company, supplier, line, tax, and total snapshots.", "Issuing creates no expense or payment."} {
		if !strings.Contains(review, expected) {
			t.Fatalf("browser issue confirmation missing %q: %s", expected, review)
		}
	}
	run(chromedp.EmulateViewport(390, 844))
	var accessibleCompact bool
	run(chromedp.Evaluate(`
		document.documentElement.scrollWidth <= window.innerWidth &&
		Array.from(document.querySelectorAll('#purchase-issue button, #purchase-issue input:not([type=hidden]), #purchase-issue textarea, #purchase-issue a.button'))
			.filter(element => element.getBoundingClientRect().width > 0 && element.getBoundingClientRect().height > 0)
			.every(element => element.getBoundingClientRect().width >= 44 && element.getBoundingClientRect().height >= 44) &&
		!!document.querySelector('label[for="number"]') && !!document.querySelector('label[for="reason"]')
	`, &accessibleCompact))
	if !accessibleCompact {
		t.Fatal("browser issue confirmation has overflow, small controls, or missing labels")
	}
	var initialLiveRegion struct {
		Empty   bool `json:"empty"`
		Outside bool `json:"outside"`
	}
	run(chromedp.Evaluate(`({
		empty: document.querySelector('#purchase-issue-pending').textContent === '',
		outside: document.querySelector('#purchase-issue-pending').closest('#purchase-issue-form') === null
	})`, &initialLiveRegion))
	if !initialLiveRegion.Empty || !initialLiveRegion.Outside {
		t.Fatalf("initial purchase issue live region = %+v, want empty and outside the form", initialLiveRegion)
	}
	assertPurchaseIssueLiveRegionAX(t, run)

	run(chromedp.Evaluate(`
		window.issueSubmitEvents = [];
		document.querySelector('#purchase-issue-form').addEventListener('submit', event => {
			window.issueSubmitEvents.push(event.defaultPrevented);
			event.preventDefault();
		});
	`, nil))
	run(chromedp.Click("#confirm-issue-purchase"))
	var pending struct {
		Events   []bool `json:"events"`
		Busy     bool   `json:"busy"`
		Disabled bool   `json:"disabled"`
		Outside  bool   `json:"outside"`
		Status   string `json:"status"`
		Key      string `json:"key"`
	}
	run(chromedp.Evaluate(`({
		events: window.issueSubmitEvents,
		busy: document.querySelector('#purchase-issue-form').getAttribute('aria-busy') === 'true',
		disabled: document.querySelector('#confirm-issue-purchase').disabled,
		outside: document.querySelector('#purchase-issue-pending').closest('#purchase-issue-form') === null,
		status: document.querySelector('#purchase-issue-pending').textContent,
		key: document.querySelector('input[name="idempotency_key"]').value
	})`, &pending))
	if len(pending.Events) != 1 || pending.Events[0] || !pending.Busy || !pending.Disabled || !pending.Outside || pending.Status != "Issuing purchase order…" || pending.Key != key {
		t.Fatalf("first native issue submission pending state = %+v, retained key = %t", pending, pending.Key == key)
	}

	run(chromedp.Evaluate(`
		document.querySelector('#confirm-issue-purchase').click();
		document.querySelector('#purchase-issue-form').requestSubmit();
	`, nil))
	var duplicateEvents []bool
	var duplicateKey string
	run(chromedp.Evaluate(`window.issueSubmitEvents`, &duplicateEvents), chromedp.Value(`input[name="idempotency_key"]`, &duplicateKey))
	if len(duplicateEvents) != 2 || duplicateEvents[0] || !duplicateEvents[1] {
		t.Fatalf("native issue submit defaultPrevented events = %v, want [false true]", duplicateEvents)
	}
	if duplicateKey != key {
		t.Fatalf("duplicate issue submission changed idempotency key = %q, want %q", duplicateKey, key)
	}

	run(chromedp.Navigate(issueURL), chromedp.WaitVisible("#purchase-issue-form"))
	var fresh struct {
		Disabled       bool   `json:"disabled"`
		Busy           bool   `json:"busy"`
		PendingEmpty   bool   `json:"pendingEmpty"`
		PendingOutside bool   `json:"pendingOutside"`
		Key            string `json:"key"`
	}
	run(chromedp.Evaluate(`({
		disabled: document.querySelector('#confirm-issue-purchase').disabled,
		busy: document.querySelector('#purchase-issue-form').hasAttribute('aria-busy'),
		pendingEmpty: document.querySelector('#purchase-issue-pending').textContent === '',
		pendingOutside: document.querySelector('#purchase-issue-pending').closest('#purchase-issue-form') === null,
		key: document.querySelector('input[name="idempotency_key"]').value
	})`, &fresh))
	if fresh.Disabled || fresh.Busy || !fresh.PendingEmpty || !fresh.PendingOutside || fresh.Key == "" {
		t.Fatalf("fresh native issue confirmation state = %+v", fresh)
	}
	assertPurchaseIssueLiveRegionAX(t, run)

	run(chromedp.SetValue("#reason", "Ready for supplier ordering"), chromedp.Click("#confirm-issue-purchase"), chromedp.WaitVisible("#purchase-detail .status-issued"))
	assertPurchaseDraftBrowserText(t, run, "#purchase-detail h1", "PO-202611-0001")
	assertPurchaseDraftBrowserText(t, run, "#purchase-detail .totals .total-row.grand strong", "1160.00")
	var location, issuer, audit string
	run(chromedp.Location(&location), chromedp.Text("#purchase-issuer-snapshot", &issuer), chromedp.Text("#purchase-audit-history", &audit))
	if location != server.URL+"/purchases/"+id {
		t.Fatalf("issued browser location = %q", location)
	}
	for _, expected := range []string{"Fictional Buyer Co.", "123 Fictional Road", "Frozen at issue", "user-preparer"} {
		if !strings.Contains(issuer, expected) {
			t.Fatalf("frozen issuer snapshot missing %q: %s", expected, issuer)
		}
	}
	if strings.Count(audit, "purchase.issue") != 1 || !strings.Contains(audit, "Ready for supplier ordering") || !strings.Contains(audit, "draft v1 → issued v2") {
		t.Fatalf("issued browser audit incomplete or duplicated: %s", audit)
	}
	var issuedMutationControls int
	run(chromedp.Evaluate(`document.querySelectorAll('#issue-purchase, #edit-purchase, #purchase-detail a[href$=".pdf"], #purchase-detail a[href$="/pdf"]').length`, &issuedMutationControls))
	if issuedMutationControls != 0 {
		t.Fatal("issued browser detail still exposes issue, edit, or PDF controls")
	}

	run(chromedp.Navigate(server.URL+"/purchases/"+incompleteID), chromedp.WaitVisible("#purchase-detail"))
	var incompleteAction bool
	run(chromedp.Evaluate(`!!document.querySelector('#issue-purchase')`, &incompleteAction))
	if incompleteAction {
		t.Fatal("incomplete browser draft exposes Issue")
	}
	run(chromedp.Navigate(server.URL+"/purchases/"+incompleteID+"/issue"), chromedp.WaitVisible("#purchase-issue"))
	var invalidControls int
	var invalidText string
	run(chromedp.Evaluate(`document.querySelectorAll('#purchase-issue-form, #confirm-issue-purchase').length`, &invalidControls), chromedp.Text("#purchase-issue", &invalidText))
	if invalidControls != 0 || !strings.Contains(invalidText, "only a complete draft purchase order can be issued") {
		t.Fatalf("incomplete browser issue controls/text = %d: %s", invalidControls, invalidText)
	}

	run(chromedp.Click(".nav-footer button[type=submit]"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", "demo-approver"),
		chromedp.Click("button[type=submit]"), chromedp.WaitVisible("#expense-results"))
	run(chromedp.Navigate(server.URL+"/purchases/"+permissionID), chromedp.WaitVisible("#purchase-detail"))
	var approverAction bool
	run(chromedp.Evaluate(`!!document.querySelector('#issue-purchase')`, &approverAction))
	if approverAction {
		t.Fatal("approver browser detail exposes Issue")
	}
	run(chromedp.Navigate(server.URL+"/purchases/"+permissionID+"/issue"), chromedp.WaitVisible("body"))
	var forbidden string
	run(chromedp.Text("body", &forbidden))
	if !strings.Contains(forbidden, "A preparer or owner role is required to issue purchase orders.") {
		t.Fatalf("approver direct browser issue was not forbidden: %s", forbidden)
	}
}

func assertPurchaseIssueLiveRegionAX(t *testing.T, run purchaseDraftBrowserRun) {
	t.Helper()
	run(chromedp.ActionFunc(func(ctx context.Context) error {
		object, exception, err := runtime.Evaluate(`document.querySelector('#purchase-issue-pending')`).Do(ctx)
		if err != nil {
			return err
		}
		if exception != nil {
			return fmt.Errorf("purchase issue live region evaluation failed: %v", exception)
		}
		if object == nil || object.ObjectID == "" {
			return fmt.Errorf("purchase issue live region DOM node was not found")
		}
		nodes, err := accessibility.GetPartialAXTree().WithObjectID(object.ObjectID).WithFetchRelatives(false).Do(ctx)
		if err != nil {
			return err
		}
		if len(nodes) != 1 {
			return fmt.Errorf("purchase issue live region accessibility nodes = %d, want 1", len(nodes))
		}
		node := nodes[0]
		if node.Ignored {
			return fmt.Errorf("purchase issue live region is ignored: %v", node.IgnoredReasons)
		}
		if node.Role == nil || node.Role.Value.String() != `"status"` {
			return fmt.Errorf("purchase issue live region role = %v, want status", node.Role)
		}
		live := ""
		for _, property := range node.Properties {
			if property.Name == accessibility.PropertyNameLive && property.Value != nil {
				live = property.Value.Value.String()
			}
		}
		if live != `"polite"` {
			return fmt.Errorf("purchase issue live region live property = %s, want polite", live)
		}
		return nil
	}))
}
