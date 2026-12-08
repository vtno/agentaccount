package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"agentaccount/document"
)

type middleware func(http.Handler) http.Handler

type webHandler func(http.ResponseWriter, *http.Request, session)

type webMiddleware func(webHandler) webHandler

type webSessionKey struct{}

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
			parts := strings.Split(allow, ",")
			filtered := make([]string, 0, len(parts))
			for _, part := range parts {
				if method := strings.TrimSpace(part); method != "" && method != http.MethodHead {
					filtered = append(filtered, method)
				}
			}
			w.Header().Set("Allow", strings.Join(filtered, ", "))
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w stripHeadAllowWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
