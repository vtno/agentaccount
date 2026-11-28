package httpapi_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agentaccount/document"
)

func attachmentPNG(t *testing.T) []byte {
	t.Helper()
	picture := image.NewRGBA(image.Rect(0, 0, 2, 1))
	picture.Set(0, 0, color.RGBA{R: 0x20, G: 0x40, B: 0x80, A: 0xff})
	picture.Set(1, 0, color.RGBA{R: 0xc0, G: 0x40, B: 0x20, A: 0xff})
	var content bytes.Buffer
	if err := png.Encode(&content, picture); err != nil {
		t.Fatal(err)
	}
	return content.Bytes()
}

func uploadAttachment(t *testing.T, handler http.Handler, path, token, filename string, content []byte) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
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
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("X-Agent-ID", "agent-attachment-test")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	var decoded map[string]any
	if response.Body.Len() > 0 {
		if err := json.Unmarshal(response.Body.Bytes(), &decoded); err != nil {
			t.Fatalf("invalid JSON response: %v\n%s", err, response.Body.String())
		}
	}
	return response, decoded
}

func attachmentFrom(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	record, ok := body["attachment"].(map[string]any)
	if !ok {
		t.Fatalf("missing attachment: %+v", body)
	}
	if _, exposed := record["storage_key"]; exposed {
		t.Fatalf("attachment exposes storage key: %+v", record)
	}
	return record
}

func TestHTTPExpenseAttachmentsLifecycleAuthorizationAndContent(t *testing.T) {
	handler := testServer(t)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "attachment-expense", expenseInput)
	if response.Code != http.StatusCreated {
		t.Fatalf("create expense = %d %s", response.Code, response.Body.String())
	}
	expenseID := expenseFrom(t, body)["id"].(string)
	path := "/api/v1/expenses/" + expenseID + "/attachments"
	picture := attachmentPNG(t)

	response, _ = uploadAttachment(t, handler, path, "approver-token", "denied.png", picture)
	if response.Code != http.StatusForbidden {
		t.Fatalf("approver upload = %d %s", response.Code, response.Body.String())
	}
	response, _ = uploadAttachment(t, handler, path, "other-token", "denied.png", picture)
	if response.Code != http.StatusNotFound {
		t.Fatalf("cross-company upload = %d %s", response.Code, response.Body.String())
	}
	response, _ = uploadAttachment(t, handler, path, "preparer-token", "vector.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("SVG upload = %d %s", response.Code, response.Body.String())
	}

	response, body = uploadAttachment(t, handler, path, "preparer-token", "../supplier.png", picture)
	if response.Code != http.StatusCreated {
		t.Fatalf("PNG upload = %d %s", response.Code, response.Body.String())
	}
	record := attachmentFrom(t, body)
	id := record["id"].(string)
	if record["owner_type"] != "expense" || record["owner_id"] != expenseID || record["purpose"] != "supplier_document" ||
		record["filename"] != "supplier.png" || record["media_type"] != "image/png" || record["byte_size"] != float64(len(picture)) ||
		record["sha256"] != fmt.Sprintf("%x", sha256.Sum256(picture)) || record["uploaded_by"] != "user-preparer" ||
		record["web_url"] != "/attachments/"+id || record["content_url"] != "/api/v1/attachments/"+id+"/content" {
		t.Fatalf("PNG metadata = %+v", record)
	}
	actions, ok := record["next_actions"].([]any)
	if !ok || len(actions) != 1 || actions[0].(map[string]any)["action"] != "download_attachment" {
		t.Fatalf("next_actions = %+v", record["next_actions"])
	}

	pdf := []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\ntrailer\n<< /Root 1 0 R >>\n%%EOF\n")
	response, body = uploadAttachment(t, handler, path, "preparer-token", "supplier.pdf", pdf)
	if response.Code != http.StatusCreated || attachmentFrom(t, body)["media_type"] != "application/pdf" {
		t.Fatalf("PDF upload = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, path, "approver-token", "", "")
	if response.Code != http.StatusOK || body["count"] != float64(2) || len(body["attachments"].([]any)) != 2 {
		t.Fatalf("attachment list = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/attachments/"+id, "preparer-token", "", "")
	if response.Code != http.StatusOK || attachmentFrom(t, body)["id"] != id {
		t.Fatalf("attachment metadata = %d %s", response.Code, response.Body.String())
	}

	request := httptest.NewRequest(http.MethodGet, "/api/v1/attachments/"+id+"/content", nil)
	request.Header.Set("Authorization", "Bearer approver-token")
	contentResponse := httptest.NewRecorder()
	handler.ServeHTTP(contentResponse, request)
	if contentResponse.Code != http.StatusOK || !bytes.Equal(contentResponse.Body.Bytes(), picture) {
		t.Fatalf("download = %d, %d bytes", contentResponse.Code, contentResponse.Body.Len())
	}
	if contentResponse.Header().Get("Content-Type") != "image/png" || contentResponse.Header().Get("Content-Length") != fmt.Sprint(len(picture)) ||
		!strings.HasPrefix(contentResponse.Header().Get("Content-Disposition"), `attachment; filename=supplier.png`) ||
		contentResponse.Header().Get("Cache-Control") != "no-store, max-age=0" || contentResponse.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("download headers = %+v", contentResponse.Header())
	}
	request = httptest.NewRequest(http.MethodGet, "/api/v1/attachments/"+id+"/content?inline=true", nil)
	request.Header.Set("Authorization", "Bearer approver-token")
	contentResponse = httptest.NewRecorder()
	handler.ServeHTTP(contentResponse, request)
	if !strings.HasPrefix(contentResponse.Header().Get("Content-Disposition"), "inline;") {
		t.Fatalf("inline disposition = %q", contentResponse.Header().Get("Content-Disposition"))
	}
	response, _ = apiRequest(t, handler, http.MethodGet, "/api/v1/attachments/"+id, "other-token", "", "")
	if response.Code != http.StatusNotFound {
		t.Fatalf("cross-company metadata = %d", response.Code)
	}
	request = httptest.NewRequest(http.MethodGet, "/api/v1/attachments/"+id+"/content", nil)
	request.Header.Set("Authorization", "Bearer other-token")
	contentResponse = httptest.NewRecorder()
	handler.ServeHTTP(contentResponse, request)
	if contentResponse.Code != http.StatusNotFound {
		t.Fatalf("cross-company content = %d", contentResponse.Code)
	}

	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/"+expenseID+"/submit", "preparer-token", "attachment-expense-submit", `{"expected_version":1}`)
	if response.Code != http.StatusOK {
		t.Fatalf("submit expense = %d %s", response.Code, response.Body.String())
	}
	response, _ = uploadAttachment(t, handler, path, "preparer-token", "late.png", picture)
	if response.Code != http.StatusConflict {
		t.Fatalf("submitted expense upload = %d %s", response.Code, response.Body.String())
	}
}

func TestHTTPAttachmentSizeLimitsAndMalformedMultipart(t *testing.T) {
	handler := testServer(t)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "attachment-limit", expenseInput)
	if response.Code != http.StatusCreated {
		t.Fatalf("create expense = %d %s", response.Code, response.Body.String())
	}
	expenseID := expenseFrom(t, body)["id"].(string)
	oversized := make([]byte, document.EvidenceMaxBytes+1)
	copy(oversized, []byte("%PDF-1.4\n"))
	response, _ = uploadAttachment(t, handler, "/api/v1/expenses/"+expenseID+"/attachments", "preparer-token", "large.pdf", oversized)
	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize evidence = %d %s", response.Code, response.Body.String())
	}

	request := httptest.NewRequest(http.MethodPost, "/api/v1/expenses/"+expenseID+"/attachments", strings.NewReader("not multipart"))
	request.Header.Set("Authorization", "Bearer preparer-token")
	request.Header.Set("Content-Type", "multipart/form-data")
	malformed := httptest.NewRecorder()
	handler.ServeHTTP(malformed, request)
	if malformed.Code != http.StatusBadRequest {
		t.Fatalf("malformed multipart = %d %s", malformed.Code, malformed.Body.String())
	}
}

func TestHTTPPaymentAttachmentsBothDirections(t *testing.T) {
	handler := testServer(t)
	expenseID := approvedExpenseForPayment(t, handler, paymentFixture(expenseInput, "ATTACH-PAY-001"))
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/payments", "approver-token", "attachment-payment-outgoing", cashPaymentFixture(expenseID, "100.00", "0.00", "ATTACH-PAY-001"))
	if response.Code != http.StatusCreated {
		t.Fatalf("record outgoing = %d %s", response.Code, response.Body.String())
	}
	outgoingID := paymentFrom(t, body)["id"].(string)
	invoice := issueSalesActionFixture(t, handler, "attachment-incoming", "invoice")
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming", "approver-token", "attachment-payment-incoming", incomingPaymentFixture(invoice["id"].(string), "100.00", "0.00"))
	if response.Code != http.StatusCreated {
		t.Fatalf("record incoming = %d %s", response.Code, response.Body.String())
	}
	incomingID := paymentFrom(t, body)["id"].(string)
	picture := attachmentPNG(t)

	for _, test := range []struct {
		name      string
		id        string
		path      string
		direction string
	}{
		{name: "outgoing", id: outgoingID, path: "/api/v1/payments/" + outgoingID + "/attachments", direction: "outgoing"},
		{name: "incoming", id: incomingID, path: "/api/v1/payments/incoming/" + incomingID + "/attachments", direction: "incoming"},
	} {
		t.Run(test.name, func(t *testing.T) {
			response, _ := uploadAttachment(t, handler, test.path, "preparer-token", "denied.png", picture)
			if response.Code != http.StatusForbidden {
				t.Fatalf("preparer upload = %d %s", response.Code, response.Body.String())
			}
			response, body := uploadAttachment(t, handler, test.path, "approver-token", "evidence.png", picture)
			if response.Code != http.StatusCreated {
				t.Fatalf("upload = %d %s", response.Code, response.Body.String())
			}
			record := attachmentFrom(t, body)
			if record["owner_type"] != "payment" || record["owner_id"] != test.id || record["purpose"] != "payment_evidence" {
				t.Fatalf("payment metadata = %+v", record)
			}
			response, body = apiRequest(t, handler, http.MethodGet, test.path, "preparer-token", "", "")
			if response.Code != http.StatusOK || body["count"] != float64(1) {
				t.Fatalf("payment list = %d %s", response.Code, response.Body.String())
			}
		})
	}
	response, _ = apiRequest(t, handler, http.MethodGet, "/api/v1/payments/incoming/"+outgoingID+"/attachments", "approver-token", "", "")
	if response.Code != http.StatusNotFound {
		t.Fatalf("wrong-direction list = %d", response.Code)
	}
	response, _ = uploadAttachment(t, handler, "/api/v1/payments/"+incomingID+"/attachments", "approver-token", "wrong.png", picture)
	if response.Code != http.StatusNotFound {
		t.Fatalf("wrong-direction upload = %d", response.Code)
	}
}

func TestHTTPCompanyAssetsOwnerReplacementAndProfile(t *testing.T) {
	handler := testServer(t)
	picture := attachmentPNG(t)
	response, _ := uploadAttachment(t, handler, "/api/v1/settings/company/assets/logo", "preparer-token", "denied.png", picture)
	if response.Code != http.StatusForbidden {
		t.Fatalf("preparer asset upload = %d %s", response.Code, response.Body.String())
	}
	response, _ = uploadAttachment(t, handler, "/api/v1/settings/company/assets/logo", "owner-token", "document.pdf", []byte("%PDF-1.4\n%%EOF"))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("PDF asset = %d %s", response.Code, response.Body.String())
	}
	oversized := make([]byte, document.AssetMaxBytes+1)
	copy(oversized, picture)
	response, _ = uploadAttachment(t, handler, "/api/v1/settings/company/assets/logo", "owner-token", "large.png", oversized)
	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize asset = %d %s", response.Code, response.Body.String())
	}

	response, body := uploadAttachment(t, handler, "/api/v1/settings/company/assets/logo", "owner-token", "first.png", picture)
	if response.Code != http.StatusCreated {
		t.Fatalf("first logo = %d %s", response.Code, response.Body.String())
	}
	first := attachmentFrom(t, body)
	if first["owner_type"] != "company_profile" || first["owner_id"] != "company-test" || first["asset_kind"] != "logo" || first["purpose"] != "company_asset" {
		t.Fatalf("logo metadata = %+v", first)
	}
	response, body = uploadAttachment(t, handler, "/api/v1/settings/company/assets/logo", "owner-token", "second.png", picture)
	if response.Code != http.StatusCreated {
		t.Fatalf("replacement logo = %d %s", response.Code, response.Body.String())
	}
	second := attachmentFrom(t, body)
	if second["id"] == first["id"] {
		t.Fatal("asset replacement reused attachment ID")
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/settings/company", "preparer-token", "", "")
	if response.Code != http.StatusOK {
		t.Fatalf("company profile = %d %s", response.Code, response.Body.String())
	}
	profile := body["company"].(map[string]any)
	if profile["logo_asset_id"] != second["id"] || strings.Contains(response.Body.String(), "storage_key") || strings.Contains(response.Body.String(), "content_url") {
		t.Fatalf("company asset representation = %s", response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/settings/company/assets", "preparer-token", "", "")
	if response.Code != http.StatusOK || body["count"] != float64(2) {
		t.Fatalf("asset list = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPatch, "/api/v1/settings/company", "owner-token", "asset-profile-update", fmt.Sprintf(`{"expected_version":%v,"legal_name":"Fictional Buyer Co.","address":"123 Fictional Road","tax_id":"0105551111111","branch":"00000","output_language":"th","currency":"THB","time_zone":"Asia/Bangkok","contact_email":"","website":"","include_signature":true,"include_stamp":true}`, profile["version"]))
	if response.Code != http.StatusOK || body["company"].(map[string]any)["logo_asset_id"] != second["id"] {
		t.Fatalf("profile update lost asset = %d %s", response.Code, response.Body.String())
	}
}
