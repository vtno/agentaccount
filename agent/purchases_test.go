package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPurchaseCLIRequests(t *testing.T) {
	const responseJSON = "{\"purchase_order\":{\"id\":\"po-test\"}}\n"
	tests := []struct {
		name           string
		args           []string
		fileInput      string
		stdin          string
		method         string
		path           string
		query          url.Values
		body           string
		idempotencyKey string
	}{
		{
			name: "create from file", args: []string{"purchase", "create", "--input", "$INPUT"},
			fileInput: `{"buyer":"Fictional buyer","lines":[]}`, method: http.MethodPost, path: "/api/v1/purchase-orders",
			body: `{"buyer":"Fictional buyer","lines":[]}`,
		},
		{
			name: "update injects flag version", args: []string{"purchase", "update", "po/1", "--version", "2", "--input", "$INPUT", "--idempotency-key", "update-key"},
			fileInput: `{"expected_version":999,"buyer":"Updated","quantity":1.25}`, method: http.MethodPatch, path: "/api/v1/purchase-orders/po%2F1",
			body: `{"expected_version":2,"buyer":"Updated","quantity":1.25}`, idempotencyKey: "update-key",
		},
		{
			name: "list maps all filters", args: []string{"purchase", "list", "--status", "issued", "--query", "PO reference", "--party", "sup-1", "--project", "Office", "--from", "2026-11-01", "--to", "2026-11-30", "--sort", "supplier_asc", "--page", "2", "--page-size", "5"},
			method: http.MethodGet, path: "/api/v1/purchase-orders",
			query: url.Values{"status": {"issued"}, "q": {"PO reference"}, "party": {"sup-1"}, "project": {"Office"}, "from": {"2026-11-01"}, "to": {"2026-11-30"}, "sort": {"supplier_asc"}, "page": {"2"}, "page_size": {"5"}},
		},
		{name: "get", args: []string{"purchase", "get", "po-1", "--output", "json"}, method: http.MethodGet, path: "/api/v1/purchase-orders/po-1"},
		{
			name: "issue", args: []string{"purchase", "issue", "po-1", "--version", "2", "--number", "PO-001", "--reason", "Approved order", "--idempotency-key", "issue-key"},
			method: http.MethodPost, path: "/api/v1/purchase-orders/po-1/issue", body: `{"expected_version":2,"number":"PO-001","reason":"Approved order"}`, idempotencyKey: "issue-key",
		},
		{
			name: "close", args: []string{"purchase", "close", "po-1", "--version", "4", "--reason", "Receiving complete", "--idempotency-key", "close-key"},
			method: http.MethodPost, path: "/api/v1/purchase-orders/po-1/close", body: `{"expected_version":4,"reason":"Receiving complete"}`, idempotencyKey: "close-key",
		},
		{
			name: "void", args: []string{"purchase", "void", "po-1", "--version", "2", "--reason", "Supplier cancelled", "--idempotency-key", "void-key"},
			method: http.MethodPost, path: "/api/v1/purchase-orders/po-1/void", body: `{"expected_version":2,"reason":"Supplier cancelled"}`, idempotencyKey: "void-key",
		},
		{
			name: "receive from stdin injects flag version", args: []string{"purchase", "receive", "po-1", "--version", "4", "--input", "-", "--idempotency-key", "receive-key"},
			stdin:  `{"expected_version":999,"receipt_date":"2026-11-15","warehouse":"Bangkok","note":"Partial","lines":[{"line_number":1,"quantity":"0.75"}]}`,
			method: http.MethodPost, path: "/api/v1/purchase-orders/po-1/receipts",
			body: `{"expected_version":4,"receipt_date":"2026-11-15","warehouse":"Bangkok","note":"Partial","lines":[{"line_number":1,"quantity":"0.75"}]}`, idempotencyKey: "receive-key",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			args := append([]string(nil), test.args...)
			if test.fileInput != "" {
				path := filepath.Join(t.TempDir(), "input.json")
				if err := os.WriteFile(path, []byte(test.fileInput), 0o600); err != nil {
					t.Fatal(err)
				}
				for i := range args {
					if args[i] == "$INPUT" {
						args[i] = path
					}
				}
			}
			var method, requestURI, requestBody string
			var header http.Header
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				method, requestURI = r.Method, r.URL.RequestURI()
				header = r.Header.Clone()
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				requestBody = string(body)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, responseJSON)
			}))
			defer server.Close()
			var stdout, stderr strings.Builder
			cli := CLI{BaseURL: server.URL, Token: "secret", AgentID: "agent-cli", Stdin: strings.NewReader(test.stdin), Stdout: &stdout, Stderr: &stderr}
			if code := cli.Run(context.Background(), args); code != 0 {
				t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
			}
			if stdout.String() != responseJSON || stderr.String() != "" {
				t.Fatalf("stdout = %q, stderr = %q", stdout.String(), stderr.String())
			}
			if method != test.method || header.Get("Authorization") != "Bearer secret" || header.Get("X-Agent-ID") != "agent-cli" ||
				header.Get("Accept") != "application/json" || header.Get("Idempotency-Key") != test.idempotencyKey {
				t.Fatalf("request = %s %s, headers = %+v", method, requestURI, header)
			}
			if test.body != "" && header.Get("Content-Type") != "application/json" {
				t.Fatalf("Content-Type = %q", header.Get("Content-Type"))
			}
			parsed, err := url.ParseRequestURI(requestURI)
			if err != nil {
				t.Fatal(err)
			}
			if parsed.EscapedPath() != test.path {
				t.Fatalf("path = %q, want %q", parsed.EscapedPath(), test.path)
			}
			if test.query != nil && !reflect.DeepEqual(parsed.Query(), test.query) {
				t.Fatalf("query = %+v, want %+v", parsed.Query(), test.query)
			}
			if test.body == "" {
				if requestBody != "" {
					t.Fatalf("unexpected request body %q", requestBody)
				}
			} else {
				var actual, expected any
				if err := json.Unmarshal([]byte(requestBody), &actual); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal([]byte(test.body), &expected); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(actual, expected) {
					t.Fatalf("body = %s, want %s", requestBody, test.body)
				}
			}
		})
	}
}

func TestPurchaseCLIRejectsInvalidFlagsBeforeTransport(t *testing.T) {
	input := filepath.Join(t.TempDir(), "input.json")
	if err := os.WriteFile(input, []byte(`{"receipt_date":"2026-11-15","lines":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		args []string
	}{
		{"create input", []string{"purchase", "create"}},
		{"create output", []string{"purchase", "create", "--input", input, "--output", "table"}},
		{"create version", []string{"purchase", "create", "--input", input, "--version", "1"}},
		{"company flag", []string{"purchase", "create", "--input", input, "--company", "other"}},
		{"update version", []string{"purchase", "update", "po-1", "--input", input}},
		{"update input", []string{"purchase", "update", "po-1", "--version", "1"}},
		{"update actor flag", []string{"purchase", "update", "po-1", "--version", "1", "--input", input, "--actor", "other"}},
		{"issue version", []string{"purchase", "issue", "po-1", "--idempotency-key", "key"}},
		{"issue key", []string{"purchase", "issue", "po-1", "--version", "1"}},
		{"close reason", []string{"purchase", "close", "po-1", "--version", "1", "--reason", " ", "--idempotency-key", "key"}},
		{"close key", []string{"purchase", "close", "po-1", "--version", "1", "--reason", "Done"}},
		{"void role flag", []string{"purchase", "void", "po-1", "--version", "1", "--reason", "Cancel", "--idempotency-key", "key", "--role", "owner"}},
		{"receive version", []string{"purchase", "receive", "po-1", "--input", input, "--idempotency-key", "key"}},
		{"receive input", []string{"purchase", "receive", "po-1", "--version", "1", "--idempotency-key", "key"}},
		{"receive key", []string{"purchase", "receive", "po-1", "--version", "1", "--input", input}},
		{"get key", []string{"purchase", "get", "po-1", "--idempotency-key", "key"}},
		{"get extra argument", []string{"purchase", "get", "po-1", "extra"}},
		{"list page", []string{"purchase", "list", "--page", "0"}},
		{"list page size", []string{"purchase", "list", "--page-size", "101"}},
		{"list extra argument", []string{"purchase", "list", "extra"}},
		{"unknown command", []string{"purchase", "approve", "po-1"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests++ }))
			defer server.Close()
			var stdout, stderr strings.Builder
			cli := CLI{BaseURL: server.URL, Token: "secret", Stdin: strings.NewReader(`{}`), Stdout: &stdout, Stderr: &stderr}
			if code := cli.Run(context.Background(), test.args); code != 2 || stdout.String() != "" || stderr.String() == "" {
				t.Fatalf("exit = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
			}
			if requests != 0 {
				t.Fatalf("invalid flags made %d requests", requests)
			}
		})
	}
}

func TestPurchaseCLIInputLimitAndJSONErrors(t *testing.T) {
	for _, source := range []string{"file", "stdin"} {
		t.Run(source, func(t *testing.T) {
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests++ }))
			defer server.Close()
			input := "-"
			stdin := strings.Repeat(" ", 1<<20+1)
			if source == "file" {
				input = filepath.Join(t.TempDir(), "large.json")
				if err := os.WriteFile(input, []byte(stdin), 0o600); err != nil {
					t.Fatal(err)
				}
				stdin = ""
			}
			var stdout, stderr strings.Builder
			cli := CLI{BaseURL: server.URL, Token: "secret", Stdin: strings.NewReader(stdin), Stdout: &stdout, Stderr: &stderr}
			code := cli.Run(context.Background(), []string{"purchase", "create", "--input", input})
			if code != 2 || stdout.String() != "" || !strings.Contains(stderr.String(), "input exceeds 1 MiB") || requests != 0 {
				t.Fatalf("exit = %d, stdout = %q, stderr = %q, requests = %d", code, stdout.String(), stderr.String(), requests)
			}
		})
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{}`)
	}))
	defer server.Close()
	var stdout, stderr strings.Builder
	cli := CLI{BaseURL: server.URL, Token: "secret", Stdin: strings.NewReader(strings.Repeat(" ", 1<<20)), Stdout: &stdout, Stderr: &stderr}
	if code := cli.Run(context.Background(), []string{"purchase", "create", "--input", "-"}); code != 0 || stdout.String() != `{}` || stderr.String() != "" {
		t.Fatalf("exact limit: exit = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}

	for _, input := range []string{`null`, `{}` + "\n" + `{}`, `{"lines":`} {
		stdout.Reset()
		stderr.Reset()
		cli.Stdin = strings.NewReader(input)
		if code := cli.Run(context.Background(), []string{"purchase", "update", "po-1", "--version", "1", "--input", "-"}); code != 2 || stdout.String() != "" || !strings.Contains(stderr.String(), "invalid input JSON") {
			t.Fatalf("input %q: exit = %d, stdout = %q, stderr = %q", input, code, stdout.String(), stderr.String())
		}
	}
}

func TestPurchaseCLIErrorExitMappingAndUsage(t *testing.T) {
	for _, test := range []struct {
		status int
		want   int
	}{{http.StatusBadRequest, 2}, {http.StatusUnauthorized, 3}, {http.StatusForbidden, 3}, {http.StatusNotFound, 4}, {http.StatusConflict, 5}, {http.StatusServiceUnavailable, 6}} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(test.status)
			_, _ = io.WriteString(w, `{"error":{"code":"test_error","message":"failure"}}`)
		}))
		var stdout, stderr strings.Builder
		cli := CLI{BaseURL: server.URL, Token: "secret", Stdout: &stdout, Stderr: &stderr}
		if code := cli.Run(context.Background(), []string{"purchase", "get", "po-1"}); code != test.want || stdout.String() != "" || stderr.String() != "test_error: failure\n" {
			t.Fatalf("status %d: exit = %d, stdout = %q, stderr = %q", test.status, code, stdout.String(), stderr.String())
		}
		server.Close()
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	baseURL := server.URL
	server.Close()
	var stdout, stderr strings.Builder
	cli := CLI{BaseURL: baseURL, Token: "secret", Stdout: &stdout, Stderr: &stderr}
	if code := cli.Run(context.Background(), []string{"purchase", "list"}); code != 1 || stdout.String() != "" || !strings.Contains(stderr.String(), "request failed:") {
		t.Fatalf("transport: exit = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := cli.Run(context.Background(), []string{"purchase"}); code != 2 || stdout.String() != "" || !strings.Contains(stderr.String(), "agentaccount purchase create|list|get|update|issue|close|void|receive") {
		t.Fatalf("usage: exit = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
}
