package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/httpapi"
	"agentaccount/party"
	"agentaccount/sqlite"
)

type cliClock struct{}

func (cliClock) Now() time.Time { return time.Date(2026, 11, 15, 11, 0, 0, 0, time.UTC) }

type cliIDs struct{ n int }

func (g *cliIDs) NewID() (string, error) { g.n++; return fmt.Sprintf("exp-cli-%03d", g.n), nil }

func TestRealCLIThroughHTTP(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "agentaccount")
	build := exec.Command("go", "build", "-o", binary, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, output)
	}
	store, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"prep": {UserID: "cli-preparer", CompanyID: "cli-company", Role: party.RolePreparer},
		"appr": {UserID: "cli-approver", CompanyID: "cli-company", Role: party.RoleApprover},
	})
	service := accounting.NewExpenses(store, cliClock{}, &cliIDs{})
	handler, err := httpapi.New(service, auth)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler.Handler())
	defer server.Close()
	input := filepath.Join(t.TempDir(), "expense.json")
	content := `{"supplier":{"supplier_id":"sup-cli","legal_name":"CLI Fictional Supplier บริษัท ตัวอย่าง","tax_id":"0105553333333","branch":"00000","address":""},"document_date":"2026-11-14","supplier_document_number":"CLI-001","project":"CLI Project","reference":"","remarks":"","internal_notes":"","withholding_rate":"3","lines":[{"number":1,"description":"Consulting","category_code":"PROFESSIONAL","category_name":"Professional services","quantity":"1","unit":"job","unit_price":"1000.00","discount":"0.00","vat_treatment":"excluded","vat_rate":"7"},{"number":2,"description":"Delivery","category_code":"DELIVERY","category_name":"Delivery","quantity":"1","unit":"trip","unit_price":"100.00","discount":"0.00","vat_treatment":"none","vat_rate":"0"}]}`
	if err := os.WriteFile(input, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(token string, args ...string) (int, map[string]any, string, string) {
		t.Helper()
		command := exec.Command(binary, args...)
		command.Env = append(os.Environ(), "AGENTACCOUNT_URL="+server.URL, "AGENTACCOUNT_TOKEN="+token, "AGENTACCOUNT_AGENT_ID=cli-e2e")
		var stdout, stderr strings.Builder
		command.Stdout, command.Stderr = &stdout, &stderr
		err := command.Run()
		code := 0
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		} else if err != nil {
			t.Fatalf("run CLI: %v", err)
		}
		var decoded map[string]any
		if stdout.Len() > 0 {
			if err := json.Unmarshal([]byte(stdout.String()), &decoded); err != nil {
				t.Fatalf("stdout is not one JSON result: %v\n%s\nstderr: %s", err, stdout.String(), stderr.String())
			}
		}
		return code, decoded, stdout.String(), stderr.String()
	}

	code, created, stdout, stderr := run("prep", "expense", "create", "--input", input, "--idempotency-key", "cli-create-1", "--output", "json")
	if code != 0 || stderr != "" {
		t.Fatalf("create code=%d stderr=%s", code, stderr)
	}
	record := created["expense"].(map[string]any)
	if record["id"] != "exp-cli-001" || record["totals"].(map[string]any)["gross"] != "1170.00" {
		t.Fatalf("created = %+v", record)
	}
	code, replay, _, _ := run("prep", "expense", "create", "--input", input, "--idempotency-key", "cli-create-1")
	if code != 0 || replay["expense"].(map[string]any)["id"] != record["id"] {
		t.Fatalf("create replay = %d %+v", code, replay)
	}
	if stdout == "" {
		t.Fatal("create emitted no JSON")
	}
	code, submitted, _, _ := run("prep", "expense", "submit", "exp-cli-001", "--version", "1", "--idempotency-key", "cli-submit-1")
	if code != 0 || submitted["expense"].(map[string]any)["status"] != "submitted" {
		t.Fatalf("submit = %d %+v", code, submitted)
	}
	code, approved, _, _ := run("appr", "expense", "approve", "exp-cli-001", "--version", "2", "--idempotency-key", "cli-approve-1")
	if code != 0 || approved["expense"].(map[string]any)["status"] != "approved" {
		t.Fatalf("approve = %d %+v", code, approved)
	}
	code, report, _, _ := run("prep", "expense", "approved-total", "--from", "2026-11-01", "--to", "2026-11-30")
	if code != 0 || report["report"].(map[string]any)["count"] != float64(1) || report["report"].(map[string]any)["totals"].(map[string]any)["gross"] != "1170.00" {
		t.Fatalf("report = %d %+v", code, report)
	}
	code, listed, _, _ := run("prep", "expense", "list", "--status", "approved", "--party", "sup-cli", "--project", "CLI Project", "--sort", "document_date_asc", "--page", "1", "--page-size", "1")
	if code != 0 || listed["count"] != float64(1) || listed["total"] != float64(1) || listed["page"] != float64(1) || listed["page_size"] != float64(1) || listed["sort"] != "document_date_asc" {
		t.Fatalf("list = %d %+v", code, listed)
	}
	code, fetched, _, _ := run("appr", "expense", "get", "exp-cli-001")
	if code != 0 || fetched["expense"].(map[string]any)["version"] != float64(3) {
		t.Fatalf("get = %d %+v", code, fetched)
	}

	code, _, conflictOut, conflictErr := run("prep", "expense", "update", "exp-cli-001", "--input", input, "--version", "3")
	if code != 5 || conflictOut != "" || !strings.Contains(conflictErr, "invalid_transition") {
		t.Fatalf("conflict code=%d stdout=%q stderr=%q", code, conflictOut, conflictErr)
	}
	code, _, notFoundOut, _ := run("prep", "expense", "get", "missing")
	if code != 4 || notFoundOut != "" {
		t.Fatalf("not found code=%d stdout=%q", code, notFoundOut)
	}
	code, _, authOut, _ := run("wrong", "expense", "list")
	if code != 3 || authOut != "" {
		t.Fatalf("auth code=%d stdout=%q", code, authOut)
	}
}
