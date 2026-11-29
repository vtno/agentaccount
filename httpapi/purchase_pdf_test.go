package httpapi_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"agentaccount/party"
	"agentaccount/purchase"
)

func TestRealPurchasePDFRoutesAllStatusesHeadersBytesAndNoMutation(t *testing.T) {
	handler, purchases := testServerWithPurchases(t)
	cookie := loginWeb(t, handler, "demo-preparer")
	preparer := party.Actor{UserID: "user-preparer", CompanyID: "company-test", Role: party.RolePreparer}
	approver := party.Actor{UserID: "user-approver", CompanyID: "company-test", Role: party.RoleApprover}

	for _, status := range []purchase.Status{purchase.StatusDraft, purchase.StatusIssued, purchase.StatusClosed, purchase.StatusVoid} {
		t.Run(string(status), func(t *testing.T) {
			created := createPurchaseForWeb(t, handler, purchaseInput, "pdf-"+string(status))
			id := created["id"].(string)
			number := "PO-PDF-" + strings.ToUpper(string(status))
			if status != purchase.StatusDraft {
				issued, err := purchases.Issue(context.Background(), preparer, id, 1, number, "", "pdf-issue-"+string(status))
				if err != nil {
					t.Fatal(err)
				}
				switch status {
				case purchase.StatusClosed:
					if _, err := purchases.Close(context.Background(), approver, id, issued.Version, "Complete", "pdf-close"); err != nil {
						t.Fatal(err)
					}
				case purchase.StatusVoid:
					if _, err := purchases.Void(context.Background(), approver, id, issued.Version, "Cancelled", "pdf-void-transition"); err != nil {
						t.Fatal(err)
					}
				}
			}

			_, before := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id, "preparer-token", "", "")
			beforeAudit, err := purchases.Audit(context.Background(), preparer, id)
			if err != nil {
				t.Fatal(err)
			}
			apiResponse := rawPurchasePDFRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id+"/pdf", "preparer-token", nil)
			webResponse := webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/pdf", cookie, nil)
			filename := "purchase-order-" + number + ".pdf"
			if status == purchase.StatusDraft {
				filename = "purchase-order-draft-" + id + ".pdf"
			}
			for name, response := range map[string]*bytes.Buffer{"api": apiResponse.Body, "web": webResponse.Body} {
				if !bytes.HasPrefix(response.Bytes(), []byte("%PDF-")) || response.Len() < 1000 {
					t.Fatalf("%s response is not a substantial PDF: %d bytes", name, response.Len())
				}
			}
			for name, response := range map[string]http.Header{"api": apiResponse.Header(), "web": webResponse.Header()} {
				if response.Get("Content-Type") != "application/pdf" || response.Get("Content-Disposition") != `inline; filename="`+filename+`"` ||
					response.Get("Content-Length") != strconv.Itoa(apiResponse.Body.Len()) || response.Get("X-Content-Type-Options") != "nosniff" ||
					response.Get("Cache-Control") != "no-store" {
					t.Fatalf("%s PDF headers = %+v", name, response)
				}
			}
			if !bytes.Equal(apiResponse.Body.Bytes(), webResponse.Body.Bytes()) {
				t.Fatal("web and API PDF bytes differ")
			}
			_, after := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id, "preparer-token", "", "")
			afterAudit, err := purchases.Audit(context.Background(), preparer, id)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(beforeAudit, afterAudit) {
				t.Fatalf("PDF rendering mutated purchase or audit: before %+v after %+v", before, after)
			}
		})
	}
}

func TestRealPurchasePDFErrorsRolesIsolationMethodsAndControls(t *testing.T) {
	handler := testServer(t)
	created := createPurchaseForWeb(t, handler, purchaseInput, "pdf-errors")
	id := created["id"].(string)

	response, body := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id+"/pdf", "", "", "")
	if response.Code != http.StatusUnauthorized || errorFrom(t, body)["code"] != "authentication_required" || response.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("anonymous API PDF = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id+"/pdf", "other-token", "", "")
	if response.Code != http.StatusNotFound || errorFrom(t, body)["code"] != "not_found" {
		t.Fatalf("other-company API PDF = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/missing/pdf", "preparer-token", "", "")
	if response.Code != http.StatusNotFound || errorFrom(t, body)["code"] != "not_found" {
		t.Fatalf("missing API PDF = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/pdf", "preparer-token", "", "")
	if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != http.MethodGet || errorFrom(t, body)["code"] != "method_not_allowed" {
		t.Fatalf("API PDF method = %d %s", response.Code, response.Body.String())
	}
	viewer := rawPurchasePDFRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id+"/pdf", "demo-unknown", nil)
	if viewer.Code != http.StatusOK || !bytes.HasPrefix(viewer.Body.Bytes(), []byte("%PDF-")) {
		t.Fatalf("authenticated viewer PDF = %d %s", viewer.Code, viewer.Body.String())
	}

	other := loginWeb(t, handler, "other-token")
	webResponse := webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/pdf", other, nil)
	if webResponse.Code != http.StatusNotFound || !strings.Contains(webResponse.Header().Get("Content-Type"), "text/html") || !strings.Contains(webResponse.Body.String(), "Unable to open record") {
		t.Fatalf("other-company web PDF = %d %s", webResponse.Code, webResponse.Body.String())
	}
	preparer := loginWeb(t, handler, "demo-preparer")
	webResponse = webRequest(t, handler, http.MethodPut, "/purchases/"+id+"/pdf", preparer, nil)
	if webResponse.Code != http.StatusMethodNotAllowed || webResponse.Header().Get("Allow") != http.MethodGet || !strings.Contains(webResponse.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("web PDF method = %d %s", webResponse.Code, webResponse.Body.String())
	}
	anonymous := webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/pdf", nil, nil)
	if anonymous.Code != http.StatusSeeOther || !strings.HasPrefix(anonymous.Header().Get("Location"), "/login?next=") {
		t.Fatalf("anonymous web PDF = %d %+v", anonymous.Code, anonymous.Header())
	}

	editor := webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/edit", preparer, nil)
	assertBodyContains(t, editor, fmt.Sprintf(`id="preview-purchase-pdf" href="/purchases/%s/pdf" target="_blank" rel="noopener noreferrer">Preview draft PDF</a>`, id))
	newEditor := webRequest(t, handler, http.MethodGet, "/purchases/new", preparer, nil)
	if strings.Contains(newEditor.Body.String(), "preview-purchase-pdf") {
		t.Fatal("unsaved editor exposes a fake PDF preview")
	}
}

func rawPurchasePDFRequest(t *testing.T, handler http.Handler, method, path, token string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, nil)
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}
