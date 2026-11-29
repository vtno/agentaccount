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

func TestAdjustmentCLIRequests(t *testing.T) {
	const responseJSON = "{\"sales_document\":{\"id\":\"adjustment-test\"}}\n"
	creditInput := `{"source_document_id":"inv-1","document_date":"2026-11-17","tax_date":"2026-11-17","reason":"คืนค่าบริการบางส่วน","lines":[{"source_line_number":1,"number":1,"description":"Returned service","quantity":"0.5","unit":"day","unit_price":"500.00","discount":"0.00","vat_treatment":"excluded","vat_rate":"7"}]}`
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
		{name: "credit create file", args: []string{"credit-note", "create", "--input", "$INPUT", "--idempotency-key", "credit-create", "--output", "json"}, fileInput: creditInput, method: http.MethodPost, path: "/api/v1/credit-notes", body: creditInput, idempotencyKey: "credit-create"},
		{name: "debit create stdin", args: []string{"debit-note", "create", "--input", "-", "--idempotency-key", "debit-create"}, stdin: creditInput, method: http.MethodPost, path: "/api/v1/debit-notes", body: creditInput, idempotencyKey: "debit-create"},
		{name: "credit list", args: []string{"credit-note", "list"}, method: http.MethodGet, path: "/api/v1/sales", query: url.Values{"type": {"credit_note"}}},
		{name: "debit list", args: []string{"debit-note", "list", "--output", "json"}, method: http.MethodGet, path: "/api/v1/sales", query: url.Values{"type": {"debit_note"}}},
		{name: "credit get", args: []string{"credit-note", "get", "cn/1"}, method: http.MethodGet, path: "/api/v1/sales/cn%2F1"},
		{name: "debit get", args: []string{"debit-note", "get", "dn-1", "--output", "json"}, method: http.MethodGet, path: "/api/v1/sales/dn-1"},
		{name: "credit audit", args: []string{"credit-note", "audit", "cn-1"}, method: http.MethodGet, path: "/api/v1/sales/cn-1/audit"},
		{name: "debit audit", args: []string{"debit-note", "audit", "dn-1", "--output", "json"}, method: http.MethodGet, path: "/api/v1/sales/dn-1/audit"},
		{name: "credit issue", args: []string{"credit-note", "issue", "cn-1", "--version", "1", "--number", "CN-001", "--reason", "Reviewed", "--idempotency-key", "credit-issue"}, method: http.MethodPost, path: "/api/v1/sales/cn-1/issue", body: `{"expected_version":1,"number":"CN-001","reason":"Reviewed"}`, idempotencyKey: "credit-issue"},
		{name: "debit issue", args: []string{"debit-note", "issue", "dn-1", "--version", "2", "--number", "DN-001", "--idempotency-key", "debit-issue"}, method: http.MethodPost, path: "/api/v1/sales/dn-1/issue", body: `{"expected_version":2,"number":"DN-001"}`, idempotencyKey: "debit-issue"},
		{name: "credit void", args: []string{"credit-note", "void", "cn-1", "--version", "2", "--reason", "Entered in error", "--idempotency-key", "credit-void"}, method: http.MethodPost, path: "/api/v1/sales/cn-1/void", body: `{"expected_version":2,"reason":"Entered in error"}`, idempotencyKey: "credit-void"},
		{name: "debit void", args: []string{"debit-note", "void", "dn-1", "--version", "3", "--reason", "Correcting duplicate", "--idempotency-key", "debit-void"}, method: http.MethodPost, path: "/api/v1/sales/dn-1/void", body: `{"expected_version":3,"reason":"Correcting duplicate"}`, idempotencyKey: "debit-void"},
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
			cli := CLI{BaseURL: server.URL, Token: "secret", AgentID: "agent-adjustment", Stdin: strings.NewReader(test.stdin), Stdout: &stdout, Stderr: &stderr}
			if code := cli.Run(context.Background(), args); code != 0 {
				t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
			}
			if stdout.String() != responseJSON || stderr.String() != "" {
				t.Fatalf("stdout = %q, stderr = %q", stdout.String(), stderr.String())
			}
			if method != test.method || header.Get("Authorization") != "Bearer secret" || header.Get("X-Agent-ID") != "agent-adjustment" ||
				header.Get("Accept") != "application/json" || header.Get("Idempotency-Key") != test.idempotencyKey {
				t.Fatalf("request = %s %s, headers = %+v", method, requestURI, header)
			}
			parsed, err := url.ParseRequestURI(requestURI)
			if err != nil {
				t.Fatal(err)
			}
			if parsed.EscapedPath() != test.path || test.query != nil && !reflect.DeepEqual(parsed.Query(), test.query) {
				t.Fatalf("URI = %s, query = %+v", requestURI, parsed.Query())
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
				if !reflect.DeepEqual(actual, expected) || header.Get("Content-Type") != "application/json" {
					t.Fatalf("body = %s, want %s; headers = %+v", requestBody, test.body, header)
				}
			}
		})
	}
}

func TestAdjustmentCLIRejectsInvalidFlagsAndCommands(t *testing.T) {
	input := filepath.Join(t.TempDir(), "input.json")
	if err := os.WriteFile(input, []byte(`{"source_document_id":"inv-1","lines":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"credit-note", "debit-note"} {
		tests := []struct {
			name string
			args []string
		}{
			{name: "create input", args: []string{kind, "create", "--idempotency-key", "key"}},
			{name: "create key", args: []string{kind, "create", "--input", input}},
			{name: "create blank key", args: []string{kind, "create", "--input", input, "--idempotency-key", " "}},
			{name: "create output", args: []string{kind, "create", "--input", input, "--idempotency-key", "key", "--output", "table"}},
			{name: "issue version", args: []string{kind, "issue", "adj-1", "--idempotency-key", "key"}},
			{name: "issue key", args: []string{kind, "issue", "adj-1", "--version", "1"}},
			{name: "void reason", args: []string{kind, "void", "adj-1", "--version", "2", "--reason", " ", "--idempotency-key", "key"}},
			{name: "void key", args: []string{kind, "void", "adj-1", "--version", "2", "--reason", "Correction"}},
			{name: "get argument", args: []string{kind, "get", "adj-1", "extra"}},
			{name: "audit argument", args: []string{kind, "audit", "adj-1", "extra"}},
			{name: "list argument", args: []string{kind, "list", "extra"}},
			{name: "update", args: []string{kind, "update", "adj-1", "--input", input}},
			{name: "accept", args: []string{kind, "accept", "adj-1"}},
			{name: "reject", args: []string{kind, "reject", "adj-1"}},
			{name: "convert", args: []string{kind, "convert", "adj-1"}},
		}
		for _, test := range tests {
			t.Run(kind+" "+test.name, func(t *testing.T) {
				requests := 0
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests++ }))
				defer server.Close()
				var stdout, stderr strings.Builder
				cli := CLI{BaseURL: server.URL, Token: "secret", Stdin: strings.NewReader(`{}`), Stdout: &stdout, Stderr: &stderr}
				if code := cli.Run(context.Background(), test.args); code != 2 || stdout.String() != "" || stderr.String() == "" || requests != 0 {
					t.Fatalf("exit = %d, stdout = %q, stderr = %q, requests = %d", code, stdout.String(), stderr.String(), requests)
				}
			})
		}
	}
	var stdout, stderr strings.Builder
	cli := CLI{Token: "secret", Stdout: &stdout, Stderr: &stderr}
	if code := cli.Run(context.Background(), []string{"credit-note"}); code != 2 || stdout.String() != "" ||
		!strings.Contains(stderr.String(), "credit-note create|list|get|audit|issue|void") || !strings.Contains(stderr.String(), "debit-note create|list|get|audit|issue|void") {
		t.Fatalf("usage: exit = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
}
