package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPurchasePDFCLIRequestMetadataAndResponseValidation(t *testing.T) {
	data := []byte("%PDF-1.7\nsynthetic")
	var header http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header = r.Header.Clone()
		if r.URL.EscapedPath() != "/api/v1/purchase-orders/po%2F1/pdf" {
			t.Errorf("request path = %q", r.URL.EscapedPath())
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `inline; filename="purchase-order-PO-1.pdf"`)
		_, _ = w.Write(data)
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "order.pdf")
	var stdout, stderr strings.Builder
	cli := CLI{BaseURL: server.URL, Token: "secret", AgentID: "agent-cli", Stdout: &stdout, Stderr: &stderr}
	if code := cli.Run(context.Background(), []string{"purchase", "pdf", "po/1", "--file", path, "--output", "json"}); code != 0 || stderr.String() != "" {
		t.Fatalf("exit = %d, stderr = %q", code, stderr.String())
	}
	if header.Get("Authorization") != "Bearer secret" || header.Get("X-Agent-ID") != "agent-cli" || header.Get("Accept") != "application/pdf" {
		t.Fatalf("PDF request headers = %+v", header)
	}
	var metadata map[string]any
	if err := json.Unmarshal([]byte(stdout.String()), &metadata); err != nil {
		t.Fatal(err)
	}
	if len(metadata) != 6 || metadata["purchase_order_id"] != "po/1" || metadata["filename"] != "purchase-order-PO-1.pdf" ||
		metadata["path"] != path || metadata["bytes"] != float64(len(data)) || metadata["web_url"] != "/purchases/po/1" ||
		metadata["sha256"] != "5aea7a7a5e33d66d021fd52802ceb64ac5b8f377b2be55fddca8607f093ce3ce" {
		t.Fatalf("metadata = %+v", metadata)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("destination mode = %v, %v", info, err)
	}

	requests := 0
	badServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{}`)
	}))
	defer badServer.Close()
	badPath := filepath.Join(t.TempDir(), "bad.pdf")
	stdout.Reset()
	stderr.Reset()
	cli.BaseURL = badServer.URL
	if code := cli.Run(context.Background(), []string{"purchase", "pdf", "po-1", "--file", badPath}); code != 1 || stdout.String() != "" || !strings.Contains(stderr.String(), "non-PDF") {
		t.Fatalf("non-PDF exit = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
	if _, err := os.Stat(badPath); !os.IsNotExist(err) {
		t.Fatal("non-PDF response created a destination")
	}

	stdout.Reset()
	stderr.Reset()
	if code := cli.Run(context.Background(), []string{"purchase", "pdf", "po-1", "--file", path}); code != 5 || stdout.String() != "" || requests != 1 {
		t.Fatalf("existing destination exit = %d, stdout = %q, requests = %d", code, stdout.String(), requests)
	}
}

func TestPurchasePDFCLIBoundsResponseAndRejectsFlags(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Length", "16777217")
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "large.pdf")
	var stdout, stderr strings.Builder
	cli := CLI{BaseURL: server.URL, Token: "secret", Stdout: &stdout, Stderr: &stderr}
	if code := cli.Run(context.Background(), []string{"purchase", "pdf", "po-1", "--file", path}); code != 1 || !strings.Contains(stderr.String(), "exceeds 16 MiB") || stdout.String() != "" {
		t.Fatalf("large response exit = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("oversize response created a destination")
	}

	for _, args := range [][]string{
		{"purchase", "pdf"}, {"purchase", "pdf", "", "--file", path}, {"purchase", "pdf", "po-1"},
		{"purchase", "pdf", "po-1", "--file", ""}, {"purchase", "pdf", "po-1", "--file", path, "--output", "table"},
		{"purchase", "pdf", "po-1", "--file", path, "extra"},
	} {
		stdout.Reset()
		stderr.Reset()
		if code := cli.Run(context.Background(), args); code != 2 || stdout.String() != "" || stderr.String() == "" {
			t.Fatalf("args %q: exit = %d, stdout = %q, stderr = %q", args, code, stdout.String(), stderr.String())
		}
	}
}

func TestPurchasePDFCLIRejectsMislabeledPlainText(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `inline; filename="purchase-order-PO-1.pdf"`)
		_, _ = io.WriteString(w, "this is not a PDF")
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "plain-text.pdf")
	var stdout, stderr strings.Builder
	cli := CLI{BaseURL: server.URL, Token: "secret", Stdout: &stdout, Stderr: &stderr}
	if code := cli.Run(context.Background(), []string{"purchase", "pdf", "po-1", "--file", path}); code == 0 || stdout.String() != "" || !strings.Contains(stderr.String(), "invalid PDF signature") {
		t.Fatalf("exit = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("mislabeled plain text created a destination: %v", err)
	}
}
