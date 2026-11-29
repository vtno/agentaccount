package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"agentaccount/httpapi"
	"agentaccount/party"
	"agentaccount/sqlite"
)

func TestRealPurchasePDFCLIThroughHTTPAndSQLite(t *testing.T) {
	binary := buildCLI(t)
	store, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateCompanyProfile(context.Background(), party.CompanyProfile{
		CompanyID: "cli-pdf-company", LegalName: "บริษัท ผู้ซื้อจำลอง จำกัด", Address: "123 Fictional Road", TaxID: "0105551111111",
		Branch: "00000", OutputLanguage: "th", IncludeSignature: true, IncludeStamp: true,
	}); err != nil {
		t.Fatal(err)
	}
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"prep":  {UserID: "cli-pdf-preparer", CompanyID: "cli-pdf-company", Role: party.RolePreparer},
		"appr":  {UserID: "cli-pdf-approver", CompanyID: "cli-pdf-company", Role: party.RoleApprover},
		"other": {UserID: "cli-pdf-other", CompanyID: "cli-pdf-other-company", Role: party.RolePreparer},
	})
	handler, err := newHandler(store, auth, cliClock{}, &cliIDs{})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	run := func(token string, args ...string) (int, map[string]any, string, string) {
		return runCLI(t, binary, server.URL, token, "", args...)
	}

	var firstPath string
	downloadDir := t.TempDir()
	for index, status := range []string{"draft", "issued", "closed", "void"} {
		t.Run(status, func(t *testing.T) {
			code, body, stdout, stderr := runCLI(t, binary, server.URL, "prep", purchaseCLIInput, "purchase", "create", "--input", "-", "--idempotency-key", fmt.Sprintf("pdf-real-create-%d", index))
			created := requirePurchaseCLISuccess(t, code, body, stdout, stderr)
			id := created["id"].(string)
			number := "PO-CLI-PDF-" + strings.ToUpper(status)
			if status != "draft" {
				code, body, stdout, stderr = run("prep", "purchase", "issue", id, "--version", "1", "--number", number, "--idempotency-key", "pdf-issue-"+status)
				requirePurchaseCLISuccess(t, code, body, stdout, stderr)
				if status == "closed" || status == "void" {
					transition := status
					if status == "closed" {
						transition = "close"
					}
					code, body, stdout, stderr = run("appr", "purchase", transition, id, "--version", "2", "--reason", "PDF fixture transition", "--idempotency-key", "pdf-transition-"+status)
					requirePurchaseCLISuccess(t, code, body, stdout, stderr)
				}
			}

			path := filepath.Join(downloadDir, status+".pdf")
			code, metadata, stdout, stderr := run("prep", "purchase", "pdf", id, "--file", path, "--output", "json")
			if code != 0 || stderr != "" || !strings.HasSuffix(stdout, "\n") || len(metadata) != 6 {
				t.Fatalf("PDF CLI exit = %d, stdout = %q, stderr = %q", code, stdout, stderr)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256(data)
			filename := "purchase-order-" + number + ".pdf"
			if status == "draft" {
				filename = "purchase-order-draft-" + id + ".pdf"
			}
			if metadata["purchase_order_id"] != id || metadata["filename"] != filename || metadata["path"] != path ||
				metadata["bytes"] != float64(len(data)) || metadata["sha256"] != fmt.Sprintf("%x", digest) || metadata["web_url"] != "/purchases/"+id {
				t.Fatalf("PDF metadata = %+v", metadata)
			}
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != 0o600 || !bytes.HasPrefix(data, []byte("%PDF-")) {
				t.Fatalf("saved PDF mode/content = %v, %v, %q", info, err, data[:min(len(data), 8)])
			}
			assertPurchaseCLIPDFText(t, path, status, number)
			if firstPath == "" {
				firstPath = path
			}
		})
	}

	code, _, stdout, stderr := run("prep", "purchase", "pdf", "exp-cli-001", "--file", firstPath)
	requirePurchaseCLIError(t, code, 5, stdout, stderr, "destination already exists")
	code, _, stdout, stderr = run("wrong", "purchase", "pdf", "exp-cli-001", "--file", filepath.Join(t.TempDir(), "auth.pdf"))
	requirePurchaseCLIError(t, code, 3, stdout, stderr, "authentication_required")
	code, _, stdout, stderr = run("other", "purchase", "pdf", "exp-cli-001", "--file", filepath.Join(t.TempDir(), "other.pdf"))
	requirePurchaseCLIError(t, code, 4, stdout, stderr, "not_found")
	code, _, stdout, stderr = run("prep", "purchase", "pdf", "missing", "--file", filepath.Join(t.TempDir(), "missing.pdf"))
	requirePurchaseCLIError(t, code, 4, stdout, stderr, "not_found")
	code, _, stdout, stderr = run("prep", "purchase", "pdf", "exp-cli-001", "--file", t.TempDir())
	requirePurchaseCLIError(t, code, 2, stdout, stderr, "destination is a directory")
	code, _, stdout, stderr = run("prep", "purchase", "pdf", "exp-cli-001", "--file", " ")
	requirePurchaseCLIError(t, code, 2, stdout, stderr, "agentaccount purchase")
}

func assertPurchaseCLIPDFText(t *testing.T, path, status, number string) {
	t.Helper()
	pdftotext, textErr := exec.LookPath("pdftotext")
	pdfinfo, infoErr := exec.LookPath("pdfinfo")
	if textErr != nil || infoErr != nil {
		t.Log("pdftotext/pdfinfo unavailable; PDF signature and metadata already checked")
		return
	}
	info, err := exec.Command(pdfinfo, path).CombinedOutput()
	if err != nil || !bytes.Contains(info, []byte("Pages:")) || !bytes.Contains(info, []byte("PDF version:")) {
		t.Fatalf("pdfinfo %s: %v\n%s", path, err, info)
	}
	text, err := exec.Command(pdftotext, path, "-").CombinedOutput()
	if err != nil {
		t.Fatalf("pdftotext %s: %v\n%s", path, err, text)
	}
	for _, expected := range []string{"PURCHASE ORDER", "บริษัท"} {
		if !bytes.Contains(text, []byte(expected)) {
			t.Fatalf("%s PDF lacks %q:\n%s", status, expected, text)
		}
	}
	switch status {
	case "draft":
		if !bytes.Contains(text, []byte("DRAFT")) {
			t.Fatalf("draft PDF lacks DRAFT:\n%s", text)
		}
	case "void":
		if !bytes.Contains(text, []byte("VOID")) || !bytes.Contains(text, []byte(number)) {
			t.Fatalf("void PDF lacks VOID or number:\n%s", text)
		}
	default:
		if !bytes.Contains(text, []byte(number)) || bytes.Contains(text, []byte("DRAFT")) || bytes.Contains(text, []byte("VOID")) {
			t.Fatalf("%s PDF has wrong markings or number:\n%s", status, text)
		}
	}
}
