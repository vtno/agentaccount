package httpapi_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

func TestRealBrowserEditorMasterDataSelectionAndManualFallback(t *testing.T) {
	handler := testServer(t)
	createEditorCategory(t, handler, "Browser Travel", "BROWSER-TRAVEL", true)
	createEditorProject(t, handler, "Browser Launch", "BROWSER-LAUNCH", true)
	contactID := createEditorSupplier(t, handler)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	browser, run := newPurchaseDraftBrowser(t)
	loginPurchaseDraftBrowser(t, server.URL, browser, run)

	run(chromedp.Navigate(server.URL+"/expenses/new"), chromedp.WaitVisible("#expense-editor"))
	setPurchaseDraftBrowserValues(run, [2]string{"#contact_id", contactID})
	run(chromedp.Click("#select-supplier"), chromedp.Poll(fmt.Sprintf(`document.querySelector('#supplier_id').value === %q`, contactID), nil, chromedp.WithPollingTimeout(0)))
	assertPurchaseDraftBrowserValue(t, run, "#supplier_name", "Persisted Supplier Co.")
	assertPurchaseDraftBrowserValue(t, run, "#supplier_tax_id", "0105557777777")
	setPurchaseDraftBrowserValues(run,
		[2]string{"#supplier_id", "manual-browser-supplier"},
		[2]string{"#supplier_name", "Manual Browser Supplier"},
		[2]string{"#document_date", "2026-11-14"},
		[2]string{"#supplier_document_number", "BROWSER-MASTER-001"},
		[2]string{"#project", "Browser Launch"},
		[2]string{"#line_0_description", "Browser train ticket"},
		[2]string{"#line_0_category", "BROWSER-TRAVEL|Browser Travel"},
		[2]string{"#line_0_quantity", "1"},
		[2]string{"#line_0_unit", "trip"},
		[2]string{"#line_0_unit_price", "125.00"},
		[2]string{"#line_0_discount", "0"},
		[2]string{"#line_0_vat_treatment", "none"},
		[2]string{"#line_0_vat_rate", "0"},
		[2]string{"#withholding_rate", "0"},
	)
	run(chromedp.Click("#save-expense"), chromedp.WaitVisible("#expense-detail"))
	var expenseURL string
	run(chromedp.Location(&expenseURL))
	expenseID := expenseURL[strings.LastIndex(expenseURL, "/")+1:]
	_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/expenses/"+expenseID, "preparer-token", "", "")
	expense := expenseFrom(t, body)
	if expense["project"] != "Browser Launch" || expense["supplier"].(map[string]any)["legal_name"] != "Manual Browser Supplier" ||
		expense["lines"].([]any)[0].(map[string]any)["category_name"] != "Browser Travel" {
		t.Fatalf("browser persisted expense choices = %+v", expense)
	}

	run(chromedp.Navigate(server.URL+"/purchases/new"), chromedp.WaitVisible("#purchase-editor"))
	setPurchaseDraftBrowserValues(run, [2]string{"#contact_id", contactID})
	run(chromedp.Click("#select-supplier"), chromedp.Poll(fmt.Sprintf(`document.querySelector('#supplier_id').value === %q`, contactID), nil, chromedp.WithPollingTimeout(0)))
	assertPurchaseDraftBrowserValue(t, run, "#supplier_name", "Persisted Supplier Co.")
	setPurchaseDraftBrowserValues(run,
		[2]string{"#buyer", "Browser Purchasing"},
		[2]string{"#document_date", "2026-11-14"},
		[2]string{"#project", "Browser Launch"},
		[2]string{"#reference", "BROWSER-MASTER-PO"},
		[2]string{"#line_0_description", "Browser service"},
		[2]string{"#line_0_category", "BROWSER-TRAVEL|Browser Travel"},
		[2]string{"#line_0_quantity", "1"},
		[2]string{"#line_0_unit", "trip"},
		[2]string{"#line_0_unit_price", "125.00"},
		[2]string{"#line_0_discount", "0"},
		[2]string{"#line_0_vat_treatment", "none"},
		[2]string{"#line_0_vat_rate", "0"},
		[2]string{"#withholding_rate", "0"},
	)
	run(chromedp.Click("#save-purchase"), chromedp.WaitVisible("#purchase-detail"))
	var purchaseURL string
	run(chromedp.Location(&purchaseURL))
	purchaseID := purchaseURL[strings.LastIndex(purchaseURL, "/")+1:]
	_, body = apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+purchaseID, "preparer-token", "", "")
	purchase := purchaseFrom(t, body)
	if purchase["project"] != "Browser Launch" || purchase["supplier"].(map[string]any)["legal_name"] != "Persisted Supplier Co." ||
		purchase["lines"].([]any)[0].(map[string]any)["category_code"] != "BROWSER-TRAVEL" {
		t.Fatalf("browser persisted purchase choices = %+v", purchase)
	}
}
