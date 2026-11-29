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
		{http.MethodPatch, "/settings/company", url.Values{"csrf": {csrf}}},
		{http.MethodDelete, "/settings/company", nil},
		{http.MethodDelete, "/settings/numbering/purchase_order", nil},
	} {
		response := webRequest(t, handler, test.method, test.path, cookie, test.form)
		if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != "GET, POST" {
			t.Fatalf("%s %s = %d Allow=%q", test.method, test.path, response.Code, response.Header().Get("Allow"))
		}
	}
	withoutCSRF := webRequest(t, handler, http.MethodPost, "/settings/company", cookie, url.Values{})
	if withoutCSRF.Code != http.StatusForbidden {
		t.Fatalf("POST without CSRF = %d", withoutCSRF.Code)
	}
}

func TestRealHTTPSettingsOwnerEditorWorkflow(t *testing.T) {
	handler := testServer(t)
	cookie := loginWeb(t, handler, "demo-owner")
	page := webRequest(t, handler, http.MethodGet, "/settings/company", cookie, nil)
	csrf := extractCSRF(t, page.Body.String())
	form := url.Values{
		"csrf": {csrf}, "version": {"1"}, "idempotency_key": {"web-company-1"},
		"legal_name": {"Browser Updated Co."}, "address": {"456 Browser Road"}, "tax_id": {"0105551111111"},
		"branch": {"00002"}, "output_language": {"en"}, "currency": {"THB"}, "time_zone": {"Asia/Bangkok"},
		"contact_email": {"owner@example.test"}, "website": {"https://example.test"}, "include_stamp": {"on"},
	}
	response := webRequest(t, handler, http.MethodPost, "/settings/company", cookie, form)
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/settings/company?saved=1" {
		t.Fatalf("company save = %d %s", response.Code, response.Body.String())
	}
	page = webRequest(t, handler, http.MethodGet, response.Header().Get("Location"), cookie, nil)
	if !strings.Contains(page.Body.String(), `id="company-settings-success"`) || !strings.Contains(page.Body.String(), `value="Browser Updated Co."`) ||
		!strings.Contains(page.Body.String(), `name="version" value="2"`) {
		t.Fatalf("company success page = %s", page.Body.String())
	}
	apiResponse, body := apiRequest(t, handler, http.MethodGet, "/api/v1/settings/company", "owner-token", "", "")
	company := body["company"].(map[string]any)
	if apiResponse.Code != http.StatusOK || company["legal_name"] != "Browser Updated Co." || company["version"] != float64(2) ||
		company["include_signature"] != false || company["include_stamp"] != true {
		t.Fatalf("company API after web save = %d %+v", apiResponse.Code, company)
	}
	response = webRequest(t, handler, http.MethodPost, "/settings/company", cookie, form)
	if response.Code != http.StatusSeeOther {
		t.Fatalf("company web replay = %d %s", response.Code, response.Body.String())
	}
	_, body = apiRequest(t, handler, http.MethodGet, "/api/v1/settings/company", "owner-token", "", "")
	if body["company"].(map[string]any)["version"] != float64(2) {
		t.Fatalf("company replay created another version: %+v", body)
	}

	invalid := form
	invalid.Set("version", "2")
	invalid.Set("idempotency_key", "web-company-invalid")
	invalid.Set("contact_email", "not-an-email")
	response = webRequest(t, handler, http.MethodPost, "/settings/company", cookie, invalid)
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), `id="error-contact_email"`) ||
		!strings.Contains(response.Body.String(), `aria-invalid="true"`) || !strings.Contains(response.Body.String(), `value="not-an-email"`) ||
		!strings.Contains(response.Body.String(), `value="Browser Updated Co."`) {
		t.Fatalf("company validation = %d %s", response.Code, response.Body.String())
	}

	apiCompany := `{"expected_version":2,"legal_name":"API Interleaving Co.","address":"456 Browser Road","tax_id":"0105551111111","branch":"00002","output_language":"en","currency":"THB","time_zone":"Asia/Bangkok","contact_email":"owner@example.test","website":"https://example.test","include_signature":false,"include_stamp":true}`
	apiResponse, _ = apiRequest(t, handler, http.MethodPatch, "/api/v1/settings/company", "owner-token", "api-interleaving", apiCompany)
	if apiResponse.Code != http.StatusOK {
		t.Fatal("interleaving company update failed")
	}
	form.Set("contact_email", "owner@example.test")
	stale := form
	stale.Set("version", "2")
	stale.Set("idempotency_key", "web-company-stale")
	stale.Set("legal_name", "Preserved Stale Name")
	response = webRequest(t, handler, http.MethodPost, "/settings/company", cookie, stale)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "current version is 3") ||
		!strings.Contains(response.Body.String(), `value="Preserved Stale Name"`) || !strings.Contains(response.Body.String(), `name="version" value="3"`) ||
		strings.Contains(response.Body.String(), `name="idempotency_key" value="web-company-stale"`) {
		t.Fatalf("stale company form = %d %s", response.Code, response.Body.String())
	}

	page = webRequest(t, handler, http.MethodGet, "/settings/numbering/purchase_order", cookie, nil)
	numbering := url.Values{
		"csrf": {extractCSRF(t, page.Body.String())}, "version": {"1"}, "idempotency_key": {"web-numbering-1"},
		"prefix": {"WEB"}, "period_rule": {"yearly"}, "next_value": {"12"},
		"format": {"prefix-period-sequence"}, "format_version": {"1"},
	}
	response = webRequest(t, handler, http.MethodPost, "/settings/numbering/purchase_order", cookie, numbering)
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/settings/numbering/purchase_order?saved=1" {
		t.Fatalf("numbering save = %d %s", response.Code, response.Body.String())
	}
	page = webRequest(t, handler, http.MethodGet, response.Header().Get("Location"), cookie, nil)
	if !strings.Contains(page.Body.String(), `id="numbering-settings-success"`) || !strings.Contains(page.Body.String(), `value="WEB"`) ||
		!strings.Contains(page.Body.String(), `name="version" value="2"`) {
		t.Fatalf("numbering success = %s", page.Body.String())
	}
	_, body = apiRequest(t, handler, http.MethodGet, "/api/v1/settings/numbering/purchase_order", "owner-token", "", "")
	savedNumbering := body["numbering"].(map[string]any)
	if savedNumbering["prefix"] != "WEB" || savedNumbering["period_rule"] != "yearly" || savedNumbering["next_value"] != float64(12) || savedNumbering["version"] != float64(2) {
		t.Fatalf("numbering API after web save = %+v", savedNumbering)
	}
	response = webRequest(t, handler, http.MethodPost, "/settings/numbering/purchase_order", cookie, numbering)
	if response.Code != http.StatusSeeOther {
		t.Fatalf("numbering replay = %d %s", response.Code, response.Body.String())
	}

	invalidNumbering := numbering
	invalidNumbering.Set("version", "2")
	invalidNumbering.Set("idempotency_key", "web-numbering-invalid")
	invalidNumbering.Set("next_value", "not-a-number")
	response = webRequest(t, handler, http.MethodPost, "/settings/numbering/purchase_order", cookie, invalidNumbering)
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), `id="error-next_value"`) ||
		!strings.Contains(response.Body.String(), `value="not-a-number"`) || !strings.Contains(response.Body.String(), `value="WEB"`) {
		t.Fatalf("numbering validation = %d %s", response.Code, response.Body.String())
	}
	apiResponse, _ = apiRequest(t, handler, http.MethodPatch, "/api/v1/settings/numbering/purchase_order", "owner-token", "numbering-interleaving",
		`{"expected_version":2,"prefix":"API","period_rule":"monthly","next_value":20,"format":"prefix-period-sequence","format_version":1}`)
	if apiResponse.Code != http.StatusOK {
		t.Fatal("interleaving numbering update failed")
	}
	numbering.Set("next_value", "12")
	staleNumbering := numbering
	staleNumbering.Set("version", "2")
	staleNumbering.Set("idempotency_key", "web-numbering-stale")
	staleNumbering.Set("prefix", "STALE")
	response = webRequest(t, handler, http.MethodPost, "/settings/numbering/purchase_order", cookie, staleNumbering)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "current version is 3") ||
		!strings.Contains(response.Body.String(), `value="STALE"`) || !strings.Contains(response.Body.String(), `name="version" value="3"`) {
		t.Fatalf("stale numbering = %d %s", response.Code, response.Body.String())
	}
}

func TestRealHTTPSettingsEditorRoleCSRFAndVersionValidation(t *testing.T) {
	handler := testServer(t)
	owner := loginWeb(t, handler, "demo-owner")
	page := webRequest(t, handler, http.MethodGet, "/settings/company", owner, nil)
	csrf := extractCSRF(t, page.Body.String())
	form := url.Values{"csrf": {csrf}, "version": {"invalid"}, "idempotency_key": {"bad-version"}}
	response := webRequest(t, handler, http.MethodPost, "/settings/company", owner, form)
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), `id="company-settings-error"`) {
		t.Fatalf("invalid company version = %d %s", response.Code, response.Body.String())
	}
	for _, path := range []string{"/settings/company", "/settings/numbering/purchase_order"} {
		for _, key := range []string{"", "   "} {
			form := url.Values{"csrf": {csrf}, "version": {"1"}, "idempotency_key": {key}, "legal_name": {"Preserved Missing Key Name"}}
			response := webRequest(t, handler, http.MethodPost, path, owner, form)
			if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), `role="alert"`) ||
				!strings.Contains(response.Body.String(), "an idempotency key is required") ||
				strings.Contains(response.Body.String(), `name="idempotency_key" value=""`) {
				t.Fatalf("%s empty idempotency key %q = %d %s", path, key, response.Code, response.Body.String())
			}
		}
		response, body := apiRequest(t, handler, http.MethodGet, "/api/v1/settings/company", "owner-token", "", "")
		if response.Code != http.StatusOK || body["company"].(map[string]any)["version"] != float64(1) || body["company"].(map[string]any)["legal_name"] != "Fictional Buyer Co." {
			t.Fatalf("%s missing key changed company settings: %+v", path, body)
		}
		for _, identity := range []string{"demo-preparer", "demo-approver"} {
			cookie := loginWeb(t, handler, identity)
			page := webRequest(t, handler, http.MethodGet, path, cookie, nil)
			if page.Code != http.StatusOK || strings.Contains(page.Body.String(), "data-pending-form") || !strings.Contains(page.Body.String(), "Only an owner can edit") {
				t.Fatalf("%s %s read-only page = %d %s", identity, path, page.Code, page.Body.String())
			}
			response := webRequest(t, handler, http.MethodPost, path, cookie, url.Values{"csrf": {extractCSRF(t, page.Body.String())}, "version": {"invalid"}})
			if response.Code != http.StatusForbidden {
				t.Fatalf("%s %s malformed POST = %d %s", identity, path, response.Code, response.Body.String())
			}
			if path == "/settings/company" {
				_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/settings/company", "owner-token", "", "")
				if body["company"].(map[string]any)["version"] != float64(1) || body["company"].(map[string]any)["legal_name"] != "Fictional Buyer Co." {
					t.Fatalf("%s unauthorized company POST mutated settings: %+v", identity, body)
				}
			} else {
				_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/settings/numbering/purchase_order", "owner-token", "", "")
				if body["numbering"].(map[string]any)["version"] != float64(1) || body["numbering"].(map[string]any)["prefix"] != "PO" {
					t.Fatalf("%s unauthorized numbering POST mutated settings: %+v", identity, body)
				}
			}
		}
		response = webRequest(t, handler, http.MethodPost, path, owner, url.Values{"version": {"1"}})
		if response.Code != http.StatusForbidden {
			t.Fatalf("%s without CSRF = %d", path, response.Code)
		}
	}
}
