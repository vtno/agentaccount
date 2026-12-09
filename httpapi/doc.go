// Package httpapi is the HTTP transport adapter serving both the JSON API
// (/api/v1/...) and the server-rendered HTML/htmx web UI, plus embedded static
// assets (templates/*.html, static/css/**, static/app.js, vendored htmx, fonts).
//
// Entry point: NewServer(services, auth) -> *Server, then Server.Handler().
//
// Routing & views:
//   - webRouter and apiRouter (router.go) compose middleware via .Use(...),
//     mount per-feature route modules via .Mount(...), and scope prefixes via
//     .Group(...) / .Subrouter(...). Each route maps to a single dedicated
//     handler using r.PathValue(...) (no internal r.Method dispatch).
//   - Web templates receive focused per-feature page structs defined alongside
//     each *_web.go file, embedding basePage (web.go).
//
// Boundary: handles HTTP parsing, CSRF, auth, and template/JSON rendering only;
// never implements financial calculations independently of accounting/domain
// packages.
package httpapi
