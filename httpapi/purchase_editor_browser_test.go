package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"
)

type purchaseDraftBrowserRun func(...chromedp.Action)

func TestRealBrowserPurchaseDraftEditorWorkflow(t *testing.T) {
	server := newPurchaseDraftBrowserServer(t, true)
	browser, run := newPurchaseDraftBrowser(t)
	loginPurchaseDraftBrowser(t, server.URL, browser, run)
	run(chromedp.Navigate(server.URL+"/purchases/new"), chromedp.WaitVisible("#purchase-editor"))
	waitPurchaseDraftHTMX(run)
	setPurchaseDraftBrowserValues(run,
		[2]string{"#supplier_id", "sup-browser-editor"},
		[2]string{"#supplier_name", "บริษัท เบราว์เซอร์ จำกัด / Browser Supplier"},
		[2]string{"#buyer", "ฝ่ายจัดซื้อ"},
		[2]string{"#document_date", "2026-11-14"},
		[2]string{"#due_date", "2026-11-20"},
		[2]string{"#credit_days", "6"},
		[2]string{"#warehouse", "Bangkok"},
		[2]string{"#project", "Browser"},
		[2]string{"#reference", "BROWSER-DRAFT"},
		[2]string{"#withholding_rate", "3"},
		[2]string{"#remarks", "Draft supplier remarks"},
		[2]string{"#internal_notes", "Unsaved internal note"},
		[2]string{"#line_0_description", "เวิร์กช็อปวางแผน"},
		[2]string{"#line_0_category", "SERVICES|Services"},
		[2]string{"#line_0_quantity", "2"},
		[2]string{"#line_0_unit", "day"},
		[2]string{"#line_0_unit_price", "500.00"},
		[2]string{"#line_0_discount", "0.00"},
		[2]string{"#line_0_vat_treatment", "excluded"},
		[2]string{"#line_0_vat_rate", "7"},
	)
	run(chromedp.Click("#add-purchase-line"), chromedp.WaitVisible("#line_1_description"))
	setPurchaseDraftBrowserValues(run, [2]string{"#line_1_description", "คู่มือพิมพ์"}, [2]string{"#line_1_category", "SUPPLIES|Supplies"},
		[2]string{"#line_1_quantity", "1"}, [2]string{"#line_1_unit", "book"}, [2]string{"#line_1_unit_price", "100.00"},
		[2]string{"#line_1_discount", "10.00"}, [2]string{"#line_1_vat_treatment", "none"}, [2]string{"#line_1_vat_rate", "0"})
	run(chromedp.Click("#preview-purchase-totals"))
	waitPurchaseDraftBrowserTotals(run, "1160.00", "32.70", "1127.30")
	assertPurchaseDraftBrowserValue(t, run, "#reference", "BROWSER-DRAFT")
	assertPurchaseDraftBrowserValue(t, run, "#internal_notes", "Unsaved internal note")
	assertPurchaseDraftBrowserValue(t, run, "#line_0_description", "เวิร์กช็อปวางแผน")
	assertPurchaseDraftBrowserValue(t, run, "#line_1_description", "คู่มือพิมพ์")

	run(chromedp.Click(`button[aria-label="Remove line 1"]`), chromedp.WaitNotPresent("#line_1_description"))
	waitPurchaseDraftBrowserTotals(run, "90.00", "2.70", "87.30")
	assertPurchaseDraftBrowserTotals(t, run, "100.00", "0.00", "90.00", "87.30")
	assertPurchaseDraftBrowserValue(t, run, "#reference", "BROWSER-DRAFT")
	assertPurchaseDraftBrowserValue(t, run, `input[name="line_0_number"]`, "2")
	assertPurchaseDraftBrowserValue(t, run, "#line_0_description", "คู่มือพิมพ์")
	setPurchaseDraftBrowserValues(run, [2]string{"#line_0_quantity", "2"})
	run(chromedp.Click("#add-purchase-line"), chromedp.WaitVisible("#line_1_description"))
	waitPurchaseDraftBrowserTotals(run, "190.00", "5.70", "184.30")
	assertPurchaseDraftBrowserTotals(t, run, "200.00", "0.00", "190.00", "184.30")
	assertPurchaseDraftBrowserValue(t, run, `input[name="line_0_number"]`, "2")
	assertPurchaseDraftBrowserValue(t, run, `input[name="line_1_number"]`, "3")
	assertPurchaseDraftBrowserValue(t, run, "#line_0_quantity", "2")
	assertPurchaseDraftBrowserValue(t, run, "#line_0_description", "คู่มือพิมพ์")
	setPurchaseDraftBrowserValues(run, [2]string{"#line_0_quantity", "1"}, [2]string{"#line_1_description", "เวิร์กช็อปวางแผน"},
		[2]string{"#line_1_category", "SERVICES|Services"}, [2]string{"#line_1_quantity", "2"}, [2]string{"#line_1_unit", "day"},
		[2]string{"#line_1_unit_price", "500.00"}, [2]string{"#line_1_discount", "0.00"}, [2]string{"#line_1_vat_treatment", "excluded"},
		[2]string{"#line_1_vat_rate", "7"})
	run(chromedp.Click("#save-purchase"), chromedp.WaitVisible("#purchase-detail"))
	var location string
	run(chromedp.Location(&location))
	if !strings.HasPrefix(location, server.URL+"/purchases/") || strings.HasSuffix(location, "/edit") {
		t.Fatalf("created purchase location = %q", location)
	}
	assertPurchaseDraftBrowserText(t, run, "#purchase-detail .status-draft", "draft")
	assertPurchaseDraftBrowserText(t, run, "#purchase-detail .totals .total-row.grand strong", "1160.00")
	var lines int
	run(chromedp.Evaluate(`document.querySelectorAll('#purchase-detail tbody tr[data-line-number]').length`, &lines))
	if lines != 2 {
		t.Fatalf("created browser purchase lines = %d, want 2", lines)
	}

	run(chromedp.Click("#edit-purchase"), chromedp.WaitVisible("#purchase-editor"))
	waitPurchaseDraftHTMX(run)
	assertPurchaseDraftBrowserValue(t, run, `input[name="line_0_number"]`, "2")
	assertPurchaseDraftBrowserValue(t, run, `input[name="line_1_number"]`, "3")
	assertPurchaseDraftBrowserValue(t, run, "#line_0_description", "คู่มือพิมพ์")
	assertPurchaseDraftBrowserValue(t, run, "#line_1_description", "เวิร์กช็อปวางแผน")
	setPurchaseDraftBrowserValues(run, [2]string{"#reference", "BROWSER-UPDATED"}, [2]string{"#line_1_quantity", "1.5"})
	run(chromedp.Click("#preview-purchase-totals"))
	waitPurchaseDraftBrowserTotals(run, "892.50", "25.20", "867.30")
	assertPurchaseDraftBrowserValue(t, run, "#reference", "BROWSER-UPDATED")
	assertPurchaseDraftBrowserValue(t, run, "#line_1_quantity", "1.5")
	run(chromedp.Click("#save-purchase"), chromedp.WaitVisible("#purchase-detail"))
	assertPurchaseDraftBrowserText(t, run, "#purchase-detail .totals .total-row.grand strong", "892.50")
	var detailTotals, orderDetails string
	run(chromedp.Text("#purchase-detail .totals", &detailTotals), chromedp.Text("#purchase-order-details", &orderDetails))
	for _, expected := range []string{"25.20", "867.30"} {
		if !strings.Contains(detailTotals, expected) {
			t.Fatalf("updated browser purchase totals missing %q: %s", expected, detailTotals)
		}
	}
	if !strings.Contains(orderDetails, "BROWSER-UPDATED") {
		t.Fatalf("updated browser purchase reference not saved: %s", orderDetails)
	}

	run(chromedp.Click("#edit-purchase"), chromedp.WaitVisible("#purchase-editor"), chromedp.EmulateViewport(390, 844))
	var smallTargets, overflowing []string
	run(chromedp.Evaluate(`
		Array.from(document.querySelectorAll('#purchase-editor button, #purchase-editor input:not([type=hidden]), #purchase-editor select, #purchase-editor textarea, #purchase-editor a.button, .nav-links a, .nav-footer button'))
			.filter(element => element.getBoundingClientRect().width > 0 && element.getBoundingClientRect().height > 0)
			.filter(element => element.getBoundingClientRect().width < 44 || element.getBoundingClientRect().height < 44)
			.map(element => element.id || element.tagName)
	`, &smallTargets), chromedp.Evaluate(`
		Array.from(document.querySelectorAll('body *'))
			.filter(element => element.getBoundingClientRect().right > window.innerWidth + 1)
			.slice(0, 20)
			.map(element => element.tagName + '#' + element.id + ' right=' + element.getBoundingClientRect().right)
	`, &overflowing))
	var horizontalOverflow int
	run(chromedp.Evaluate(`document.documentElement.scrollWidth - window.innerWidth`, &horizontalOverflow))
	if horizontalOverflow > 0 || len(smallTargets) != 0 {
		t.Fatalf("mobile purchase editor: overflow=%d small targets=%v overflowing=%v", horizontalOverflow, smallTargets, overflowing)
	}
}

func TestRealBrowserPurchaseDraftEditorWithoutJavaScript(t *testing.T) {
	server := newPurchaseDraftBrowserServer(t, false)
	browser, run := newPurchaseDraftBrowser(t)
	loginPurchaseDraftBrowser(t, server.URL, browser, run)
	run(emulation.SetScriptExecutionDisabled(true), chromedp.Navigate(server.URL+"/purchases/new"), chromedp.WaitVisible("#purchase-editor"))
	setPurchaseDraftBrowserValues(run,
		[2]string{"#supplier_name", "Native Browser Supplier"},
		[2]string{"#document_date", "2026-11-14"},
		[2]string{"#reference", "NATIVE-DRAFT"},
		[2]string{"#internal_notes", "Native unsaved note"},
		[2]string{"#withholding_rate", "3"},
		[2]string{"#line_0_description", "Native workshop"},
		[2]string{"#line_0_category", "SERVICES|Services"},
		[2]string{"#line_0_quantity", "2"},
		[2]string{"#line_0_unit", "day"},
		[2]string{"#line_0_unit_price", "500.00"},
		[2]string{"#line_0_discount", "0.00"},
		[2]string{"#line_0_vat_treatment", "excluded"},
		[2]string{"#line_0_vat_rate", "7"},
	)
	var key string
	run(chromedp.Value(`input[name="idempotency_key"]`, &key))
	if key == "" {
		t.Fatal("native editor has no idempotency key")
	}
	run(chromedp.Click("#add-purchase-line"), chromedp.WaitVisible("#line_1_description"))
	assertPurchaseDraftBrowserValue(t, run, "#reference", "NATIVE-DRAFT")
	assertPurchaseDraftBrowserValue(t, run, "#line_0_description", "Native workshop")
	assertPurchaseDraftBrowserValue(t, run, `input[name="idempotency_key"]`, key)
	setPurchaseDraftBrowserValues(run, [2]string{"#line_1_description", "Native handbook"}, [2]string{"#line_1_category", "SUPPLIES|Supplies"},
		[2]string{"#line_1_quantity", "1"}, [2]string{"#line_1_unit", "book"}, [2]string{"#line_1_unit_price", "100.00"},
		[2]string{"#line_1_discount", "10.00"}, [2]string{"#line_1_vat_treatment", "none"}, [2]string{"#line_1_vat_rate", "0"})
	run(chromedp.Click("#preview-purchase-totals"))
	waitPurchaseDraftBrowserTotals(run, "1160.00", "32.70", "1127.30")
	assertPurchaseDraftBrowserValue(t, run, "#reference", "NATIVE-DRAFT")
	assertPurchaseDraftBrowserValue(t, run, "#internal_notes", "Native unsaved note")
	assertPurchaseDraftBrowserValue(t, run, "#line_1_description", "Native handbook")
	assertPurchaseDraftBrowserValue(t, run, `input[name="idempotency_key"]`, key)
	run(chromedp.Click("#save-purchase"), chromedp.WaitVisible("#purchase-detail"))
	assertPurchaseDraftBrowserText(t, run, "#purchase-detail .status-draft", "draft")
	assertPurchaseDraftBrowserText(t, run, "#purchase-detail .totals .total-row.grand strong", "1160.00")
	var detail string
	run(chromedp.Text("#purchase-detail", &detail))
	for _, expected := range []string{"NATIVE-DRAFT", "Native workshop", "Native handbook", "32.70", "1127.30"} {
		if !strings.Contains(detail, expected) {
			t.Fatalf("native browser purchase detail missing %q: %s", expected, detail)
		}
	}
}

func newPurchaseDraftBrowserServer(t *testing.T, wantHTMX bool) *httptest.Server {
	t.Helper()
	handler := testServer(t)
	createEditorCategory(t, handler, "Services", "SERVICES", true)
	createEditorCategory(t, handler, "Supplies", "SUPPLIES", true)
	createEditorProject(t, handler, "Browser", "BROWSER", true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && (r.URL.Path == "/purchases" || strings.HasPrefix(r.URL.Path, "/purchases/")) {
			if htmx := r.Header.Get("HX-Request") == "true"; htmx != wantHTMX {
				t.Errorf("purchase editor POST %s htmx = %t, want %t", r.URL.Path, htmx, wantHTMX)
			}
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server
}

func newPurchaseDraftBrowser(t *testing.T) (context.Context, purchaseDraftBrowserRun) {
	t.Helper()
	browserPath, err := exec.LookPath("chromium")
	if err != nil {
		t.Skip("real-browser E2E unavailable: chromium executable was not found")
	}
	options := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(browserPath), chromedp.Flag("headless", true), chromedp.Flag("no-sandbox", true),
		chromedp.Flag("disable-gpu", true), chromedp.Flag("disable-dev-shm-usage", true), chromedp.Flag("no-first-run", true),
	)
	allocator, cancelAllocator := chromedp.NewExecAllocator(context.Background(), options...)
	t.Cleanup(cancelAllocator)
	bounded, cancelBounded := context.WithTimeout(allocator, 120*time.Second)
	t.Cleanup(cancelBounded)
	browser, cancelBrowser := chromedp.NewContext(bounded, chromedp.WithErrorf(t.Logf))
	t.Cleanup(cancelBrowser)
	if err := chromedp.Run(browser); err != nil {
		t.Fatal(err)
	}
	step := 0
	run := func(actions ...chromedp.Action) {
		t.Helper()
		step++
		t.Logf("purchase draft browser step %d", step)
		stepContext, cancel := context.WithTimeout(browser, 15*time.Second)
		defer cancel()
		if err := chromedp.Run(stepContext, actions...); err != nil {
			var location, html string
			_ = chromedp.Run(browser, chromedp.Location(&location), chromedp.OuterHTML("html", &html))
			t.Fatalf("purchase draft browser step %d at %s: %v\n%s", step, location, err, html)
		}
	}
	return browser, run
}

func loginPurchaseDraftBrowser(t *testing.T, serverURL string, browser context.Context, run purchaseDraftBrowserRun) {
	t.Helper()
	run(chromedp.Navigate(serverURL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", "demo-preparer"),
		chromedp.Click("button[type=submit]"), chromedp.WaitVisible("#expense-results"))
	select {
	case <-browser.Done():
		t.Fatalf("browser ended after purchase editor login: %v", browser.Err())
	default:
	}
}

func waitPurchaseDraftHTMX(run purchaseDraftBrowserRun) {
	run(chromedp.Poll(`document.readyState === 'complete' && typeof htmx !== 'undefined' && ['#purchase-editor', '#add-purchase-line', '#preview-purchase-totals'].every(selector => !!document.querySelector(selector)['htmx-internal-data'])`, nil, chromedp.WithPollingTimeout(0)))
}

func waitPurchaseDraftBrowserTotals(run purchaseDraftBrowserRun, gross, withholding, net string) {
	run(chromedp.ActionFunc(func(ctx context.Context) error {
		var actualGross, actualWithholding, actualNet string
		var lastErr error
		read := func(selector string, target *string) bool {
			*target = ""
			if err := chromedp.Text(selector, target).Do(ctx); err != nil {
				lastErr = err
				return false
			}
			return true
		}
		for {
			if read("#purchase-preview-gross", &actualGross) && read("#purchase-preview-withholding", &actualWithholding) && read("#purchase-preview-net", &actualNet) &&
				actualGross == gross && actualWithholding == "−"+withholding && actualNet == net {
				return nil
			}
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("purchase totals = gross %q, withholding %q, net %q; last DOM query error %v: %w", actualGross, actualWithholding, actualNet, lastErr, err)
			}
		}
	}))
}

func setPurchaseDraftBrowserValues(run purchaseDraftBrowserRun, values ...[2]string) {
	actions := make([]chromedp.Action, 0, len(values))
	for _, value := range values {
		actions = append(actions, chromedp.SetValue(value[0], value[1]))
	}
	run(actions...)
}

func assertPurchaseDraftBrowserTotals(t *testing.T, run purchaseDraftBrowserRun, subtotal, vat, gross, net string) {
	t.Helper()
	assertPurchaseDraftBrowserText(t, run, "#purchase-preview-subtotal", subtotal)
	assertPurchaseDraftBrowserText(t, run, "#purchase-preview-vat", vat)
	assertPurchaseDraftBrowserText(t, run, "#purchase-preview-gross", gross)
	assertPurchaseDraftBrowserText(t, run, "#purchase-preview-net", net)
}

func assertPurchaseDraftBrowserValue(t *testing.T, run purchaseDraftBrowserRun, selector, expected string) {
	t.Helper()
	var actual string
	run(chromedp.Value(selector, &actual))
	if actual != expected {
		t.Fatalf("%s = %q, want %q", selector, actual, expected)
	}
}

func assertPurchaseDraftBrowserText(t *testing.T, run purchaseDraftBrowserRun, selector, expected string) {
	t.Helper()
	var actual string
	run(chromedp.Text(selector, &actual))
	if actual != expected {
		t.Fatalf("%s = %q, want %q", selector, actual, expected)
	}
}
