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

func TestRealBrowserPurchaseCloseAndVoidWorkflow(t *testing.T) {
	for _, action := range []string{"close", "void"} {
		t.Run(action, func(t *testing.T) {
			handler := testServer(t)
			id, _ := createIssuedPurchaseForReceiving(t, handler, purchaseInput, "browser-"+action)
			server := httptest.NewServer(handler)
			t.Cleanup(server.Close)
			_, run := newPurchaseDraftBrowser(t)
			run(chromedp.Navigate(server.URL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", "demo-approver"),
				chromedp.Click("button[type=submit]"), chromedp.WaitVisible("#expense-results"))
			run(chromedp.Navigate(server.URL+"/purchases/"+id), chromedp.WaitVisible("#"+action+"-purchase"),
				chromedp.Click("#"+action+"-purchase"), chromedp.WaitVisible("#purchase-"+action+"-form"))
			assertPurchaseDraftBrowserText(t, run, "#purchase-"+action+"-total", "1160.00 THB")
			assertPurchaseDraftBrowserText(t, run, "#purchase-"+action+"-version", "2")
			var review string
			run(chromedp.Text("#purchase-"+action, &review))
			for _, expected := range []string{"Purchase order", "PO-202611-0001", "บริษัท จำลอง จำกัด", "Current status", "issued"} {
				if !strings.Contains(review, expected) {
					t.Fatalf("browser %s confirmation missing %q: %s", action, expected, review)
				}
			}
			if action == "close" && !strings.Contains(review, "does not recognize an expense or record a payment") {
				t.Fatalf("close consequence missing: %s", review)
			}
			if action == "void" && !strings.Contains(review, "retains issued snapshots, receiving history, and audit history; it is not deletion") {
				t.Fatalf("void consequence missing: %s", review)
			}
			run(chromedp.EmulateViewport(390, 844))
			var accessibleCompact bool
			run(chromedp.Evaluate(fmt.Sprintf(`
				document.documentElement.scrollWidth <= window.innerWidth &&
				Array.from(document.querySelectorAll('#purchase-%[1]s button, #purchase-%[1]s textarea, #purchase-%[1]s a.button'))
					.filter(element => element.getBoundingClientRect().width > 0 && element.getBoundingClientRect().height > 0)
					.every(element => element.getBoundingClientRect().width >= 44 && element.getBoundingClientRect().height >= 44) &&
				!!document.querySelector('label[for="reason"]') && document.querySelector('#reason').required &&
				document.querySelector('#purchase-%[1]s-pending').closest('#purchase-%[1]s-form') === null
			`, action), &accessibleCompact))
			if !accessibleCompact {
				t.Fatalf("browser %s confirmation has overflow, small controls, or inaccessible fields/live region", action)
			}
			assertPurchaseTransitionLiveRegionAX(t, run, action)

			var key string
			run(chromedp.Value(`input[name="idempotency_key"]`, &key), chromedp.Evaluate(fmt.Sprintf(`
				window.transitionSubmitEvents = [];
				document.querySelector('#purchase-%s-form').addEventListener('submit', event => {
					window.transitionSubmitEvents.push(event.defaultPrevented);
					event.preventDefault();
				});
			`, action), nil), chromedp.SetValue("#reason", "Browser "+action+" reason"), chromedp.Click("#confirm-"+action+"-purchase"))
			var pending struct {
				Events   []bool `json:"events"`
				Busy     bool   `json:"busy"`
				Disabled bool   `json:"disabled"`
				Status   string `json:"status"`
				Key      string `json:"key"`
			}
			run(chromedp.Evaluate(fmt.Sprintf(`({
				events: window.transitionSubmitEvents,
				busy: document.querySelector('#purchase-%[1]s-form').getAttribute('aria-busy') === 'true',
				disabled: document.querySelector('#confirm-%[1]s-purchase').disabled,
				status: document.querySelector('#purchase-%[1]s-pending').textContent,
				key: document.querySelector('input[name="idempotency_key"]').value
			})`, action), &pending))
			wantPending := "Closing purchase order…"
			if action == "void" {
				wantPending = "Voiding purchase order…"
			}
			if len(pending.Events) != 1 || pending.Events[0] || !pending.Busy || !pending.Disabled || pending.Status != wantPending || pending.Key != key || key == "" {
				t.Fatalf("browser %s pending state = %+v", action, pending)
			}
			run(chromedp.Evaluate(fmt.Sprintf(`document.querySelector('#purchase-%s-form').requestSubmit()`, action), nil))
			var duplicateEvents []bool
			run(chromedp.Evaluate(`window.transitionSubmitEvents`, &duplicateEvents))
			if len(duplicateEvents) != 2 || duplicateEvents[0] || !duplicateEvents[1] {
				t.Fatalf("browser %s duplicate submit events = %v", action, duplicateEvents)
			}

			run(chromedp.Navigate(server.URL+"/purchases/"+id+"/"+action), chromedp.WaitVisible("#purchase-"+action+"-form"),
				chromedp.SetValue("#reason", "Browser "+action+" reason"), chromedp.Click("#confirm-"+action+"-purchase"),
				chromedp.WaitVisible("#purchase-detail .status-"+map[string]string{"close": "closed", "void": "void"}[action]))
			var audit, metadata string
			run(chromedp.Text("#purchase-audit-history", &audit), chromedp.Text("#purchase-detail", &metadata))
			if strings.Count(audit, "purchase."+action) != 1 || !strings.Contains(audit, "Browser "+action+" reason") || !strings.Contains(metadata, "Browser "+action+" reason") {
				t.Fatalf("browser %s audit/detail incomplete or duplicated: %s", action, audit)
			}
			var remainingActions int
			run(chromedp.Evaluate(`document.querySelectorAll('#close-purchase, #void-purchase, #receive-purchase').length`, &remainingActions))
			if remainingActions != 0 {
				t.Fatalf("browser %s detail retains workflow actions", action)
			}
		})
	}
}

func TestRealBrowserPurchaseCloseAndVoidWithoutJavaScript(t *testing.T) {
	for _, action := range []string{"close", "void"} {
		t.Run(action, func(t *testing.T) {
			handler := testServer(t)
			id, _ := createIssuedPurchaseForReceiving(t, handler, purchaseInput, "browser-native-"+action)
			server := httptest.NewServer(handler)
			t.Cleanup(server.Close)
			_, run := newPurchaseDraftBrowser(t)
			run(chromedp.Navigate(server.URL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", "demo-approver"),
				chromedp.Click("button[type=submit]"), chromedp.WaitVisible("#expense-results"))
			run(emulation.SetScriptExecutionDisabled(true), chromedp.Navigate(server.URL+"/purchases/"+id+"/"+action), chromedp.WaitVisible("#purchase-"+action+"-form"))
			var key string
			run(chromedp.Value(`input[name="idempotency_key"]`, &key))
			if key == "" {
				t.Fatalf("native %s confirmation has no idempotency key", action)
			}
			run(chromedp.SetValue("#reason", "Native "+action+" reason"), chromedp.Click("#confirm-"+action+"-purchase"),
				chromedp.WaitVisible("#purchase-detail .status-"+map[string]string{"close": "closed", "void": "void"}[action]))
			var audit string
			run(chromedp.Text("#purchase-audit-history", &audit))
			if strings.Count(audit, "purchase."+action) != 1 || !strings.Contains(audit, "Native "+action+" reason") {
				t.Fatalf("native browser %s audit incomplete or duplicated: %s", action, audit)
			}
		})
	}
}

func assertPurchaseTransitionLiveRegionAX(t *testing.T, run purchaseDraftBrowserRun, action string) {
	t.Helper()
	run(chromedp.ActionFunc(func(ctx context.Context) error {
		object, exception, err := runtime.Evaluate(fmt.Sprintf(`document.querySelector('#purchase-%s-pending')`, action)).Do(ctx)
		if err != nil {
			return err
		}
		if exception != nil {
			return fmt.Errorf("purchase %s live region evaluation failed: %v", action, exception)
		}
		if object == nil || object.ObjectID == "" {
			return fmt.Errorf("purchase %s live region DOM node was not found", action)
		}
		nodes, err := accessibility.GetPartialAXTree().WithObjectID(object.ObjectID).WithFetchRelatives(false).Do(ctx)
		if err != nil {
			return err
		}
		if len(nodes) != 1 || nodes[0].Ignored || nodes[0].Role == nil || nodes[0].Role.Value.String() != `"status"` {
			return fmt.Errorf("purchase %s live region is not an exposed status: %+v", action, nodes)
		}
		live := ""
		for _, property := range nodes[0].Properties {
			if property.Name == accessibility.PropertyNameLive && property.Value != nil {
				live = property.Value.Value.String()
			}
		}
		if live != `"polite"` {
			return fmt.Errorf("purchase %s live region live property = %s, want polite", action, live)
		}
		return nil
	}))
}
