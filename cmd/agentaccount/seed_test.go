package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"agentaccount/accounting"
	"agentaccount/demoseed"
	"agentaccount/httpapi"
	"agentaccount/party"
	"agentaccount/sqlite"
	"agentaccount/storage"
)

func runSeedBinary(t *testing.T, binary string, args ...string) (int, map[string]any, string, string) {
	t.Helper()
	cmd := exec.Command(binary, args...)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatalf("run seed CLI: %v", err)
	}
	var decoded map[string]any
	if stdout.Len() > 0 && strings.HasPrefix(strings.TrimSpace(stdout.String()), "{") {
		if err := json.Unmarshal([]byte(stdout.String()), &decoded); err != nil {
			t.Fatalf("seed stdout is not valid JSON: %v\n%s", err, stdout.String())
		}
	}
	return code, decoded, stdout.String(), stderr.String()
}

func TestRealCLISeedIdempotentResetAndConflict(t *testing.T) {
	binary := buildCLI(t)
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "demo.db")
	storagePath := filepath.Join(tmp, "storage")

	// 1. Fresh seed succeeds with exit 0 and JSON output.
	code, firstBody, stdout, stderr := runSeedBinary(t, binary, "seed", "-db", dbPath, "-storage-dir", storagePath, "-output", "json")
	if code != 0 || stderr != "" || !strings.HasSuffix(stdout, "\n") {
		t.Fatalf("first seed code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	first := firstBody["seed"].(map[string]any)
	if first["already_seeded"] != false || first["company_id"] != demoseed.CompanyID {
		t.Fatalf("unexpected first seed payload: %+v", first)
	}
	revision := first["source_revision"].(string)
	if revision == "" {
		t.Fatal("expected non-empty source_revision")
	}

	// 2. Idempotent rerun succeeds with already_seeded=true and identical source_revision.
	code, secondBody, _, stderr := runSeedBinary(t, binary, "seed", "-db", dbPath, "-storage-dir", storagePath, "-output", "json")
	if code != 0 || stderr != "" {
		t.Fatalf("second seed code=%d stderr=%q", code, stderr)
	}
	second := secondBody["seed"].(map[string]any)
	if second["already_seeded"] != true || second["source_revision"] != revision {
		t.Fatalf("rerun mismatch: %+v vs %+v", second, first)
	}

	// 3. Invalid arguments & unsafe reset paths return exit 2.
	for _, bad := range [][]string{
		{"seed", "-output", "xml"},
		{"seed", "-db", dbPath, "-storage-dir", ".", "-reset"},
		{"seed", "-db", ":memory:", "-storage-dir", storagePath, "-reset"},
		{"seed", "extra-arg"},
	} {
		code, _, stdout, _ := runSeedBinary(t, binary, bad...)
		if code != 2 || stdout != "" {
			t.Fatalf("bad args %v: code=%d stdout=%q, want exit 2", bad, code, stdout)
		}
	}

	// 4. Verify live HTTP server + agentaccount dashboard get & export preview work on the seeded DB.
	store, err := sqlite.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	files, err := storage.OpenLocal(storagePath)
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"demo-owner":      {UserID: "user-owner", CompanyID: demoseed.CompanyID, Role: party.RoleOwner},
		"demo-accountant": {UserID: "user-accountant", CompanyID: demoseed.CompanyID, Role: party.RoleAccountant},
	})
	handler, err := newHandlerWithFiles(store, auth, systemClock{}, randomIDs{}, files)
	if err != nil {
		_ = files.Close()
		_ = store.Close()
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	code, dashBody, _, stderr := runCLI(t, binary, server.URL, "demo-owner", "", "dashboard", "get", "--from", "2026-11-01", "--to", "2026-11-28", "--output", "json")
	if code != 0 || stderr != "" {
		server.Close()
		_ = files.Close()
		_ = store.Close()
		t.Fatalf("dashboard get on seeded DB: code=%d stderr=%q", code, stderr)
	}
	if dashBody["dashboard"].(map[string]any)["metadata"].(map[string]any)["source_revision"] != revision {
		server.Close()
		_ = files.Close()
		_ = store.Close()
		t.Fatalf("dashboard revision mismatch: %+v vs %s", dashBody, revision)
	}
	code, _, _, stderr = runCLI(t, binary, server.URL, "demo-accountant", `{"period_start":"2026-11-01","period_end":"2026-11-28","date_basis":"document_date","time_zone":"Asia/Bangkok"}`, "export", "preview", "--input", "-", "--output", "json")
	if code != 0 || stderr != "" {
		server.Close()
		_ = files.Close()
		_ = store.Close()
		t.Fatalf("export preview on seeded DB: code=%d stderr=%q", code, stderr)
	}

	// 5. Adding non-demo record causes conflict (exit 5) without -reset, and -reset restores cleanly.
	contacts := party.NewContacts(store, systemClock{}, randomIDs{})
	if _, err := contacts.Create(context.Background(), party.Actor{UserID: "user-owner", CompanyID: demoseed.CompanyID, Role: party.RoleOwner}, party.Contact{
		Role: party.ContactRoleCustomer, LegalName: "User Added Contact", TaxID: "0105551112223", Branch: "00000",
	}, "user-contact-conflict"); err != nil {
		t.Fatal(err)
	}
	server.Close()
	_ = files.Close()
	_ = store.Close()

	code, _, stdout, stderr = runSeedBinary(t, binary, "seed", "-db", dbPath, "-storage-dir", storagePath, "-output", "json")
	if code != 5 || stdout != "" || !strings.Contains(stderr, "-reset") {
		t.Fatalf("conflict seed code=%d stdout=%q stderr=%q, want exit 5", code, stdout, stderr)
	}

	// Verify -reset wipes DB + storage and restores deterministic seed.
	code, resetBody, _, stderr := runSeedBinary(t, binary, "seed", "-db", dbPath, "-storage-dir", storagePath, "-reset", "-output", "json")
	if code != 0 || stderr != "" {
		t.Fatalf("reset seed code=%d stderr=%q", code, stderr)
	}
	resetReport := resetBody["seed"].(map[string]any)
	if resetReport["already_seeded"] != false || resetReport["source_revision"] != revision {
		t.Fatalf("reset report mismatch: %+v vs %+v", resetReport, first)
	}
	_ = accounting.ErrConflict
}
