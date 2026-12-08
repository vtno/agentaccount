// Package httpapi is the HTTP transport adapter serving both the JSON API
// (/api/v1/...) and the server-rendered HTML/htmx web UI, plus embedded static
// assets (templates/*.html, static/css/**, static/app.js, vendored htmx, fonts).
//
// Entry point: NewServer(services, auth) -> *Server, then Server.Handler().
//
// Boundary: handles HTTP parsing, CSRF, auth, and template/JSON rendering only;
// never implements financial calculations independently of accounting/domain
// packages.
package httpapi
