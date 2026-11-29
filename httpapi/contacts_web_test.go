package httpapi_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestRealHTTPContactsWebListCreateValidationRolesAndLinks(t *testing.T) {
	handler := testServer(t)
	cookie := loginWeb(t, handler, "demo-preparer")
	page := webRequest(t, handler, http.MethodGet, "/contacts", cookie, nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `href="/contacts"`) || !strings.Contains(page.Body.String(), "No contacts yet") {
		t.Fatalf("empty contacts = %d %s", page.Code, page.Body.String())
	}
	form := url.Values{
		"csrf": {extractCSRF(t, page.Body.String())}, "idempotency_key": {"web-contact-1"},
		"role": {"both"}, "legal_name": {"Fictional Web Partner <script>"}, "display_name": {"Web Partner"},
		"tax_id": {"0105559999999"}, "branch": {"00000"}, "address": {"9 Fictional Road"},
		"email": {"partner@example.test"}, "phone": {"02-999-9999"}, "default_payment_terms": {"30 days"},
	}
	created := webRequest(t, handler, http.MethodPost, "/contacts", cookie, form)
	if created.Code != http.StatusSeeOther || created.Header().Get("Location") != "/contacts?created=exp-test-001#contact-exp-test-001" {
		t.Fatalf("create = %d %s Location=%q", created.Code, created.Body.String(), created.Header().Get("Location"))
	}
	page = webRequest(t, handler, http.MethodGet, created.Header().Get("Location"), cookie, nil)
	for _, value := range []string{`id="contact-create-success"`, `id="contact-exp-test-001"`, "Web Partner", "Fictional Web Partner &lt;script&gt;", "0105559999999", "partner@example.test", "02-999-9999", "30 days"} {
		if !strings.Contains(page.Body.String(), value) {
			t.Fatalf("created list missing %q: %s", value, page.Body.String())
		}
	}
	replay := webRequest(t, handler, http.MethodPost, "/contacts", cookie, form)
	if replay.Code != http.StatusSeeOther || replay.Header().Get("Location") != created.Header().Get("Location") {
		t.Fatalf("replay = %d %s", replay.Code, replay.Body.String())
	}
	_, listed := apiRequest(t, handler, http.MethodGet, "/api/v1/contacts", "approver-token", "", "")
	contacts := listed["contacts"].([]any)
	if listed["count"] != float64(1) || contacts[0].(map[string]any)["web_url"] != "/contacts#contact-exp-test-001" {
		t.Fatalf("list after web create = %+v", listed)
	}
	linked := webRequest(t, handler, http.MethodGet, strings.Split(contacts[0].(map[string]any)["web_url"].(string), "#")[0], loginWeb(t, handler, "demo-approver"), nil)
	if linked.Code != http.StatusOK || !strings.Contains(linked.Body.String(), `id="contact-exp-test-001"`) {
		t.Fatalf("result link = %d %s", linked.Code, linked.Body.String())
	}

	invalid := url.Values{
		"csrf": {form.Get("csrf")}, "idempotency_key": {"web-contact-invalid"}, "role": {"supplier"},
		"legal_name": {" "}, "display_name": {"Preserved Supplier"}, "email": {"preserved@example.test"},
	}
	response := webRequest(t, handler, http.MethodPost, "/contacts", cookie, invalid)
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), `id="error-contact-legal-name"`) ||
		!strings.Contains(response.Body.String(), `aria-invalid="true"`) || !strings.Contains(response.Body.String(), `value="Preserved Supplier"`) ||
		!strings.Contains(response.Body.String(), `value="preserved@example.test"`) || !strings.Contains(response.Body.String(), `value="supplier" selected`) {
		t.Fatalf("validation = %d %s", response.Code, response.Body.String())
	}
	missingKey := url.Values{"csrf": {form.Get("csrf")}, "idempotency_key": {" "}, "role": {"customer"}, "legal_name": {"Preserved Missing Key"}}
	response = webRequest(t, handler, http.MethodPost, "/contacts", cookie, missingKey)
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "an idempotency key is required") ||
		!strings.Contains(response.Body.String(), `value="Preserved Missing Key"`) || strings.Contains(response.Body.String(), `name="idempotency_key" value=" "`) {
		t.Fatalf("missing key = %d %s", response.Code, response.Body.String())
	}
}

func TestContactsWebReadOnlyCSRFAuthenticationAndMethods(t *testing.T) {
	handler := testServer(t)
	approver := loginWeb(t, handler, "demo-approver")
	page := webRequest(t, handler, http.MethodGet, "/contacts", approver, nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `id="contacts-read-only"`) || strings.Contains(page.Body.String(), `id="contact-create-form"`) {
		t.Fatalf("read-only contacts = %d %s", page.Code, page.Body.String())
	}
	response := webRequest(t, handler, http.MethodPost, "/contacts", approver, url.Values{"csrf": {extractCSRF(t, page.Body.String())}, "idempotency_key": {"denied"}, "role": {"customer"}, "legal_name": {"Denied"}})
	if response.Code != http.StatusForbidden {
		t.Fatalf("approver create = %d %s", response.Code, response.Body.String())
	}
	preparer := loginWeb(t, handler, "demo-preparer")
	response = webRequest(t, handler, http.MethodPost, "/contacts", preparer, url.Values{"idempotency_key": {"no-csrf"}})
	if response.Code != http.StatusForbidden {
		t.Fatalf("create without CSRF = %d", response.Code)
	}
	response = webRequest(t, handler, http.MethodPatch, "/contacts", preparer, nil)
	if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != "GET, POST" {
		t.Fatalf("method = %d Allow=%q", response.Code, response.Header().Get("Allow"))
	}
	response = webRequest(t, handler, http.MethodGet, "/contacts", nil, nil)
	if response.Code != http.StatusSeeOther || !strings.HasPrefix(response.Header().Get("Location"), "/login?next=") {
		t.Fatalf("anonymous = %d Location=%q", response.Code, response.Header().Get("Location"))
	}
}
