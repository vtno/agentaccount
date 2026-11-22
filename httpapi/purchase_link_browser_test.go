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

	"github.com/chromedp/chromedp"
)

func TestRealBrowserPurchaseLinkRelationshipsAndReporting(t *testing.T) {
	browserPath, err := exec.LookPath("chromium")
	if err != nil {
		t.Skip("real-browser E2E unavailable: chromium executable was not found")
	}
	handler, purchases := testServerWithPurchases(t)
	createEditorCategory(t, handler, "Software", "SOFTWARE", true)
	orderID := issuePurchaseForExpenseWeb(t, handler, purchases, "browser-link", "PO-BROWSER-LINK")
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	options := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(browserPath), chromedp.Flag("headless", true), chromedp.Flag("no-sandbox", true),
		chromedp.Flag("disable-gpu", true), chromedp.Flag("disable-dev-shm-usage", true), chromedp.Flag("no-first-run", true),
	)
	allocator, cancelAllocator := chromedp.NewExecAllocator(context.Background(), options...)
	defer cancelAllocator()
	bounded, cancelBounded := context.WithTimeout(allocator, 120*time.Second)
	defer cancelBounded()
	browser, cancelBrowser := chromedp.NewContext(bounded, chromedp.WithErrorf(t.Logf))
	defer cancelBrowser()
	if err := chromedp.Run(browser); err != nil {
		t.Fatal(err)
	}
	step := 0
	run := func(actions ...chromedp.Action) {
		t.Helper()
		step++
		stepContext, cancel := context.WithTimeout(browser, 10*time.Second)
		defer cancel()
		if err := chromedp.Run(stepContext, actions...); err != nil {
			var location, html string
			_ = chromedp.Run(browser, chromedp.Location(&location), chromedp.OuterHTML("html", &html))
			t.Fatalf("browser step %d at %s: %v\n%s", step, location, err, html)
		}
	}
	click := func(selector string) {
		t.Helper()
		run(chromedp.Evaluate(fmt.Sprintf(`document.querySelector(%q).click()`, selector), nil))
	}
	login := func(identity string) {
		t.Helper()
		run(chromedp.Navigate(server.URL+"/login"), chromedp.WaitVisible("#identity"), chromedp.SetValue("#identity", identity))
		click("button[type=submit]")
		run(chromedp.WaitVisible("#expense-results"))
	}

	login("demo-preparer")
	run(chromedp.Navigate(server.URL+"/expenses/new"), chromedp.WaitVisible("#purchase_order_id"))
	run(chromedp.Evaluate(`
		document.querySelector('#purchase_order_id').value = `+fmt.Sprintf("%q", orderID)+`;
		for (const id of ['supplier_id', 'supplier_name', 'supplier_tax_id', 'supplier_branch', 'supplier_address']) document.querySelector('#' + id).value = '';
		document.querySelector('#document_date').value = '2026-11-14';
		document.querySelector('#supplier_document_number').value = 'BROWSER-LINK-001';
		document.querySelector('#line_0_description').value = 'Browser linked service';
		document.querySelector('#line_0_category').value = 'SOFTWARE|Software';
		document.querySelector('#line_0_quantity').value = '1';
		document.querySelector('#line_0_unit_price').value = '100.00';
		document.querySelector('#withholding_rate').value = '0';
	`, nil))
	click("#preview-totals")
	run(chromedp.WaitVisible("#preview-gross"), chromedp.Value("#purchase_order_id", new(string)))
	click("#save-expense")
	run(chromedp.WaitVisible("#expense-detail .status-draft"), chromedp.WaitVisible("#linked-purchase-order"))
	var expenseURL, expenseText string
	run(chromedp.Location(&expenseURL), chromedp.Text("#expense-detail", &expenseText))
	if !strings.Contains(expenseText, "บริษัท จำลอง จำกัด") || !strings.Contains(expenseText, orderID) {
		t.Fatalf("linked draft did not copy supplier and relationship: %s", expenseText)
	}
	click("#linked-purchase-order")
	run(chromedp.WaitVisible("#purchase-supplier-bills"))
	var purchaseText string
	run(chromedp.Text("#purchase-supplier-bills", &purchaseText))
	if !strings.Contains(purchaseText, "BROWSER-LINK-001") || !strings.Contains(purchaseText, "draft") || !strings.Contains(purchaseText, "107.00") {
		t.Fatalf("PO relationship before approval = %s", purchaseText)
	}

	run(chromedp.Navigate(expenseURL), chromedp.WaitVisible("#submit-expense"))
	click("#submit-expense")
	run(chromedp.WaitVisible("#expense-detail .status-submitted"))
	click(".nav-footer button[type=submit]")
	run(chromedp.WaitVisible("#identity"))
	login("demo-approver")
	run(chromedp.Navigate(expenseURL), chromedp.WaitVisible("#approve-expense"))
	click("#approve-expense")
	run(chromedp.WaitVisible("#expense-detail .status-approved"), chromedp.WaitVisible("#linked-purchase-order"))
	click("#linked-purchase-order")
	run(chromedp.WaitVisible("#purchase-supplier-bills .status-approved"))
	run(chromedp.Text("#purchase-supplier-bills", &purchaseText))
	if !strings.Contains(purchaseText, "Only approved bills enter approved-expense reporting") {
		t.Fatalf("PO reporting context missing: %s", purchaseText)
	}
	run(chromedp.Navigate(server.URL+"/expenses?status=approved"), chromedp.WaitVisible("#expense-results tbody tr"))
	var approvedRows, approvedGross int
	run(chromedp.Evaluate(`document.querySelectorAll('#expense-results tbody tr').length`, &approvedRows),
		chromedp.Evaluate(`Array.from(document.querySelectorAll('#expense-results tbody tr')).filter(row => row.textContent.includes('107.00')).length`, &approvedGross))
	if approvedRows != 1 || approvedGross != 1 {
		t.Fatalf("approved browser report rows/gross = %d/%d, want exactly one", approvedRows, approvedGross)
	}
	response, body := apiRequest(t, handler, http.MethodGet, "/api/v1/reports/approved-expenses", "approver-token", "", "")
	if response.Code != http.StatusOK || body["report"].(map[string]any)["count"] != float64(1) || body["report"].(map[string]any)["totals"].(map[string]any)["gross"] != "107.00" {
		t.Fatalf("linked approved report = %d %+v", response.Code, body)
	}
}
