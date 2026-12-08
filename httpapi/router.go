package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"agentaccount/document"
)

type webHandler func(http.ResponseWriter, *http.Request, session)

type webSessionKey struct{}

type webRouter struct {
	server  *Server
	mux     *http.ServeMux
	prefix  string
	hasPost map[string]bool
}

func newWebRouter(s *Server) *webRouter {
	return &webRouter{server: s, mux: http.NewServeMux(), hasPost: map[string]bool{}}
}

func (r *webRouter) Use(fn func(*webRouter)) *webRouter {
	fn(r)
	return r
}

func (r *webRouter) Group(prefix string, fn func(*webRouter)) *webRouter {
	fn(&webRouter{server: r.server, mux: r.mux, prefix: r.prefix + prefix, hasPost: r.hasPost})
	return r
}

func (r *webRouter) Get(path string, fn webHandler) *webRouter {
	fullPath := r.prefix + path
	r.mux.HandleFunc("GET "+fullPath, func(w http.ResponseWriter, req *http.Request) {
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
	r.mux.HandleFunc("POST "+fullPath, func(w http.ResponseWriter, req *http.Request) {
		current := webSessionFrom(req)
		if isMultipartForm(req) {
			r.server.webError(w, req, current, errInvalidMultipart)
			return
		}
		if !r.server.validCSRF(req, current) {
			http.Error(w, "The form expired. Return to the record and try again.", http.StatusForbidden)
			return
		}
		fn(w, req, current)
	})
	return r
}

func (r *webRouter) PostMultipart(path string, maxBytes int64, fn webHandler) *webRouter {
	fullPath := r.prefix + path
	r.hasPost[fullPath] = true
	r.mux.HandleFunc("POST "+fullPath, func(w http.ResponseWriter, req *http.Request) {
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
		if !r.server.validCSRF(req, current) {
			http.Error(w, "The form expired. Return to the record and try again.", http.StatusForbidden)
			return
		}
		fn(w, req, current)
	})
	return r
}

func (r *webRouter) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.URL.Path == "/" {
		http.Redirect(w, req, "/expenses", http.StatusSeeOther)
		return
	}
	current, ok := r.server.browserSession(req)
	if !ok {
		http.Redirect(w, req, "/login?next="+req.URL.RequestURI(), http.StatusSeeOther)
		return
	}
	req = req.WithContext(context.WithValue(req.Context(), webSessionKey{}, current))
	if len(req.URL.Path) > 1 && strings.HasSuffix(req.URL.Path, "/") {
		u := *req.URL
		u.Path = strings.TrimSuffix(u.Path, "/")
		u.RawPath = strings.TrimSuffix(u.RawPath, "/")
		req.URL = &u
	}
	r.mux.ServeHTTP(stripHeadAllowWriter{w}, req)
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
