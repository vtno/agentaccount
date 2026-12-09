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

func TestRealBrowserPurchaseReceivingWorkflow(t *testing.T) {
	handler := testServer(t)
	created := createPurchaseForWeb(t, handler, purchaseInput, "browser-receiving-create")
	id := created["id"].(string)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	browser, run := newPurchaseDraftBrowser(t)
	loginPurchaseDraftBrowser(t, server.URL, browser, run)

	run(chromedp.Navigate(server.URL+"/purchases/"+id+"/issue"), chromedp.WaitVisible("#purchase-issue-form"),
		chromedp.Click("#confirm-issue-purchase"), chromedp.WaitVisible("#receive-purchase"), chromedp.Click("#receive-purchase"), chromedp.WaitVisible("#purchase-receiving-form"))
	assertPurchaseDraftBrowserText(t, run, "#purchase-receiving-version", "2")
	assertPurchaseDraftBrowserText(t, run, `[data-remaining="1"]`, "2")
	assertPurchaseDraftBrowserText(t, run, `[data-remaining="2"]`, "1")
	run(chromedp.EmulateViewport(390, 844))
	var accessibleCompact struct {
		NoOverflow bool     `json:"noOverflow"`
		Controls   bool     `json:"controls"`
		Labels     bool     `json:"labels"`
		Live       bool     `json:"live"`
		Sizes      []string `json:"sizes"`
	}
	run(chromedp.Evaluate(`({
		noOverflow: document.documentElement.scrollWidth <= window.innerWidth,
		controls: Array.from(document.querySelectorAll('#purchase-receiving button:not(.payable-options-toggle), #purchase-receiving input:not([type=hidden]), #purchase-receiving textarea, #purchase-receiving a.button'))
			.filter(element => element.getBoundingClientRect().width > 0 && element.getBoundingClientRect().height > 0)
			.every(element => element.getBoundingClientRect().width >= 44 && element.getBoundingClientRect().height >= 44),
		labels: !!document.querySelector('label[for="receipt-date"]') && !!document.querySelector('label[for="receive-quantity-1"]'),
		live: document.querySelector('#purchase-receiving-pending').closest('#purchase-receiving-form') === null,
		sizes: [document.documentElement.scrollWidth + '/' + window.innerWidth, ...Array.from(document.querySelectorAll('body *')).filter(element => element.getBoundingClientRect().right > window.innerWidth).map(element => element.tagName + '.' + element.className + ':' + element.getBoundingClientRect().left + '-' + element.getBoundingClientRect().right)]
	})`, &accessibleCompact))
	if !accessibleCompact.NoOverflow || !accessibleCompact.Controls || !accessibleCompact.Labels || !accessibleCompact.Live {
		t.Fatalf("browser receiving accessibility = %+v", accessibleCompact)
	}
	assertPurchaseReceivingLiveRegionAX(t, run)
	var key string
	run(chromedp.Value(`input[name="idempotency_key"]`, &key), chromedp.Evaluate(`
		window.receiveSubmitEvents = [];
		document.querySelector('#purchase-receiving-form').addEventListener('submit', event => {
			window.receiveSubmitEvents.push(event.defaultPrevented);
			event.preventDefault();
		});
	`, nil), chromedp.SetValue("#receipt-date", "2026-11-15"), chromedp.SetValue("#receive-quantity-1", "0.25"), chromedp.Click("#confirm-receive-purchase"))
	var pending struct {
		Events   []bool `json:"events"`
		Busy     bool   `json:"busy"`
		Disabled bool   `json:"disabled"`
		Status   string `json:"status"`
		Key      string `json:"key"`
	}
	run(chromedp.Evaluate(`({
		events: window.receiveSubmitEvents,
		busy: document.querySelector('#purchase-receiving-form').getAttribute('aria-busy') === 'true',
		disabled: document.querySelector('#confirm-receive-purchase').disabled,
		status: document.querySelector('#purchase-receiving-pending').textContent,
		key: document.querySelector('input[name="idempotency_key"]').value
	})`, &pending))
	if len(pending.Events) != 1 || pending.Events[0] || !pending.Busy || !pending.Disabled || pending.Status != "Recording goods receipt…" || pending.Key != key {
		t.Fatalf("first receiving pending state = %+v", pending)
	}
	run(chromedp.Evaluate(`document.querySelector('#purchase-receiving-form').requestSubmit()`, nil))
	var duplicateEvents []bool
	run(chromedp.Evaluate(`window.receiveSubmitEvents`, &duplicateEvents))
	if len(duplicateEvents) != 2 || duplicateEvents[0] || !duplicateEvents[1] {
		t.Fatalf("receiving duplicate submit events = %v, want [false true]", duplicateEvents)
	}

	run(chromedp.Navigate(server.URL+"/purchases/"+id+"/receive"), chromedp.WaitVisible("#purchase-receiving-form"),
		chromedp.SetValue("#receipt-date", "2026-11-15"), chromedp.SetValue("#receipt-warehouse", "Bangkok A"),
		chromedp.SetValue("#receipt-note", "Browser partial receipt"), chromedp.SetValue("#receive-quantity-1", "0.25"),
		chromedp.Click("#confirm-receive-purchase"), chromedp.WaitVisible("#purchase-detail"))
	assertPurchaseDraftBrowserText(t, run, `#purchase-lines [data-remaining="1"]`, "1.75 day")
	assertPurchaseDraftBrowserText(t, run, `#purchase-lines [data-remaining="2"]`, "1 book")

	run(chromedp.Click("#receive-purchase"), chromedp.WaitVisible("#purchase-receiving-form"),
		chromedp.SetValue("#receipt-date", "2026-11-16"), chromedp.SetValue("#receipt-note", "Browser second receipt"),
		chromedp.SetValue("#receive-quantity-1", "0.25"), chromedp.SetValue("#receive-quantity-2", "0.5"),
		chromedp.Click("#confirm-receive-purchase"), chromedp.WaitVisible("#purchase-detail"))
	assertPurchaseDraftBrowserText(t, run, `#purchase-lines [data-remaining="1"]`, "1.5 day")
	assertPurchaseDraftBrowserText(t, run, `#purchase-lines [data-remaining="2"]`, "0.5 book")
	var history, audit string
	run(chromedp.Text("#receiving-history", &history), chromedp.Text("#purchase-audit-history", &audit))
	for _, expected := range []string{"Browser partial receipt", "Browser second receipt", "Bangkok A"} {
		if !strings.Contains(history, expected) {
			t.Fatalf("browser receiving history missing %q: %s", expected, history)
		}
	}
	if strings.Count(history, "received ·") != 2 || strings.Count(audit, "purchase.receive") != 2 || strings.Count(audit, "purchase.issue") != 1 {
		t.Fatalf("browser receiving history/audit is incomplete or duplicated: %s / %s", history, audit)
	}
}

func TestRealBrowserPurchaseReceivingWithoutJavaScript(t *testing.T) {
	handler := testServer(t)
	id, _ := createIssuedPurchaseForReceiving(t, handler, purchaseInput, "browser-native-receiving")
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	browser, run := newPurchaseDraftBrowser(t)
	loginPurchaseDraftBrowser(t, server.URL, browser, run)

	run(emulation.SetScriptExecutionDisabled(true), chromedp.Navigate(server.URL+"/purchases/"+id+"/receive"), chromedp.WaitVisible("#purchase-receiving-form"),
		chromedp.SetValue("#receipt-date", "2026-11-15"), chromedp.SetValue("#receive-quantity-2", "0.5"),
		chromedp.Click("#confirm-receive-purchase"), chromedp.WaitVisible("#purchase-detail"))
	assertPurchaseDraftBrowserText(t, run, `#purchase-lines [data-remaining="2"]`, "0.5 book")
	var history string
	run(chromedp.Text("#receiving-history", &history))
	if strings.Count(history, "received ·") != 1 {
		t.Fatalf("native receiving history = %s", history)
	}
}

func assertPurchaseReceivingLiveRegionAX(t *testing.T, run purchaseDraftBrowserRun) {
	t.Helper()
	run(chromedp.ActionFunc(func(ctx context.Context) error {
		object, exception, err := runtime.Evaluate(`document.querySelector('#purchase-receiving-pending')`).Do(ctx)
		if err != nil {
			return err
		}
		if exception != nil {
			return fmt.Errorf("purchase receiving live region evaluation failed: %v", exception)
		}
		if object == nil || object.ObjectID == "" {
			return fmt.Errorf("purchase receiving live region DOM node was not found")
		}
		nodes, err := accessibility.GetPartialAXTree().WithObjectID(object.ObjectID).WithFetchRelatives(false).Do(ctx)
		if err != nil {
			return err
		}
		if len(nodes) != 1 || nodes[0].Ignored || nodes[0].Role == nil || nodes[0].Role.Value.String() != `"status"` {
			return fmt.Errorf("purchase receiving live region is not an exposed status: %+v", nodes)
		}
		live := ""
		for _, property := range nodes[0].Properties {
			if property.Name == accessibility.PropertyNameLive && property.Value != nil {
				live = property.Value.Value.String()
			}
		}
		if live != `"polite"` {
			return fmt.Errorf("purchase receiving live region live property = %s, want polite", live)
		}
		return nil
	}))
}
