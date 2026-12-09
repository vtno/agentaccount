package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"agentaccount/document"
	"agentaccount/party"
)

type middleware func(http.Handler) http.Handler

type webHandler func(http.ResponseWriter, *http.Request, session)

type apiHandler func(http.ResponseWriter, *http.Request, party.Actor)

type webSessionKey struct{}

type apiActorKey struct{}

type apiSubrouter struct {
	prefix string
	router *apiRouter
}

type apiRouter struct {
	mux        *http.ServeMux
	prefix     string
	methods    map[string][]string
	subrouters *[]apiSubrouter
	routerMW   []middleware
	groupMW    []middleware
	isGroup    bool
}

func newAPIRouter(prefix string) *apiRouter {
	subs := []apiSubrouter{}
	return &apiRouter{
		mux:        http.NewServeMux(),
		prefix:     prefix,
		methods:    map[string][]string{},
		subrouters: &subs,
	}
}

func (r *apiRouter) Use(mw ...middleware) *apiRouter {
	if r.isGroup {
		r.groupMW = append(r.groupMW, mw...)
	} else {
		r.routerMW = append(r.routerMW, mw...)
	}
	return r
}

func (r *apiRouter) Mount(fn func(*apiRouter)) *apiRouter {
	fn(r)
	return r
}

func (r *apiRouter) Group(prefix string, fn func(*apiRouter)) *apiRouter {
	fn(&apiRouter{
		mux:        r.mux,
		prefix:     r.prefix + prefix,
		methods:    r.methods,
		subrouters: r.subrouters,
		groupMW:    slices.Clone(r.groupMW),
		isGroup:    true,
	})
	return r
}

func (r *apiRouter) Subrouter(prefix string, fn func(*apiRouter)) *apiRouter {
	fullPrefix := r.prefix + prefix
	sub := newAPIRouter(fullPrefix)
	sub.groupMW = slices.Clone(r.groupMW)
	sub.isGroup = true
	fn(sub)
	*r.subrouters = append(*r.subrouters, apiSubrouter{prefix: fullPrefix, router: sub})
	return r
}

func (r *apiRouter) handle(method, path string, fn apiHandler) *apiRouter {
	fullPath := r.prefix + path
	if !slices.Contains(r.methods[fullPath], method) {
		r.methods[fullPath] = append(r.methods[fullPath], method)
	}
	handler := chainMiddleware(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		fn(w, req, apiActorFrom(req))
	}), r.groupMW...)
	if method == http.MethodGet {
		inner := handler
		handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.Method != http.MethodGet {
				w.Header().Set("Allow", r.allowHeader(fullPath))
				writeError(w, req, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
				return
			}
			inner.ServeHTTP(w, req)
		})
	}
	r.mux.Handle(method+" "+fullPath, handler)
	return r
}

func (r *apiRouter) allowHeader(fullPath string) string {
	allowed := slices.Clone(r.methods[fullPath])
	slices.Sort(allowed)
	return strings.Join(allowed, ", ")
}

func (r *apiRouter) Get(path string, fn apiHandler) *apiRouter {
	return r.handle(http.MethodGet, path, fn)
}

func (r *apiRouter) Post(path string, fn apiHandler) *apiRouter {
	return r.handle(http.MethodPost, path, fn)
}

func (r *apiRouter) Put(path string, fn apiHandler) *apiRouter {
	return r.handle(http.MethodPut, path, fn)
}

func (r *apiRouter) Patch(path string, fn apiHandler) *apiRouter {
	return r.handle(http.MethodPatch, path, fn)
}

func (r *apiRouter) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	chainMiddleware(http.HandlerFunc(r.dispatch), r.routerMW...).ServeHTTP(w, req)
}

func (r *apiRouter) dispatch(w http.ResponseWriter, req *http.Request) {
	for _, sub := range *r.subrouters {
		if req.URL.Path == sub.prefix || strings.HasPrefix(req.URL.Path, sub.prefix+"/") {
			sub.router.dispatch(w, req)
			return
		}
	}
	h, pattern := r.mux.Handler(req)
	if pattern != "" {
		r.mux.ServeHTTP(w, req)
		return
	}
	probe := &muxFallbackProbe{header: make(http.Header)}
	h.ServeHTTP(probe, req)
	if probe.code == http.StatusMethodNotAllowed {
		if allow := stripHeadFromAllow(probe.header.Get("Allow")); allow != "" {
			w.Header().Set("Allow", allow)
		}
		writeError(w, req, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
		return
	}
	writeError(w, req, http.StatusNotFound, "not_found", "API endpoint not found.", nil)
}

type webRouter struct {
	server   *Server
	mux      *http.ServeMux
	prefix   string
	hasPost  map[string]bool
	routerMW []middleware
	groupMW  []middleware
	isGroup  bool
}

func newWebRouter(s *Server) *webRouter {
	return &webRouter{server: s, mux: http.NewServeMux(), hasPost: map[string]bool{}}
}

func (r *webRouter) Use(mw ...middleware) *webRouter {
	if r.isGroup {
		r.groupMW = append(r.groupMW, mw...)
	} else {
		r.routerMW = append(r.routerMW, mw...)
	}
	return r
}

func (r *webRouter) Mount(fn func(*webRouter)) *webRouter {
	fn(r)
	return r
}

func (r *webRouter) Group(prefix string, fn func(*webRouter)) *webRouter {
	fn(&webRouter{
		server:  r.server,
		mux:     r.mux,
		prefix:  r.prefix + prefix,
		hasPost: r.hasPost,
		groupMW: slices.Clone(r.groupMW),
		isGroup: true,
	})
	return r
}

func (r *webRouter) handle(pattern string, fn http.HandlerFunc) {
	r.mux.Handle(pattern, chainMiddleware(fn, r.groupMW...))
}

func (r *webRouter) Get(path string, fn webHandler) *webRouter {
	fullPath := r.prefix + path
	r.handle("GET "+fullPath, func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet {
			allow := http.MethodGet
			if r.hasPost[fullPath] {
				allow = "GET, POST"
			}
			w.Header().Set("Allow", allow)
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		fn(w, req, webSessionFrom(req))
	})
	return r
}

func (r *webRouter) Post(path string, fn webHandler) *webRouter {
	fullPath := r.prefix + path
	r.hasPost[fullPath] = true
	guarded := r.server.requireCSRF(fn)
	r.handle("POST "+fullPath, func(w http.ResponseWriter, req *http.Request) {
		current := webSessionFrom(req)
		if isMultipartForm(req) {
			r.server.webError(w, req, current, errInvalidMultipart)
			return
		}
		guarded(w, req, current)
	})
	return r
}

func (r *webRouter) PostMultipart(path string, maxBytes int64, fn webHandler) *webRouter {
	fullPath := r.prefix + path
	r.hasPost[fullPath] = true
	guarded := r.server.requireCSRF(fn)
	r.handle("POST "+fullPath, func(w http.ResponseWriter, req *http.Request) {
		current := webSessionFrom(req)
		if isMultipartForm(req) {
			req.Body = http.MaxBytesReader(w, req.Body, maxBytes)
			if err := req.ParseMultipartForm(64 << 10); err != nil {
				var maxBytesError *http.MaxBytesError
				if errors.As(err, &maxBytesError) {
					r.server.webError(w, req, current, document.ErrFileTooLarge)
					return
				}
				r.server.webError(w, req, current, errInvalidMultipart)
				return
			}
			if req.MultipartForm != nil {
				defer req.MultipartForm.RemoveAll()
			}
		}
		guarded(w, req, current)
	})
	return r
}

func (r *webRouter) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	chainMiddleware(r.mux, r.routerMW...).ServeHTTP(w, req)
}

func chainMiddleware(h http.Handler, mws ...middleware) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

func redirectRoot(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/expenses", http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireWebSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current, ok := s.browserSession(r)
		if !ok {
			http.Redirect(w, r, "/login?next="+r.URL.RequestURI(), http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), webSessionKey{}, current)))
	})
}

func normalizeTrailingSlash(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.URL.Path) > 1 && strings.HasSuffix(r.URL.Path, "/") {
			u := *r.URL
			u.Path = strings.TrimSuffix(u.Path, "/")
			u.RawPath = strings.TrimSuffix(u.RawPath, "/")
			req := *r
			req.URL = &u
			r = &req
		}
		next.ServeHTTP(w, r)
	})
}

func stripHeadAllow(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(stripHeadAllowWriter{w}, r)
	})
}

func (s *Server) requireCSRF(next webHandler) webHandler {
	return func(w http.ResponseWriter, r *http.Request, current session) {
		if !s.validCSRF(r, current) {
			http.Error(w, "The form expired. Return to the record and try again.", http.StatusForbidden)
			return
		}
		next(w, r, current)
	}
}

func (s *Server) requireAPIAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.auth == nil {
			writeError(w, r, http.StatusUnauthorized, "authentication_required", "A valid bearer token is required.", nil)
			return
		}
		actor, ok := s.auth.Actor(bearerToken(r.Header.Get("Authorization")))
		if !ok {
			writeError(w, r, http.StatusUnauthorized, "authentication_required", "A valid bearer token is required.", nil)
			return
		}
		actor.AgentID = strings.TrimSpace(r.Header.Get("X-Agent-ID"))
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), apiActorKey{}, actor)))
	})
}

func apiActorFrom(r *http.Request) party.Actor {
	actor, _ := r.Context().Value(apiActorKey{}).(party.Actor)
	return actor
}

func webSessionFrom(r *http.Request) session {
	current, _ := r.Context().Value(webSessionKey{}).(session)
	return current
}

func isMultipartForm(r *http.Request) bool {
	return strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data")
}

type stripHeadAllowWriter struct {
	http.ResponseWriter
}

func (w stripHeadAllowWriter) WriteHeader(code int) {
	if code == http.StatusMethodNotAllowed {
		if allow := w.Header().Get("Allow"); allow != "" {
			w.Header().Set("Allow", stripHeadFromAllow(allow))
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

func stripHeadFromAllow(allow string) string {
	parts := strings.Split(allow, ",")
	filtered := make([]string, 0, len(parts))
	for _, part := range parts {
		if method := strings.TrimSpace(part); method != "" && method != http.MethodHead {
			filtered = append(filtered, method)
		}
	}
	return strings.Join(filtered, ", ")
}

type muxFallbackProbe struct {
	header http.Header
	code   int
}

func (p *muxFallbackProbe) Header() http.Header         { return p.header }
func (p *muxFallbackProbe) Write(b []byte) (int, error) { return len(b), nil }
func (p *muxFallbackProbe) WriteHeader(code int) {
	if p.code == 0 {
		p.code = code
	}
}

func (w stripHeadAllowWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
