package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/chromedp/chromedp"
)

func TestRealBrowserPurchasePDFDraftPreviewAndIssuedDownloadControls(t *testing.T) {
	handler := testServer(t)
	draft := createPurchaseForWeb(t, handler, purchaseInput, "browser-pdf-draft")
	issued := createPurchaseForWeb(t, handler, purchaseInput, "browser-pdf-issued")
	issuedID := issued["id"].(string)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+issuedID+"/issue", "preparer-token", "browser-pdf-issue", `{"expected_version":1,"number":"PO-BROWSER-PDF-001"}`)
	if response.Code != http.StatusOK || purchaseFrom(t, body)["status"] != "issued" {
		t.Fatalf("issue PDF browser fixture = %d %s", response.Code, response.Body.String())
	}

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	browser, run := newPurchaseDraftBrowser(t)
	loginPurchaseDraftBrowser(t, server.URL, browser, run)
	run(chromedp.Navigate(server.URL+"/purchases/"+draft["id"].(string)+"/edit"), chromedp.WaitVisible("#preview-purchase-pdf"))
	var preview struct {
		Href   string `json:"href"`
		Target string `json:"target"`
		Rel    string `json:"rel"`
		Text   string `json:"text"`
	}
	run(chromedp.Evaluate(`(() => { const a = document.querySelector('#preview-purchase-pdf'); return {href: a.getAttribute('href'), target: a.target, rel: a.rel, text: a.textContent}; })()`, &preview))
	if preview.Href != "/purchases/"+draft["id"].(string)+"/pdf" || preview.Target != "_blank" || preview.Rel != "noopener noreferrer" || preview.Text != "Preview draft PDF" {
		t.Fatalf("draft PDF preview control = %+v", preview)
	}
	run(chromedp.Navigate(server.URL+"/purchases/new"), chromedp.WaitVisible("#purchase-editor"))
	var unsavedPreview int
	run(chromedp.Evaluate(`document.querySelectorAll('#preview-purchase-pdf').length`, &unsavedPreview))
	if unsavedPreview != 0 {
		t.Fatal("unsaved browser editor has a PDF preview control")
	}

	run(chromedp.Navigate(server.URL+"/purchases/"+issuedID), chromedp.WaitVisible("#download-purchase-pdf"))
	var download struct {
		Href   string `json:"href"`
		Target string `json:"target"`
		Rel    string `json:"rel"`
		Text   string `json:"text"`
	}
	run(chromedp.Evaluate(`(() => { const a = document.querySelector('#download-purchase-pdf'); return {href: a.getAttribute('href'), target: a.target, rel: a.rel, text: a.textContent}; })()`, &download))
	if download.Href != "/purchases/"+issuedID+"/pdf" || download.Target != "_blank" || download.Rel != "noopener noreferrer" || download.Text != "Download PDF" {
		t.Fatalf("issued PDF download control = %+v", download)
	}
}
