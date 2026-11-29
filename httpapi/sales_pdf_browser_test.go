package httpapi_test

import (
	"net/http/httptest"
	"testing"

	"github.com/chromedp/chromedp"
)

func TestRealBrowserSalesPDFDraftAndIssuedControls(t *testing.T) {
	handler := testServer(t)
	draft := createSalesActionFixture(t, handler, "browser-sales-pdf-draft", "invoice")
	issued := issueSalesActionFixture(t, handler, "browser-sales-pdf-issued", "invoice")
	issuedID := issued["id"].(string)

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	browser, run := newPurchaseDraftBrowser(t)
	loginPurchaseDraftBrowser(t, server.URL, browser, run)
	draftID := draft["id"].(string)
	run(chromedp.Navigate(server.URL+"/sales/"+draftID+"/edit"), chromedp.WaitVisible("#editor-sales-pdf-preview"))
	var preview struct {
		Href   string `json:"href"`
		Target string `json:"target"`
		Rel    string `json:"rel"`
	}
	run(chromedp.Evaluate(`(() => { const a = document.querySelector('#editor-sales-pdf-preview'); return {href: a.getAttribute('href'), target: a.target, rel: a.rel}; })()`, &preview))
	if preview.Href != "/sales/"+draftID+"/pdf" || preview.Target != "_blank" || preview.Rel != "noopener" {
		t.Fatalf("draft preview control = %+v", preview)
	}
	run(chromedp.Navigate(server.URL+"/sales/new"), chromedp.WaitVisible("#sales-editor"))
	var unsaved int
	run(chromedp.Evaluate(`document.querySelectorAll('#editor-sales-pdf-preview').length`, &unsaved))
	if unsaved != 0 {
		t.Fatal("unsaved editor has a PDF control")
	}

	run(chromedp.Navigate(server.URL+"/sales/"+issuedID), chromedp.WaitVisible("#sales-pdf-original"), chromedp.WaitVisible("#sales-pdf-copy"))
	var controls []struct {
		ID   string `json:"id"`
		Href string `json:"href"`
	}
	run(chromedp.Evaluate(`Array.from(document.querySelectorAll('#sales-pdf-original, #sales-pdf-copy')).map(a => ({id: a.id, href: a.getAttribute('href')}))`, &controls))
	if len(controls) != 2 || controls[0].ID != "sales-pdf-original" || controls[0].Href != "/sales/"+issuedID+"/pdf" || controls[1].ID != "sales-pdf-copy" || controls[1].Href != "/sales/"+issuedID+"/pdf?copy=true" {
		t.Fatalf("issued PDF controls = %+v", controls)
	}
}
