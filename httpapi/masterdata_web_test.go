package httpapi_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestRealHTTPMasterDataWebListCreateAndCanonicalLinks(t *testing.T) {
	handler := testServer(t)
	cookie := loginWeb(t, handler, "demo-preparer")
	tests := []struct {
		resource, id, anchor, result, list, text string
		fields                                   url.Values
	}{
		{resource: "items", id: "exp-test-001", anchor: "item", result: "item", list: "items", text: "Browser Service", fields: url.Values{
			"description": {"Browser Service"}, "unit": {"hour"}, "default_sell_price": {"1250.55"}, "default_purchase_price": {"900.01"}, "default_vat_treatment": {"included"}, "stock_tracked": {"true"},
		}},
		{resource: "projects", id: "exp-test-003", anchor: "project", result: "project", list: "projects", text: "Browser Project", fields: url.Values{
			"name": {"Browser Project"}, "code": {"BROWSER"}, "active": {"true"},
		}},
		{resource: "categories", id: "exp-test-005", anchor: "category", result: "category", list: "categories", text: "Browser Category", fields: url.Values{
			"name": {"Browser Category"}, "code": {"BROWSER"}, "account_mapping": {"5200"}, "mapping_valid_from": {"2026-01-01"}, "mapping_valid_to": {"2026-12-31"},
		}},
		{resource: "payment-accounts", id: "exp-test-007", anchor: "payment-account", result: "payment_account", list: "payment_accounts", text: "Browser Bank", fields: url.Values{
			"display_name": {"Browser Bank"}, "method_type": {"bank"}, "bank_details": {"private-browser-123-456"},
		}},
	}
	for _, test := range tests {
		t.Run(test.resource, func(t *testing.T) {
			page := webRequest(t, handler, http.MethodGet, "/"+test.resource, cookie, nil)
			if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `id="master-data-create-panel"`) || !strings.Contains(page.Body.String(), `class="master-data-nav" open`) {
				t.Fatalf("empty page = %d %s", page.Code, page.Body.String())
			}
			form := test.fields
			form.Set("csrf", extractCSRF(t, page.Body.String()))
			form.Set("idempotency_key", "web-"+test.resource)
			created := webRequest(t, handler, http.MethodPost, "/"+test.resource, cookie, form)
			location := "/" + test.resource + "?created=" + test.id + "#" + test.anchor + "-" + test.id
			if created.Code != http.StatusSeeOther || created.Header().Get("Location") != location {
				t.Fatalf("create = %d %s Location=%q", created.Code, created.Body.String(), created.Header().Get("Location"))
			}
			replay := webRequest(t, handler, http.MethodPost, "/"+test.resource, cookie, form)
			if replay.Code != http.StatusSeeOther || replay.Header().Get("Location") != location {
				t.Fatalf("replay = %d Location=%q", replay.Code, replay.Header().Get("Location"))
			}
			page = webRequest(t, handler, http.MethodGet, location, cookie, nil)
			body := page.Body.String()
			if page.Code != http.StatusOK || !strings.Contains(body, `id="master-data-create-success"`) || !strings.Contains(body, `id="`+test.anchor+`-`+test.id+`"`) || !strings.Contains(body, test.text) {
				t.Fatalf("created list = %d %s", page.Code, body)
			}
			if test.resource == "items" && (!strings.Contains(body, "1250.55") || !strings.Contains(body, "included") || !strings.Contains(body, "Stock tracked")) {
				t.Fatalf("item values = %s", body)
			}
			if test.resource == "categories" && (!strings.Contains(body, "2026-01-01") || !strings.Contains(body, "2026-12-31") || !strings.Contains(body, "Inactive")) {
				t.Fatalf("category values = %s", body)
			}
			if test.resource == "payment-accounts" && strings.Contains(body, "private-browser-123-456") {
				t.Fatalf("bank details rendered: %s", body)
			}
			_, listed := apiRequest(t, handler, http.MethodGet, "/api/v1/"+test.resource, "approver-token", "", "")
			record := listed[test.list].([]any)[0].(map[string]any)
			webURL := "/" + test.resource + "#" + test.anchor + "-" + test.id
			if record["web_url"] != webURL || len(record["next_actions"].([]any)) != 0 {
				t.Fatalf("API links = %+v", record)
			}
			linked := webRequest(t, handler, http.MethodGet, strings.Split(webURL, "#")[0], loginWeb(t, handler, "demo-approver"), nil)
			if linked.Code != http.StatusOK || !strings.Contains(linked.Body.String(), `id="`+test.anchor+`-`+test.id+`"`) {
				t.Fatalf("canonical link = %d %s", linked.Code, linked.Body.String())
			}
		})
	}
}

func TestMasterDataWebTypedErrorsPreserveInputsAndHideBankDetails(t *testing.T) {
	handler := testServer(t)
	cookie := loginWeb(t, handler, "demo-preparer")
	page := webRequest(t, handler, http.MethodGet, "/items", cookie, nil)
	csrf := extractCSRF(t, page.Body.String())
	invalidItem := url.Values{"csrf": {csrf}, "idempotency_key": {"invalid-item"}, "description": {"Preserved Item"}, "unit": {"day"},
		"default_sell_price": {"10.001"}, "default_purchase_price": {"9.99"}, "default_vat_treatment": {"excluded"}, "stock_tracked": {"true"}}
	response := webRequest(t, handler, http.MethodPost, "/items", cookie, invalidItem)
	for _, value := range []string{`id="error-item-sell-price"`, `aria-invalid="true"`, `value="Preserved Item"`, `value="day"`, `value="9.99"`, `value="excluded" selected`, `checked`} {
		if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), value) {
			t.Fatalf("item validation missing %q = %d %s", value, response.Code, response.Body.String())
		}
	}
	invalidCategory := url.Values{"csrf": {csrf}, "idempotency_key": {"invalid-category"}, "name": {"Preserved Category"}, "code": {"KEEP"},
		"account_mapping": {"5200"}, "mapping_valid_from": {"2026-12-31"}, "mapping_valid_to": {"2026-01-01"}, "active": {"true"}}
	response = webRequest(t, handler, http.MethodPost, "/categories", cookie, invalidCategory)
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), `id="error-category-valid-to"`) || !strings.Contains(response.Body.String(), `value="Preserved Category"`) || !strings.Contains(response.Body.String(), `value="2026-01-01"`) {
		t.Fatalf("category validation = %d %s", response.Code, response.Body.String())
	}
	invalidAccount := url.Values{"csrf": {csrf}, "idempotency_key": {"invalid-account"}, "display_name": {" "}, "method_type": {"bank"}, "bank_details": {"never-render-this-account"}}
	response = webRequest(t, handler, http.MethodPost, "/payment-accounts", cookie, invalidAccount)
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), `id="master-data-create-error"`) || !strings.Contains(response.Body.String(), `value="bank" selected`) || strings.Contains(response.Body.String(), "never-render-this-account") {
		t.Fatalf("account validation = %d %s", response.Code, response.Body.String())
	}
	missingKey := url.Values{"csrf": {csrf}, "idempotency_key": {" "}, "name": {"Preserved Missing Key"}, "code": {"MISSING"}}
	response = webRequest(t, handler, http.MethodPost, "/projects", cookie, missingKey)
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "an idempotency key is required") || !strings.Contains(response.Body.String(), `value="Preserved Missing Key"`) || strings.Contains(response.Body.String(), `name="idempotency_key" value=" "`) {
		t.Fatalf("missing key = %d %s", response.Code, response.Body.String())
	}
}

func TestMasterDataWebReadOnlyCSRFAuthenticationAndMethods(t *testing.T) {
	for _, resource := range []string{"items", "projects", "categories", "payment-accounts"} {
		t.Run(resource, func(t *testing.T) {
			handler := testServer(t)
			approver := loginWeb(t, handler, "demo-approver")
			page := webRequest(t, handler, http.MethodGet, "/"+resource, approver, nil)
			if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `id="master-data-read-only"`) || strings.Contains(page.Body.String(), `id="`+resource+`-create-form"`) {
				t.Fatalf("read-only = %d %s", page.Code, page.Body.String())
			}
			response := webRequest(t, handler, http.MethodPost, "/"+resource, approver, url.Values{"csrf": {extractCSRF(t, page.Body.String())}, "idempotency_key": {"denied"}})
			if response.Code != http.StatusForbidden {
				t.Fatalf("approver create = %d", response.Code)
			}
			owner := loginWeb(t, handler, "demo-owner")
			ownerPage := webRequest(t, handler, http.MethodGet, "/"+resource, owner, nil)
			if ownerPage.Code != http.StatusOK || !strings.Contains(ownerPage.Body.String(), `id="`+resource+`-create-form"`) {
				t.Fatalf("owner form = %d %s", ownerPage.Code, ownerPage.Body.String())
			}
			preparer := loginWeb(t, handler, "demo-preparer")
			response = webRequest(t, handler, http.MethodPost, "/"+resource, preparer, url.Values{"idempotency_key": {"no-csrf"}})
			if response.Code != http.StatusForbidden {
				t.Fatalf("create without CSRF = %d", response.Code)
			}
			response = webRequest(t, handler, http.MethodPatch, "/"+resource, preparer, nil)
			if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != "GET, POST" {
				t.Fatalf("method = %d Allow=%q", response.Code, response.Header().Get("Allow"))
			}
			response = webRequest(t, handler, http.MethodGet, "/"+resource, nil, nil)
			if response.Code != http.StatusSeeOther || !strings.HasPrefix(response.Header().Get("Location"), "/login?next=") {
				t.Fatalf("anonymous = %d Location=%q", response.Code, response.Header().Get("Location"))
			}
		})
	}
}
