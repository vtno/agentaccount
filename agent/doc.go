// Package agent implements the JSON-first agent CLI as a thin HTTP client
// targeting the /api/v1 endpoints of a running agentaccount server.
//
// Entry point: NewCLI(baseURL, token, stdout, stderr) -> *CLI.
//
// Boundary: never opens SQLite directly; shares all business rules and
// authorization with the web UI through the HTTP API.
package agent
