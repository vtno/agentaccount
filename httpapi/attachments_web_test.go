package httpapi_test

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agentaccount/document"
)

func webMultipartRequest(t *testing.T, handler http.Handler, path string, cookie *http.Cookie, csrf, filename string, content []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("csrf", csrf); err != nil {
		t.Fatal(err)
	}
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, path, &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	if cookie != nil {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestWebExpenseEvidenceUploadListContentAndCSRF(t *testing.T) {
	handler := testServer(t)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "web-attachment-expense", expenseInput)
	if response.Code != http.StatusCreated {
		t.Fatalf("create expense = %d %s", response.Code, response.Body.String())
	}
	expenseID := expenseFrom(t, body)["id"].(string)
	cookie := loginWeb(t, handler, "demo-preparer")
	page := webRequest(t, handler, http.MethodGet, "/expenses/"+expenseID, cookie, nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `id="evidence-upload-form"`) ||
		!strings.Contains(page.Body.String(), `enctype="multipart/form-data"`) || !strings.Contains(page.Body.String(), `id="no-evidence"`) {
		t.Fatalf("draft evidence controls = %d %s", page.Code, page.Body.String())
	}
	csrf := extractCSRF(t, page.Body.String())
	picture := attachmentPNG(t)
	uploadPath := "/expenses/" + expenseID + "/attachments"
	response = webMultipartRequest(t, handler, uploadPath, cookie, "wrong", "denied.png", picture)
	if response.Code != http.StatusForbidden {
		t.Fatalf("invalid CSRF upload = %d %s", response.Code, response.Body.String())
	}
	response = webMultipartRequest(t, handler, uploadPath, cookie, csrf, "browser.png", picture)
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/expenses/"+expenseID+"?uploaded=1" {
		t.Fatalf("browser upload = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/expenses/"+expenseID+"/attachments", "preparer-token", "", "")
	if body["count"] != float64(1) {
		t.Fatalf("upload after rejected CSRF = %d %s", response.Code, response.Body.String())
	}
	record := body["attachments"].([]any)[0].(map[string]any)
	id := record["id"].(string)
	page = webRequest(t, handler, http.MethodGet, "/expenses/"+expenseID, cookie, nil)
	if !strings.Contains(page.Body.String(), "browser.png") || !strings.Contains(page.Body.String(), `data-attachment-id="`+id+`"`) ||
		!strings.Contains(page.Body.String(), "Attachment: "+id+" · image/png") {
		t.Fatalf("evidence detail = %s", page.Body.String())
	}
	content := webRequest(t, handler, http.MethodGet, "/attachments/"+id, cookie, nil)
	if content.Code != http.StatusOK || !bytes.Equal(content.Body.Bytes(), picture) || !strings.HasPrefix(content.Header().Get("Content-Disposition"), "inline;") {
		t.Fatalf("browser content = %d, %d bytes, %+v", content.Code, content.Body.Len(), content.Header())
	}
	content = webRequest(t, handler, http.MethodGet, "/attachments/"+id+"?download=true", cookie, nil)
	if !strings.HasPrefix(content.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("browser download disposition = %q", content.Header().Get("Content-Disposition"))
	}
	other := loginWeb(t, handler, "other-token")
	if response := webRequest(t, handler, http.MethodGet, "/attachments/"+id, other, nil); response.Code != http.StatusNotFound ||
		!strings.HasPrefix(response.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("cross-company browser content = %d %q %s", response.Code, response.Header().Get("Content-Type"), response.Body.String())
	}
	if response := webRequest(t, handler, http.MethodGet, "/attachments/"+id, nil, nil); response.Code != http.StatusSeeOther {
		t.Fatalf("anonymous browser content = %d", response.Code)
	}

	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/"+expenseID+"/submit", "preparer-token", "web-attachment-submit", `{"expected_version":1}`)
	if response.Code != http.StatusOK {
		t.Fatalf("submit expense = %d %s", response.Code, response.Body.String())
	}
	page = webRequest(t, handler, http.MethodGet, "/expenses/"+expenseID, cookie, nil)
	if strings.Contains(page.Body.String(), `id="evidence-upload-form"`) || !strings.Contains(page.Body.String(), "browser.png") {
		t.Fatalf("submitted evidence controls = %s", page.Body.String())
	}
}

func TestWebPaymentEvidenceBothDirectionsAndRoles(t *testing.T) {
	handler := testServer(t)
	expenseID := approvedExpenseForPayment(t, handler, paymentFixture(expenseInput, "WEB-ATTACH-PAY-001"))
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/payments", "approver-token", "web-attachment-outgoing", cashPaymentFixture(expenseID, "100.00", "0.00", "WEB-ATTACH-PAY-001"))
	if response.Code != http.StatusCreated {
		t.Fatalf("record outgoing = %d %s", response.Code, response.Body.String())
	}
	outgoingID := paymentFrom(t, body)["id"].(string)
	invoice := issueSalesActionFixture(t, handler, "web-attachment-incoming", "invoice")
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming", "approver-token", "web-attachment-incoming-record", incomingPaymentFixture(invoice["id"].(string), "100.00", "0.00"))
	if response.Code != http.StatusCreated {
		t.Fatalf("record incoming = %d %s", response.Code, response.Body.String())
	}
	incomingID := paymentFrom(t, body)["id"].(string)
	approver := loginWeb(t, handler, "demo-approver")
	preparer := loginWeb(t, handler, "demo-preparer")
	picture := attachmentPNG(t)
	for _, test := range []struct {
		name       string
		id         string
		detailPath string
	}{
		{name: "outgoing", id: outgoingID, detailPath: "/payments/" + outgoingID},
		{name: "incoming", id: incomingID, detailPath: "/payments/incoming/" + incomingID},
	} {
		t.Run(test.name, func(t *testing.T) {
			page := webRequest(t, handler, http.MethodGet, test.detailPath, approver, nil)
			if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `action="`+test.detailPath+`/attachments"`) {
				t.Fatalf("payment evidence form = %d %s", page.Code, page.Body.String())
			}
			readOnly := webRequest(t, handler, http.MethodGet, test.detailPath, preparer, nil)
			if strings.Contains(readOnly.Body.String(), `id="evidence-upload-form"`) || !strings.Contains(readOnly.Body.String(), `id="evidence"`) {
				t.Fatalf("preparer payment controls = %s", readOnly.Body.String())
			}
			response := webMultipartRequest(t, handler, test.detailPath+"/attachments", approver, extractCSRF(t, page.Body.String()), test.name+".png", picture)
			if response.Code != http.StatusSeeOther || response.Header().Get("Location") != test.detailPath+"?uploaded=1" {
				t.Fatalf("payment upload = %d %s", response.Code, response.Body.String())
			}
			page = webRequest(t, handler, http.MethodGet, test.detailPath, preparer, nil)
			if !strings.Contains(page.Body.String(), test.name+".png") {
				t.Fatalf("payment evidence not visible to reader = %s", page.Body.String())
			}
		})
	}
}

func TestWebCompanyAssetsOwnerControlsAndContent(t *testing.T) {
	handler := testServer(t)
	owner := loginWeb(t, handler, "demo-owner")
	preparer := loginWeb(t, handler, "demo-preparer")
	page := webRequest(t, handler, http.MethodGet, "/settings/company", owner, nil)
	for _, kind := range []string{"logo", "signature", "stamp"} {
		if !strings.Contains(page.Body.String(), `id="company-`+kind+`-upload-form"`) {
			t.Fatalf("owner %s form missing: %s", kind, page.Body.String())
		}
	}
	readOnly := webRequest(t, handler, http.MethodGet, "/settings/company", preparer, nil)
	if strings.Contains(readOnly.Body.String(), `-upload-form`) || !strings.Contains(readOnly.Body.String(), "Only an owner can replace company assets") {
		t.Fatalf("preparer asset controls = %s", readOnly.Body.String())
	}
	picture := attachmentPNG(t)
	response := webMultipartRequest(t, handler, "/settings/company/assets/logo", preparer, extractCSRF(t, readOnly.Body.String()), "denied.png", picture)
	if response.Code != http.StatusForbidden {
		t.Fatalf("preparer asset upload = %d %s", response.Code, response.Body.String())
	}
	response = webMultipartRequest(t, handler, "/settings/company/assets/logo", owner, extractCSRF(t, page.Body.String()), "logo.png", picture)
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/settings/company?asset=logo" {
		t.Fatalf("owner asset upload = %d %s", response.Code, response.Body.String())
	}
	page = webRequest(t, handler, http.MethodGet, response.Header().Get("Location"), owner, nil)
	if !strings.Contains(page.Body.String(), "Company logo updated.") || !strings.Contains(page.Body.String(), `data-asset-kind="logo"`) || !strings.Contains(page.Body.String(), "logo.png") {
		t.Fatalf("updated company assets = %s", page.Body.String())
	}
	response, body := apiRequest(t, handler, http.MethodGet, "/api/v1/settings/company", "owner-token", "", "")
	id := body["company"].(map[string]any)["logo_asset_id"].(string)
	content := webRequest(t, handler, http.MethodGet, "/attachments/"+id, preparer, nil)
	if content.Code != http.StatusOK || !bytes.Equal(content.Body.Bytes(), picture) {
		t.Fatalf("company asset content = %d, %d bytes", content.Code, content.Body.Len())
	}
	oversized := make([]byte, document.AssetMaxBytes+(128<<10))
	copy(oversized, picture)
	oversizeResp := webMultipartRequest(t, handler, "/settings/company/assets/logo", owner, extractCSRF(t, page.Body.String()), "oversized.png", oversized)
	if oversizeResp.Code != http.StatusRequestEntityTooLarge || !strings.HasPrefix(oversizeResp.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("oversized browser asset = %d %q %s", oversizeResp.Code, oversizeResp.Header().Get("Content-Type"), oversizeResp.Body.String())
	}
	nonUploadResp := webMultipartRequest(t, handler, "/settings/company", owner, extractCSRF(t, page.Body.String()), "wrong-route.png", picture)
	if nonUploadResp.Code != http.StatusBadRequest || !strings.HasPrefix(nonUploadResp.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("non-upload multipart = %d %q %s", nonUploadResp.Code, nonUploadResp.Header().Get("Content-Type"), nonUploadResp.Body.String())
	}
}
