package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDashboardCLIGetQueryHeadersAndErrors(t *testing.T) {
	var method, uri string
	var header http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, uri, header = r.Method, r.URL.RequestURI(), r.Header.Clone()
		if r.URL.Query().Get("from") == "bad" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"code":"validation_failed","message":"period_start must be YYYY-MM-DD"}}`)
			return
		}
		if r.Header.Get("Authorization") == "Bearer denied" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":"permission_denied","message":"denied"}}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{\"dashboard\":{\"metadata\":{\"company_id\":\"company-th\"}},\"web_url\":\"/overview\"}\n")
	}))
	defer server.Close()

	var stdout, stderr strings.Builder
	cli := CLI{BaseURL: server.URL, Token: "owner-secret", AgentID: "dash-agent", Stdout: &stdout, Stderr: &stderr}
	code := cli.Run(context.Background(), []string{
		"dashboard", "get",
		"--from", "2026-11-01",
		"--to", "2026-11-30",
		"--date-basis", "tax_date",
		"--time-zone", "Asia/Bangkok",
		"--output", "json",
	})
	if code != 0 || stderr.String() != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr.String())
	}
	if method != http.MethodGet ||
		uri != "/api/v1/dashboard?date_basis=tax_date&from=2026-11-01&time_zone=Asia%2FBangkok&to=2026-11-30" ||
		header.Get("Authorization") != "Bearer owner-secret" ||
		header.Get("X-Agent-ID") != "dash-agent" {
		t.Fatalf("request = %s %s headers=%+v", method, uri, header)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(stdout.String()), &decoded); err != nil || decoded["web_url"] != "/overview" {
		t.Fatalf("stdout=%q err=%v", stdout.String(), err)
	}

	// Default invocation without flags calls bare /api/v1/dashboard.
	stdout.Reset()
	stderr.Reset()
	if code := cli.Run(context.Background(), []string{"dashboard", "get"}); code != 0 || uri != "/api/v1/dashboard" {
		t.Fatalf("default call code=%d uri=%q stderr=%q", code, uri, stderr.String())
	}

	// Bad server validation maps to exit code 2, forbidden to 3, invalid args to 2.
	for _, tc := range []struct {
		name  string
		token string
		args  []string
		want  int
	}{
		{name: "bad server query", token: "owner-secret", args: []string{"dashboard", "get", "--from", "bad"}, want: 2},
		{name: "permission denied", token: "denied", args: []string{"dashboard", "get"}, want: 3},
		{name: "missing token", token: "", args: []string{"dashboard", "get"}, want: 3},
		{name: "unknown subcommand", token: "owner-secret", args: []string{"dashboard", "list"}, want: 2},
		{name: "extra arg", token: "owner-secret", args: []string{"dashboard", "get", "extra"}, want: 2},
		{name: "unsupported output", token: "owner-secret", args: []string{"dashboard", "get", "--output", "csv"}, want: 2},
	} {
		stdout.Reset()
		stderr.Reset()
		cli.Token = tc.token
		if got := cli.Run(context.Background(), tc.args); got != tc.want {
			t.Fatalf("%s code=%d want=%d stderr=%q", tc.name, got, tc.want, stderr.String())
		}
	}
}
