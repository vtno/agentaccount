package httpapi_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestRealHTTPSettingsDiscoveryPages(t *testing.T) {
	handler := testServer(t)
	companyCookie := loginWeb(t, handler, "demo-preparer")
	response, companyBody := apiRequest(t, handler, http.MethodGet, "/api/v1/settings/company", "preparer-token", "", "")
	if response.Code != http.StatusOK {
		t.Fatal("company API read failed")
	}
	companyURL := companyBody["web_url"].(string)
	company := companyBody["company"].(map[string]any)
	page := webRequest(t, handler, http.MethodGet, companyURL, companyCookie, nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("company page = %d %s", page.Code, page.Body.String())
	}
	for _, value := range []string{
		"Company settings", company["company_id"].(string), company["legal_name"].(string), company["address"].(string),
		company["tax_id"].(string), company["branch"].(string), company["output_language"].(string),
		company["currency"].(string), company["time_zone"].(string), company["created_at"].(string), company["updated_at"].(string),
	} {
		if !strings.Contains(page.Body.String(), value) {
			t.Fatalf("company page missing %q: %s", value, page.Body.String())
		}
	}
	if strings.Contains(page.Body.String(), `<form method="post" action="/settings`) || strings.Contains(page.Body.String(), ">Edit<") {
		t.Fatalf("company page exposes mutation controls: %s", page.Body.String())
	}

	numberingCookie := loginWeb(t, handler, "demo-approver")
	response, numberingBody := apiRequest(t, handler, http.MethodGet, "/api/v1/settings/numbering/purchase_order", "approver-token", "", "")
	if response.Code != http.StatusOK {
		t.Fatal("numbering API read failed")
	}
	numberingURL := numberingBody["web_url"].(string)
	numbering := numberingBody["numbering"].(map[string]any)
	page = webRequest(t, handler, http.MethodGet, numberingURL, numberingCookie, nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("numbering page = %d %s", page.Code, page.Body.String())
	}
	for _, value := range []string{
		"Numbering settings", numbering["id"].(string), numbering["company_id"].(string), numbering["document_type"].(string),
		numbering["prefix"].(string), numbering["period_rule"].(string), numbering["format"].(string),
		numbering["created_at"].(string), numbering["updated_at"].(string),
	} {
		if !strings.Contains(page.Body.String(), value) {
			t.Fatalf("numbering page missing %q: %s", value, page.Body.String())
		}
	}
	if strings.Contains(page.Body.String(), `<form method="post" action="/settings`) || strings.Contains(page.Body.String(), ">Edit<") {
		t.Fatalf("numbering page exposes mutation controls: %s", page.Body.String())
	}

	for _, path := range []string{companyURL, numberingURL} {
		unauthenticated := webRequest(t, handler, http.MethodGet, path, nil, nil)
		if unauthenticated.Code != http.StatusSeeOther || !strings.HasPrefix(unauthenticated.Header().Get("Location"), "/login?next=") {
			t.Fatalf("unauthenticated %s = %d %q", path, unauthenticated.Code, unauthenticated.Header().Get("Location"))
		}
	}
}

func TestSettingsPageIsolationValidationAndMethods(t *testing.T) {
	handler := testServer(t)
	other := loginWeb(t, handler, "other-token")
	for _, path := range []string{"/settings/company", "/settings/numbering/purchase_order"} {
		response := webRequest(t, handler, http.MethodGet, path, other, nil)
		if response.Code != http.StatusNotFound {
			t.Fatalf("cross-company %s = %d %s", path, response.Code, response.Body.String())
		}
	}
	cookie := loginWeb(t, handler, "demo-owner")
	if response := webRequest(t, handler, http.MethodGet, "/settings/numbering/invoice", cookie, nil); response.Code != http.StatusBadRequest {
		t.Fatalf("invalid numbering type = %d", response.Code)
	}
	if response := webRequest(t, handler, http.MethodGet, "/settings/numbering/expense", cookie, nil); response.Code != http.StatusNotFound {
		t.Fatalf("missing numbering type = %d", response.Code)
	}
	page := webRequest(t, handler, http.MethodGet, "/settings/company", cookie, nil)
	csrf := extractCSRF(t, page.Body.String())
	for _, test := range []struct {
		method, path string
		form         url.Values
	}{
		{http.MethodPost, "/settings/company", url.Values{"csrf": {csrf}}},
		{http.MethodPatch, "/settings/company", nil},
		{http.MethodDelete, "/settings/numbering/purchase_order", nil},
	} {
		response := webRequest(t, handler, test.method, test.path, cookie, test.form)
		if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != http.MethodGet {
			t.Fatalf("%s %s = %d Allow=%q", test.method, test.path, response.Code, response.Header().Get("Allow"))
		}
	}
	withoutCSRF := webRequest(t, handler, http.MethodPost, "/settings/company", cookie, url.Values{})
	if withoutCSRF.Code != http.StatusForbidden {
		t.Fatalf("POST without CSRF = %d", withoutCSRF.Code)
	}
}
