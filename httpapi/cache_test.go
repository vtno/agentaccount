package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestResponsesAndHTMXConfigurationDisableCaching(t *testing.T) {
	handler := testServer(t)
	for _, path := range []string{
		"/healthz",
		"/login",
		"/static/css/tokens.css",
		"/static/css/base.css",
		"/static/css/layout.css",
		"/static/css/components/buttons.css",
		"/static/css/components/cards.css",
		"/static/css/components/forms.css",
		"/static/css/components/filters.css",
		"/static/css/components/tables.css",
		"/static/css/pages/login.css",
		"/static/css/pages/dashboard.css",
		"/static/css/pages/payments.css",
		"/static/css/pages/payables.css",
		"/static/css/pages/detail.css",
		"/static/css/pages/settings.css",
		"/static/app.js",
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, response.Code)
		}
		if response.Body.Len() == 0 {
			t.Fatalf("GET %s returned empty body", path)
		}
		if strings.HasSuffix(path, ".css") {
			if ct := response.Header().Get("Content-Type"); ct != "text/css; charset=utf-8" {
				t.Fatalf("GET %s Content-Type = %q", path, ct)
			}
		}
		if cache := response.Header().Get("Cache-Control"); cache != "no-store, max-age=0" {
			t.Fatalf("GET %s Cache-Control = %q", path, cache)
		}
		if pragma := response.Header().Get("Pragma"); pragma != "no-cache" {
			t.Fatalf("GET %s Pragma = %q", path, pragma)
		}
	}

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/static/app.js", nil))
	for _, setting := range []string{
		"htmx.config.getCacheBusterParam = true",
		"htmx.config.historyCacheSize = 0",
		"htmx.config.refreshOnHistoryMiss = true",
	} {
		if !strings.Contains(response.Body.String(), setting) {
			t.Errorf("app.js missing %q", setting)
		}
	}
}
