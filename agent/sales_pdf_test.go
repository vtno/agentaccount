package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSalesPDFCLICommandsCopyMetadataAndValidation(t *testing.T) {
	data := []byte("%PDF-1.7\nsynthetic sales")
	var requests []*http.Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Clone(r.Context()))
		if r.URL.EscapedPath() != "/api/v1/sales/sale%2F1/pdf" {
			t.Errorf("request path = %q", r.URL.EscapedPath())
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `inline; filename="invoice-INV-1-copy.pdf"`)
		_, _ = w.Write(data)
	}))
	defer server.Close()
	for i, kind := range []string{"sales", "receipt", "tax-invoice", "credit-note", "debit-note"} {
		t.Run(kind, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "sales.pdf")
			var stdout, stderr strings.Builder
			cli := CLI{BaseURL: server.URL, Token: "secret", AgentID: "agent-cli", Stdout: &stdout, Stderr: &stderr}
			args := []string{kind, "pdf", "sale/1", "--file", path, "--output", "json", "--copy"}
			if code := cli.Run(context.Background(), args); code != 0 || stderr.String() != "" {
				t.Fatalf("exit = %d, stderr = %q", code, stderr.String())
			}
			request := requests[i]
			if request.URL.Query().Get("copy") != "true" || request.Header.Get("Accept") != "application/pdf" || request.Header.Get("Authorization") != "Bearer secret" {
				t.Fatalf("request = %s %+v", request.URL.String(), request.Header)
			}
			var metadata map[string]any
			if err := json.Unmarshal([]byte(stdout.String()), &metadata); err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256(data)
			if len(metadata) != 7 || metadata["sales_document_id"] != "sale/1" || metadata["filename"] != "invoice-INV-1-copy.pdf" ||
				metadata["path"] != path || metadata["bytes"] != float64(len(data)) || metadata["sha256"] != fmt.Sprintf("%x", digest) ||
				metadata["web_url"] != "/sales/sale/1" || metadata["copy"] != true {
				t.Fatalf("metadata = %+v", metadata)
			}
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Fatalf("file mode = %v, %v", info, err)
			}
		})
	}

	for _, args := range [][]string{{"sales", "pdf"}, {"receipt", "pdf", "sale-1"}, {"tax-invoice", "pdf", "sale-1", "--file", ""}, {"credit-note", "pdf", "sale-1", "--file", filepath.Join(t.TempDir(), "x.pdf"), "--output", "table"}, {"debit-note", "pdf", "sale-1", "--file", filepath.Join(t.TempDir(), "x.pdf"), "extra"}} {
		var stdout, stderr strings.Builder
		cli := CLI{BaseURL: server.URL, Token: "secret", Stdout: &stdout, Stderr: &stderr}
		if code := cli.Run(context.Background(), args); code != 2 || stdout.String() != "" || stderr.String() == "" {
			t.Fatalf("args %q: exit = %d, stdout = %q, stderr = %q", args, code, stdout.String(), stderr.String())
		}
	}
}
