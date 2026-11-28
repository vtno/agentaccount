package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentaccount/document"
)

func cliAttachmentPNG(t *testing.T) []byte {
	t.Helper()
	var content bytes.Buffer
	if err := png.Encode(&content, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	return content.Bytes()
}

func TestAttachmentCLIUploadListGetAndCompanyAssets(t *testing.T) {
	picture := cliAttachmentPNG(t)
	path := filepath.Join(t.TempDir(), "evidence.png")
	if err := os.WriteFile(path, picture, 0o600); err != nil {
		t.Fatal(err)
	}
	type requestRecord struct {
		method      string
		path        string
		contentType string
		filename    string
		content     []byte
	}
	var requests []requestRecord
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record := requestRecord{method: r.Method, path: r.URL.EscapedPath(), contentType: r.Header.Get("Content-Type")}
		if r.Header.Get("Authorization") != "Bearer secret" || r.Header.Get("X-Agent-ID") != "agent-cli" || r.Header.Get("Accept") != "application/json" {
			t.Errorf("request headers = %+v", r.Header)
		}
		if r.Method == http.MethodPost {
			part, err := r.MultipartReader()
			if err != nil {
				t.Errorf("multipart reader: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			file, err := part.NextPart()
			if err != nil {
				t.Errorf("multipart file: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			record.filename = file.FormName() + ":" + file.FileName()
			record.content, err = io.ReadAll(file)
			if err != nil {
				t.Errorf("read multipart: %v", err)
			}
		}
		requests = append(requests, record)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"attachment":{"id":"att-1"}}`)
	}))
	defer server.Close()
	var stdout, stderr strings.Builder
	cli := CLI{BaseURL: server.URL, Token: "secret", AgentID: "agent-cli", Stdout: &stdout, Stderr: &stderr}
	commands := [][]string{
		{"attachment", "upload", "--owner-type", "expense", "--owner-id", "expense/1", "--file", path},
		{"attachment", "list", "--owner-type", "payment", "--owner-id", "payment/1", "--direction", "incoming"},
		{"attachment", "list", "--owner-type", "payment", "--owner-id", "payment-2"},
		{"attachment", "get", "att/1"},
		{"settings", "asset", "upload", "signature", "--file", path},
		{"settings", "asset", "list"},
	}
	for _, args := range commands {
		stdout.Reset()
		stderr.Reset()
		if code := cli.Run(context.Background(), args); code != 0 || stdout.String() != `{"attachment":{"id":"att-1"}}` || stderr.String() != "" {
			t.Fatalf("%q: exit = %d, stdout = %q, stderr = %q", args, code, stdout.String(), stderr.String())
		}
	}
	wantPaths := []string{
		"/api/v1/expenses/expense%2F1/attachments",
		"/api/v1/payments/incoming/payment%2F1/attachments",
		"/api/v1/payments/payment-2/attachments",
		"/api/v1/attachments/att%2F1",
		"/api/v1/settings/company/assets/signature",
		"/api/v1/settings/company/assets",
	}
	if len(requests) != len(wantPaths) {
		t.Fatalf("requests = %d, want %d", len(requests), len(wantPaths))
	}
	for i, request := range requests {
		if request.path != wantPaths[i] {
			t.Errorf("request %d path = %q, want %q", i, request.path, wantPaths[i])
		}
		if request.method == http.MethodPost {
			if !strings.HasPrefix(request.contentType, "multipart/form-data; boundary=") || request.filename != "file:evidence.png" || !bytes.Equal(request.content, picture) {
				t.Errorf("request %d multipart = %+v", i, request)
			}
		}
	}
}

func TestAttachmentCLIDownloadValidatesAndWritesPrivateFile(t *testing.T) {
	picture := cliAttachmentPNG(t)
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.EscapedPath() != "/api/v1/attachments/att%2F1/content" || r.Header.Get("Accept") != "application/pdf, image/png, image/jpeg" {
			t.Errorf("request = %s, %+v", r.URL.EscapedPath(), r.Header)
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Content-Disposition", `attachment; filename="supplier evidence.png"`)
		_, _ = w.Write(picture)
	}))
	defer server.Close()
	destination := filepath.Join(t.TempDir(), "downloaded.png")
	var stdout, stderr strings.Builder
	cli := CLI{BaseURL: server.URL, Token: "secret", Stdout: &stdout, Stderr: &stderr}
	if code := cli.Run(context.Background(), []string{"attachment", "download", "att/1", "--file", destination}); code != 0 || stderr.String() != "" {
		t.Fatalf("exit = %d, stderr = %q", code, stderr.String())
	}
	content, err := os.ReadFile(destination)
	if err != nil || !bytes.Equal(content, picture) {
		t.Fatalf("downloaded content = %d bytes, %v", len(content), err)
	}
	info, err := os.Stat(destination)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("destination mode = %v, %v", info, err)
	}
	var metadata map[string]any
	if err := json.Unmarshal([]byte(stdout.String()), &metadata); err != nil {
		t.Fatal(err)
	}
	if len(metadata) != 7 || metadata["attachment_id"] != "att/1" || metadata["filename"] != "supplier evidence.png" ||
		metadata["path"] != destination || metadata["media_type"] != "image/png" || metadata["bytes"] != float64(len(picture)) ||
		metadata["sha256"] != fmt.Sprintf("%x", sha256.Sum256(picture)) || metadata["web_url"] != "/attachments/att%2F1" {
		t.Fatalf("metadata = %+v", metadata)
	}

	stdout.Reset()
	stderr.Reset()
	if code := cli.Run(context.Background(), []string{"attachment", "download", "att/1", "--file", destination}); code != 5 || requests != 1 {
		t.Fatalf("existing destination: exit = %d, requests = %d", code, requests)
	}
}

func TestAttachmentCLIDownloadRejectsInvalidOversizeAndErrorResponses(t *testing.T) {
	for _, test := range []struct {
		name        string
		mediaType   string
		contentSize int64
		content     []byte
		status      int
		wantCode    int
		wantError   string
	}{
		{name: "plain text", mediaType: "text/plain", content: []byte("not private evidence"), wantCode: 1, wantError: "unsupported attachment"},
		{name: "mislabeled image", mediaType: "image/png", content: []byte("not a png"), wantCode: 1, wantError: "invalid attachment"},
		{name: "oversize declared", mediaType: "application/pdf", contentSize: document.EvidenceMaxBytes + 1, wantCode: 1, wantError: "exceeds 10 MiB"},
		{name: "missing", mediaType: "application/json", content: []byte(`{"error":{"code":"not_found","message":"Missing."}}`), status: http.StatusNotFound, wantCode: 4, wantError: "not_found: Missing."},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", test.mediaType)
				if test.contentSize != 0 {
					w.Header().Set("Content-Length", fmt.Sprint(test.contentSize))
				}
				if test.status != 0 {
					w.WriteHeader(test.status)
				}
				_, _ = w.Write(test.content)
			}))
			defer server.Close()
			destination := filepath.Join(t.TempDir(), "attachment")
			var stdout, stderr strings.Builder
			cli := CLI{BaseURL: server.URL, Token: "secret", Stdout: &stdout, Stderr: &stderr}
			if code := cli.Run(context.Background(), []string{"attachment", "download", "att-1", "--file", destination}); code != test.wantCode || stdout.String() != "" || !strings.Contains(stderr.String(), test.wantError) {
				t.Fatalf("exit = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
			}
			if _, err := os.Stat(destination); !os.IsNotExist(err) {
				t.Fatalf("failed download created destination: %v", err)
			}
		})
	}
}

func TestAttachmentCLIRejectsInvalidArgumentsAndLocalLimits(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests++ }))
	defer server.Close()
	large := filepath.Join(t.TempDir(), "large.png")
	file, err := os.Create(large)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(document.AssetMaxBytes + 1); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"attachment"},
		{"attachment", "upload", "--owner-type", "expense", "--file", "evidence.png"},
		{"attachment", "upload", "--owner-type", "other", "--owner-id", "id", "--file", "evidence.png"},
		{"attachment", "upload", "--owner-type", "expense", "--owner-id", "id", "--direction", "incoming", "--file", "evidence.png"},
		{"attachment", "list", "--owner-type", "payment", "--owner-id", "id", "--direction", "sideways"},
		{"attachment", "list", "--owner-type", "expense", "--owner-id", "id", "--file", "evidence.png"},
		{"attachment", "get"},
		{"attachment", "download", "att-1"},
		{"settings", "asset", "upload", "other", "--file", "evidence.png"},
		{"settings", "asset", "list", "extra"},
		{"settings", "asset", "upload", "logo", "--file", large},
	} {
		var stdout, stderr strings.Builder
		cli := CLI{BaseURL: server.URL, Token: "secret", Stdout: &stdout, Stderr: &stderr}
		if code := cli.Run(context.Background(), args); code != 2 || stdout.String() != "" || stderr.String() == "" {
			t.Fatalf("args %q: exit = %d, stdout = %q, stderr = %q", args, code, stdout.String(), stderr.String())
		}
	}
	if requests != 0 {
		t.Fatalf("invalid commands made %d requests", requests)
	}
}
