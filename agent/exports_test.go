package agent

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func syntheticExportArchive(t *testing.T) []byte {
	t.Helper()
	var output bytes.Buffer
	archive := zip.NewWriter(&output)
	for name, content := range map[string]string{"[Content_Types].xml": `<Types/>`, "xl/workbook.xml": `<workbook/>`} {
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func TestExportCLIJSONRequestsFromFileAndStdin(t *testing.T) {
	filter := `{"period_start":"2026-11-01","period_end":"2026-11-30"}`
	input := filepath.Join(t.TempDir(), "export.json")
	if err := os.WriteFile(input, []byte(filter), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, method, path, key, stdin string
		args                           []string
		body                           bool
	}{
		{name: "preview file", args: []string{"export", "preview", "--input", input, "--output", "json"}, method: http.MethodPost, path: "/api/v1/exports/preview", body: true},
		{name: "create stdin", args: []string{"export", "create", "--input", "-", "--idempotency-key", "export-key"}, method: http.MethodPost, path: "/api/v1/exports", key: "export-key", stdin: filter, body: true},
		{name: "get", args: []string{"export", "get", "job/1"}, method: http.MethodGet, path: "/api/v1/exports/job%2F1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var method, uri, requestBody string
			var header http.Header
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				method, uri, header = r.Method, r.URL.RequestURI(), r.Header.Clone()
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				requestBody = string(body)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, "{\"export\":{\"id\":\"job-1\"}}\n")
			}))
			defer server.Close()
			var stdout, stderr strings.Builder
			cli := CLI{BaseURL: server.URL, Token: "secret", AgentID: "export-agent", Stdin: strings.NewReader(test.stdin), Stdout: &stdout, Stderr: &stderr}
			if code := cli.Run(context.Background(), test.args); code != 0 || stderr.String() != "" {
				t.Fatalf("exit = %d, stderr = %q", code, stderr.String())
			}
			if method != test.method || uri != test.path || header.Get("Authorization") != "Bearer secret" || header.Get("X-Agent-ID") != "export-agent" || header.Get("Idempotency-Key") != test.key {
				t.Fatalf("request = %s %s, headers = %+v", method, uri, header)
			}
			if test.body && requestBody != filter || !test.body && requestBody != "" {
				t.Fatalf("request body = %q", requestBody)
			}
			var decoded map[string]any
			if err := json.Unmarshal([]byte(stdout.String()), &decoded); err != nil || decoded["export"] == nil {
				t.Fatalf("stdout = %q, %v", stdout.String(), err)
			}
		})
	}
}

func TestExportCLIDownloadValidatesAndNeverClobbers(t *testing.T) {
	data := syntheticExportArchive(t)
	checksum := fmt.Sprintf("%x", sha256.Sum256(data))
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.EscapedPath() != "/api/v1/exports/job%2F1/content" {
			t.Errorf("download path = %q", r.URL.EscapedPath())
		}
		if r.Header.Get("Accept") != xlsxMediaType {
			t.Errorf("Accept = %q", r.Header.Get("Accept"))
		}
		w.Header().Set("Content-Type", xlsxMediaType)
		w.Header().Set("Content-Disposition", `attachment; filename="accountant-export-test.xlsx"`)
		w.Header().Set("X-Checksum-Sha256", checksum)
		_, _ = w.Write(data)
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "accountant.xlsx")
	var stdout, stderr strings.Builder
	cli := CLI{BaseURL: server.URL, Token: "secret", AgentID: "export-agent", Stdout: &stdout, Stderr: &stderr}
	args := []string{"export", "download", "job/1", "--file", path, "--output", "json"}
	if code := cli.Run(context.Background(), args); code != 0 || stderr.String() != "" {
		t.Fatalf("download exit = %d, stderr = %q", code, stderr.String())
	}
	saved, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(saved, data) {
		t.Fatalf("saved workbook = %d bytes, %v", len(saved), err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("saved mode = %v, %v", info, err)
	}
	var metadata map[string]any
	if err := json.Unmarshal([]byte(stdout.String()), &metadata); err != nil {
		t.Fatal(err)
	}
	if len(metadata) != 7 || metadata["export_id"] != "job/1" || metadata["filename"] != "accountant-export-test.xlsx" || metadata["path"] != path || metadata["media_type"] != xlsxMediaType || metadata["sha256"] != checksum || metadata["web_url"] != "/exports/job%2F1" {
		t.Fatalf("metadata = %+v", metadata)
	}
	stdout.Reset()
	stderr.Reset()
	if code := cli.Run(context.Background(), args); code != 5 || stdout.String() != "" || requests != 1 || !strings.Contains(stderr.String(), "destination already exists") {
		t.Fatalf("no-clobber exit = %d, stdout = %q, stderr = %q, requests = %d", code, stdout.String(), stderr.String(), requests)
	}
}

func TestExportCLIDownloadRejectsMediaChecksumAndZIPFailures(t *testing.T) {
	valid := syntheticExportArchive(t)
	for _, test := range []struct {
		name, mediaType, checksum, message string
		data                               []byte
		contentLength                      int64
	}{
		{name: "media", mediaType: "application/json", data: valid, message: "unsupported export content"},
		{name: "checksum", mediaType: xlsxMediaType, checksum: "wrong", data: valid, message: "checksum"},
		{name: "zip", mediaType: xlsxMediaType, data: []byte("not an XLSX ZIP"), message: "invalid XLSX archive"},
		{name: "declared size", mediaType: xlsxMediaType, data: valid, contentLength: maxExportDownloadBytes + 1, message: "exceeds 128 MiB"},
	} {
		t.Run(test.name, func(t *testing.T) {
			checksum := test.checksum
			if checksum == "" {
				checksum = fmt.Sprintf("%x", sha256.Sum256(test.data))
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", test.mediaType)
				w.Header().Set("X-Checksum-Sha256", checksum)
				if test.contentLength != 0 {
					w.Header().Set("Content-Length", fmt.Sprint(test.contentLength))
					return
				}
				_, _ = w.Write(test.data)
			}))
			defer server.Close()
			path := filepath.Join(t.TempDir(), "rejected.xlsx")
			var stdout, stderr strings.Builder
			cli := CLI{BaseURL: server.URL, Token: "secret", Stdout: &stdout, Stderr: &stderr}
			if code := cli.Run(context.Background(), []string{"export", "download", "job-1", "--file", path}); code != 1 || stdout.String() != "" || !strings.Contains(stderr.String(), test.message) {
				t.Fatalf("exit = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("rejected response created destination: %v", err)
			}
		})
	}
}

func TestExportCLIRejectsInvalidCommandsAndFlags(t *testing.T) {
	input := filepath.Join(t.TempDir(), "export.json")
	if err := os.WriteFile(input, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "export.xlsx")
	for _, args := range [][]string{
		{"export"}, {"export", "unknown"}, {"export", "preview"}, {"export", "preview", "--input", input, "--idempotency-key", "key"},
		{"export", "create", "--input", input}, {"export", "create", "--input", input, "--idempotency-key", " "},
		{"export", "create", "--input", input, "--idempotency-key", "key", "--output", "table"}, {"export", "get"},
		{"export", "get", "job-1", "extra"}, {"export", "download", "job-1"}, {"export", "download", "job-1", "--file", path, "extra"},
	} {
		var stdout, stderr strings.Builder
		cli := CLI{Token: "secret", Stdin: strings.NewReader(`{}`), Stdout: &stdout, Stderr: &stderr}
		if code := cli.Run(context.Background(), args); code != 2 || stdout.String() != "" || stderr.String() == "" {
			t.Fatalf("args %q: exit = %d, stdout = %q, stderr = %q", args, code, stdout.String(), stderr.String())
		}
	}
}
