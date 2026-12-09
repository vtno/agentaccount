package httpapi

import (
	"bytes"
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
