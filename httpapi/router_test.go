package httpapi

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"agentaccount/party"
)

func testRouterServer(t *testing.T) (*Server, *http.Cookie, string) {
	t.Helper()
	server, err := New(nil, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	actor := party.Actor{UserID: "user-1", CompanyID: "company-1", Role: party.RoleOwner}
	token, csrf, err := server.sessions.create(actor)
	if err != nil {
		t.Fatalf("sessions.create: %v", err)
	}
	return server, &http.Cookie{Name: sessionCookie, Value: token}, csrf
}

func newTestWebRouter(s *Server) *webRouter {
	return newWebRouter(s).Use(redirectRoot, s.requireWebSession, normalizeTrailingSlash, stripHeadAllow)
}

func TestWebRouterRootAuthTrailingSlashAndGroups(t *testing.T) {
	server, cookie, csrf := testRouterServer(t)
	router := newTestWebRouter(server).Mount(func(r *webRouter) {
		r.Group("/items", func(r *webRouter) {
			r.Get("", func(w http.ResponseWriter, _ *http.Request, current session) {
				_, _ = w.Write([]byte("list:" + current.actor.UserID))
			}).Get("/{id}", func(w http.ResponseWriter, req *http.Request, _ session) {
				_, _ = w.Write([]byte("item:" + req.PathValue("id")))
			}).Post("/{id}", func(w http.ResponseWriter, req *http.Request, _ session) {
				_, _ = w.Write([]byte("updated:" + req.PathValue("id")))
			})
		})
	})

	// Root redirects before session check.
	rootResp := httptest.NewRecorder()
	router.ServeHTTP(rootResp, httptest.NewRequest(http.MethodGet, "/", nil))
	if rootResp.Code != http.StatusSeeOther || rootResp.Header().Get("Location") != "/expenses" {
		t.Fatalf("GET / = %d Location=%q", rootResp.Code, rootResp.Header().Get("Location"))
	}

	// Unauthenticated web request redirects to /login?next=...
	anonResp := httptest.NewRecorder()
	router.ServeHTTP(anonResp, httptest.NewRequest(http.MethodGet, "/items/42?tab=a", nil))
	if anonResp.Code != http.StatusSeeOther || anonResp.Header().Get("Location") != "/login?next=/items/42?tab=a" {
		t.Fatalf("anonymous GET = %d Location=%q", anonResp.Code, anonResp.Header().Get("Location"))
	}

	// Trailing slash normalization matches the same route.
	slashReq := httptest.NewRequest(http.MethodGet, "/items/", nil)
	slashReq.AddCookie(cookie)
	slashResp := httptest.NewRecorder()
	router.ServeHTTP(slashResp, slashReq)
	if slashResp.Code != http.StatusOK || slashResp.Body.String() != "list:user-1" {
		t.Fatalf("GET /items/ = %d %q", slashResp.Code, slashResp.Body.String())
	}

	// PathValue extraction works.
	idReq := httptest.NewRequest(http.MethodGet, "/items/abc-123", nil)
	idReq.AddCookie(cookie)
	idResp := httptest.NewRecorder()
	router.ServeHTTP(idResp, idReq)
	if idResp.Code != http.StatusOK || idResp.Body.String() != "item:abc-123" {
		t.Fatalf("GET /items/abc-123 = %d %q", idResp.Code, idResp.Body.String())
	}

	// Method not allowed omits HEAD from Allow header.
	putReq := httptest.NewRequest(http.MethodPut, "/items/abc-123", nil)
	putReq.AddCookie(cookie)
	putResp := httptest.NewRecorder()
	router.ServeHTTP(putResp, putReq)
	if putResp.Code != http.StatusMethodNotAllowed || putResp.Header().Get("Allow") != "GET, POST" {
		t.Fatalf("PUT /items/abc-123 = %d Allow=%q", putResp.Code, putResp.Header().Get("Allow"))
	}

	// POST enforces CSRF before handler.
	badCSRF := httptest.NewRequest(http.MethodPost, "/items/abc-123", strings.NewReader(url.Values{"csrf": {"wrong"}}.Encode()))
	badCSRF.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badCSRF.AddCookie(cookie)
	badCSRFResp := httptest.NewRecorder()
	router.ServeHTTP(badCSRFResp, badCSRF)
	if badCSRFResp.Code != http.StatusForbidden {
		t.Fatalf("POST bad CSRF = %d", badCSRFResp.Code)
	}

	goodCSRF := httptest.NewRequest(http.MethodPost, "/items/abc-123", strings.NewReader(url.Values{"csrf": {csrf}}.Encode()))
	goodCSRF.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	goodCSRF.AddCookie(cookie)
	goodCSRFResp := httptest.NewRecorder()
	router.ServeHTTP(goodCSRFResp, goodCSRF)
	if goodCSRFResp.Code != http.StatusOK || goodCSRFResp.Body.String() != "updated:abc-123" {
		t.Fatalf("POST good CSRF = %d %q", goodCSRFResp.Code, goodCSRFResp.Body.String())
	}
}

func TestWebRouterMultipartLimitsAndCSRFOrder(t *testing.T) {
	server, cookie, csrf := testRouterServer(t)
	router := newTestWebRouter(server).
		Post("/plain", func(w http.ResponseWriter, _ *http.Request, _ session) {
			w.WriteHeader(http.StatusOK)
		}).
		PostMultipart("/upload", 512, func(w http.ResponseWriter, req *http.Request, _ session) {
			if req.MultipartForm == nil {
				t.Error("expected parsed multipart form")
			}
			w.WriteHeader(http.StatusCreated)
		})

	makeMultipart := func(path, token string, payload []byte) *http.Request {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		_ = writer.WriteField("csrf", token)
		part, _ := writer.CreateFormFile("file", "doc.txt")
		_, _ = part.Write(payload)
		_ = writer.Close()
		req := httptest.NewRequest(http.MethodPost, path, &body)
		req.Header.Set("Content-Type", writer.FormDataContentType())
		req.AddCookie(cookie)
		return req
	}

	// Multipart POST to a non-multipart route is rejected as 400.
	plainResp := httptest.NewRecorder()
	router.ServeHTTP(plainResp, makeMultipart("/plain", csrf, []byte("hello")))
	if plainResp.Code != http.StatusBadRequest {
		t.Fatalf("multipart to Post = %d, want 400", plainResp.Code)
	}

	// Oversized multipart POST fails with 413 before CSRF check.
	bigResp := httptest.NewRecorder()
	router.ServeHTTP(bigResp, makeMultipart("/upload", "wrong-csrf", bytes.Repeat([]byte("a"), 1024)))
	if bigResp.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized multipart = %d, want 413", bigResp.Code)
	}

	// Valid-sized multipart POST with bad CSRF fails with 403.
	csrfResp := httptest.NewRecorder()
	router.ServeHTTP(csrfResp, makeMultipart("/upload", "wrong-csrf", []byte("ok")))
	if csrfResp.Code != http.StatusForbidden {
		t.Fatalf("multipart bad CSRF = %d, want 403", csrfResp.Code)
	}

	// Valid-sized multipart POST with good CSRF succeeds.
	okResp := httptest.NewRecorder()
	router.ServeHTTP(okResp, makeMultipart("/upload", csrf, []byte("ok")))
	if okResp.Code != http.StatusCreated {
		t.Fatalf("multipart valid = %d, want 201", okResp.Code)
	}
}

func TestWebRouterHeadDoesNotEnterPostMutationBranch(t *testing.T) {
	server, cookie, _ := testRouterServer(t)
	mutated := false
	dualHandler := func(w http.ResponseWriter, req *http.Request, _ session) {
		if req.Method == http.MethodGet {
			w.WriteHeader(http.StatusOK)
			return
		}
		mutated = true
		w.WriteHeader(http.StatusSeeOther)
	}
	router := newTestWebRouter(server).
		Get("/readonly", func(w http.ResponseWriter, _ *http.Request, _ session) {
			w.WriteHeader(http.StatusOK)
		}).
		Get("/action/{id}", dualHandler).
		Post("/action/{id}", dualHandler)

	// HEAD on dual GET/POST route must return 405 with Allow: GET, POST and never mutate.
	headAction := httptest.NewRequest(http.MethodHead, "/action/123", nil)
	headAction.AddCookie(cookie)
	headActionResp := httptest.NewRecorder()
	router.ServeHTTP(headActionResp, headAction)
	if headActionResp.Code != http.StatusMethodNotAllowed || headActionResp.Header().Get("Allow") != "GET, POST" {
		t.Fatalf("HEAD /action/123 = %d Allow=%q", headActionResp.Code, headActionResp.Header().Get("Allow"))
	}
	if mutated {
		t.Fatal("HEAD request entered POST mutation branch")
	}

	// HEAD on GET-only route returns 405 with Allow: GET.
	headReadOnly := httptest.NewRequest(http.MethodHead, "/readonly", nil)
	headReadOnly.AddCookie(cookie)
	headReadOnlyResp := httptest.NewRecorder()
	router.ServeHTTP(headReadOnlyResp, headReadOnly)
	if headReadOnlyResp.Code != http.StatusMethodNotAllowed || headReadOnlyResp.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("HEAD /readonly = %d Allow=%q", headReadOnlyResp.Code, headReadOnlyResp.Header().Get("Allow"))
	}
}

func TestWebRouterMiddlewareOrderingAndGroupScoping(t *testing.T) {
	server, _, _ := testRouterServer(t)
	var trace []string
	record := func(label string) middleware {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				trace = append(trace, label)
				next.ServeHTTP(w, r)
			})
		}
	}

	router := newWebRouter(server).
		Use(record("root-1"), record("root-2")).
		Get("/public", func(w http.ResponseWriter, _ *http.Request, _ session) {
			trace = append(trace, "public")
			w.WriteHeader(http.StatusOK)
		}).
		Group("/admin", func(r *webRouter) {
			r.Use(record("admin")).
				Get("/panel", func(w http.ResponseWriter, _ *http.Request, _ session) {
					trace = append(trace, "panel")
					w.WriteHeader(http.StatusOK)
				}).
				Group("/nested", func(r *webRouter) {
					r.Use(record("nested")).
						Get("/leaf", func(w http.ResponseWriter, _ *http.Request, _ session) {
							trace = append(trace, "leaf")
							w.WriteHeader(http.StatusOK)
						})
				})
		})

	trace = nil
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/public", nil))
	if got := strings.Join(trace, ">"); got != "root-1>root-2>public" {
		t.Fatalf("/public trace = %q, want root-1>root-2>public", got)
	}

	trace = nil
	resp = httptest.NewRecorder()
	router.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/admin/panel", nil))
	if got := strings.Join(trace, ">"); got != "root-1>root-2>admin>panel" {
		t.Fatalf("/admin/panel trace = %q, want root-1>root-2>admin>panel", got)
	}

	trace = nil
	resp = httptest.NewRecorder()
	router.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/admin/nested/leaf", nil))
	if got := strings.Join(trace, ">"); got != "root-1>root-2>admin>nested>leaf" {
		t.Fatalf("/admin/nested/leaf trace = %q, want root-1>root-2>admin>nested>leaf", got)
	}
}

func decodeErrorJSON(t *testing.T, resp *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if ct := resp.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	var body map[string]any
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode JSON %q: %v", resp.Body.String(), err)
	}
	errObj, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("missing error object in %+v", body)
	}
	return errObj
}

func TestAPIRouterAuthErrorsPathValueAndHead(t *testing.T) {
	auth := NewDemoAuth(map[string]party.Actor{
		"valid-token": {UserID: "user-1", CompanyID: "company-1", Role: party.RoleOwner},
	})
	server, err := New(nil, auth)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	headCalled := false
	router := newAPIRouter("/api/v1").
		Use(server.requireAPIAuth).
		Mount(func(r *apiRouter) {
			r.Group("/widgets", func(r *apiRouter) {
				r.Get("", func(w http.ResponseWriter, _ *http.Request, actor party.Actor) {
					headCalled = true
					writeJSON(w, http.StatusOK, map[string]any{"user": actor.UserID, "agent": actor.AgentID})
				}).Post("", func(w http.ResponseWriter, _ *http.Request, _ party.Actor) {
					w.WriteHeader(http.StatusCreated)
				}).Get("/{id}", func(w http.ResponseWriter, req *http.Request, _ party.Actor) {
					headCalled = true
					writeJSON(w, http.StatusOK, map[string]any{"id": req.PathValue("id")})
				}).Patch("/{id}", func(w http.ResponseWriter, req *http.Request, _ party.Actor) {
					writeJSON(w, http.StatusOK, map[string]any{"patched": req.PathValue("id")})
				}).Put("/{id}/link", func(w http.ResponseWriter, req *http.Request, _ party.Actor) {
					writeJSON(w, http.StatusOK, map[string]any{"linked": req.PathValue("id")})
				})
			})
		})

	// Missing bearer token returns JSON 401 authentication_required (including on unknown paths).
	for _, path := range []string{"/api/v1/widgets", "/api/v1/nope"} {
		unauth := httptest.NewRecorder()
		router.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, path, nil))
		if unauth.Code != http.StatusUnauthorized || decodeErrorJSON(t, unauth)["code"] != "authentication_required" {
			t.Fatalf("unauth GET %s = %d %s", path, unauth.Code, unauth.Body.String())
		}
	}

	// Valid bearer token forwards actor and trimmed X-Agent-ID.
	okReq := httptest.NewRequest(http.MethodGet, "/api/v1/widgets", nil)
	okReq.Header.Set("Authorization", "Bearer valid-token")
	okReq.Header.Set("X-Agent-ID", "  agent-42  ")
	okResp := httptest.NewRecorder()
	router.ServeHTTP(okResp, okReq)
	if okResp.Code != http.StatusOK || !strings.Contains(okResp.Body.String(), `"agent":"agent-42"`) {
		t.Fatalf("GET /api/v1/widgets = %d %s", okResp.Code, okResp.Body.String())
	}

	// PathValue works across Get, Patch, and Put.
	for _, tc := range []struct {
		method, path, want string
	}{
		{http.MethodGet, "/api/v1/widgets/w-7", `"id":"w-7"`},
		{http.MethodPatch, "/api/v1/widgets/w-7", `"patched":"w-7"`},
		{http.MethodPut, "/api/v1/widgets/w-7/link", `"linked":"w-7"`},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set("Authorization", "Bearer valid-token")
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), tc.want) {
			t.Fatalf("%s %s = %d %s", tc.method, tc.path, resp.Code, resp.Body.String())
		}
	}

	// Unknown paths and trailing-slash API paths return JSON 404 not_found.
	for _, path := range []string{"/api/v1/unknown/path", "/api/v1/widgets/"} {
		notFoundReq := httptest.NewRequest(http.MethodGet, path, nil)
		notFoundReq.Header.Set("Authorization", "Bearer valid-token")
		notFoundResp := httptest.NewRecorder()
		router.ServeHTTP(notFoundResp, notFoundReq)
		if notFoundResp.Code != http.StatusNotFound {
			t.Fatalf("GET %s = %d %s", path, notFoundResp.Code, notFoundResp.Body.String())
		}
		errObj := decodeErrorJSON(t, notFoundResp)
		if errObj["code"] != "not_found" || errObj["message"] != "API endpoint not found." {
			t.Fatalf("GET %s error = %+v", path, errObj)
		}
	}

	// Wrong method returns JSON 405 method_not_allowed with Allow omitting HEAD.
	wrongMethodReq := httptest.NewRequest(http.MethodDelete, "/api/v1/widgets/w-7", nil)
	wrongMethodReq.Header.Set("Authorization", "Bearer valid-token")
	wrongMethodResp := httptest.NewRecorder()
	router.ServeHTTP(wrongMethodResp, wrongMethodReq)
	if wrongMethodResp.Code != http.StatusMethodNotAllowed || wrongMethodResp.Header().Get("Allow") != "GET, PATCH" {
		t.Fatalf("DELETE /api/v1/widgets/w-7 = %d Allow=%q %s", wrongMethodResp.Code, wrongMethodResp.Header().Get("Allow"), wrongMethodResp.Body.String())
	}
	if decodeErrorJSON(t, wrongMethodResp)["code"] != "method_not_allowed" {
		t.Fatalf("wrong method error = %s", wrongMethodResp.Body.String())
	}

	// HEAD returns JSON 405 with Allow omitting HEAD and never invokes the GET handler.
	headCalled = false
	headReq := httptest.NewRequest(http.MethodHead, "/api/v1/widgets", nil)
	headReq.Header.Set("Authorization", "Bearer valid-token")
	headResp := httptest.NewRecorder()
	router.ServeHTTP(headResp, headReq)
	if headResp.Code != http.StatusMethodNotAllowed || headResp.Header().Get("Allow") != "GET, POST" {
		t.Fatalf("HEAD /api/v1/widgets = %d Allow=%q %s", headResp.Code, headResp.Header().Get("Allow"), headResp.Body.String())
	}
	if headCalled {
		t.Fatal("HEAD invoked GET handler")
	}
	if decodeErrorJSON(t, headResp)["code"] != "method_not_allowed" {
		t.Fatalf("HEAD error = %s", headResp.Body.String())
	}
}

func TestAPIRouterGroupUseAndSubrouterIsolation(t *testing.T) {
	var trace []string
	record := func(label string) middleware {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				trace = append(trace, label)
				next.ServeHTTP(w, r)
			})
		}
	}

	subHeadCalled := false
	router := newAPIRouter("/api/v1").
		Use(record("root")).
		Group("/payments", func(r *apiRouter) {
			r.Use(record("payments")).
				Get("/{id}/attachments", func(w http.ResponseWriter, req *http.Request, _ party.Actor) {
					trace = append(trace, "out-attach:"+req.PathValue("id"))
					w.WriteHeader(http.StatusOK)
				})
		}).
		Subrouter("/payments/incoming", func(r *apiRouter) {
			r.Use(record("incoming")).
				Get("/{id}", func(w http.ResponseWriter, req *http.Request, _ party.Actor) {
					subHeadCalled = true
					trace = append(trace, "in-get:"+req.PathValue("id"))
					w.WriteHeader(http.StatusOK)
				}).
				Get("/{id}/attachments", func(w http.ResponseWriter, req *http.Request, _ party.Actor) {
					subHeadCalled = true
					trace = append(trace, "in-attach:"+req.PathValue("id"))
					w.WriteHeader(http.StatusOK)
				}).
				Post("/{id}/attachments", func(w http.ResponseWriter, _ *http.Request, _ party.Actor) {
					w.WriteHeader(http.StatusCreated)
				})
		})

	for _, tc := range []struct {
		path, want string
	}{
		{"/api/v1/payments/p-1/attachments", "root>payments>out-attach:p-1"},
		{"/api/v1/payments/incoming/in-1", "root>incoming>in-get:in-1"},
		{"/api/v1/payments/incoming/in-1/attachments", "root>incoming>in-attach:in-1"},
	} {
		trace = nil
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if resp.Code != http.StatusOK || strings.Join(trace, ">") != tc.want {
			t.Fatalf("GET %s = %d trace=%q, want %q", tc.path, resp.Code, strings.Join(trace, ">"), tc.want)
		}
	}

	// Unknown sub-path inside a Subrouter returns JSON 404 not_found.
	subNotFound := httptest.NewRecorder()
	router.ServeHTTP(subNotFound, httptest.NewRequest(http.MethodGet, "/api/v1/payments/incoming/in-1/unknown", nil))
	if subNotFound.Code != http.StatusNotFound || decodeErrorJSON(t, subNotFound)["code"] != "not_found" {
		t.Fatalf("subrouter unknown path = %d %s", subNotFound.Code, subNotFound.Body.String())
	}

	// Wrong HTTP method inside a Subrouter returns JSON 405 method_not_allowed with Allow omitting HEAD.
	for _, tc := range []struct {
		method, path, wantAllow string
	}{
		{http.MethodPost, "/api/v1/payments/incoming/in-1", "GET"},
		{http.MethodDelete, "/api/v1/payments/incoming/in-1/attachments", "GET, POST"},
	} {
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, httptest.NewRequest(tc.method, tc.path, nil))
		if resp.Code != http.StatusMethodNotAllowed || resp.Header().Get("Allow") != tc.wantAllow {
			t.Fatalf("%s %s = %d Allow=%q %s", tc.method, tc.path, resp.Code, resp.Header().Get("Allow"), resp.Body.String())
		}
		if decodeErrorJSON(t, resp)["code"] != "method_not_allowed" {
			t.Fatalf("%s %s error = %s", tc.method, tc.path, resp.Body.String())
		}
	}

	// HEAD on GET routes inside a Subrouter returns JSON 405 with Allow omitting HEAD and never invokes the handler.
	for _, tc := range []struct {
		path, wantAllow string
	}{
		{"/api/v1/payments/incoming/in-1", "GET"},
		{"/api/v1/payments/incoming/in-1/attachments", "GET, POST"},
	} {
		subHeadCalled = false
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, httptest.NewRequest(http.MethodHead, tc.path, nil))
		if resp.Code != http.StatusMethodNotAllowed || resp.Header().Get("Allow") != tc.wantAllow {
			t.Fatalf("HEAD %s = %d Allow=%q %s", tc.path, resp.Code, resp.Header().Get("Allow"), resp.Body.String())
		}
		if subHeadCalled {
			t.Fatalf("HEAD %s invoked GET handler", tc.path)
		}
		if decodeErrorJSON(t, resp)["code"] != "method_not_allowed" {
			t.Fatalf("HEAD %s error = %s", tc.path, resp.Body.String())
		}
	}
}
