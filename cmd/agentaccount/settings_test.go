package main

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"agentaccount/httpapi"
	"agentaccount/party"
	"agentaccount/sqlite"
)

func TestRealCLISettings(t *testing.T) {
	binary := buildCLI(t)
	store, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateCompanyProfile(context.Background(), party.CompanyProfile{
		CompanyID: "settings-cli-company", LegalName: "CLI Settings Company", Address: "1 Fictional Road",
		TaxID: "0105557777777", Branch: "00000", OutputLanguage: "en",
	}); err != nil {
		t.Fatal(err)
	}
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"owner":    {UserID: "settings-owner", CompanyID: "settings-cli-company", Role: party.RoleOwner},
		"preparer": {UserID: "settings-preparer", CompanyID: "settings-cli-company", Role: party.RolePreparer},
	})
	handler, err := newHandler(store, auth, cliClock{}, &cliIDs{})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	run := func(token, stdin string, args ...string) (int, map[string]any, string, string) {
		return runCLI(t, binary, server.URL, token, stdin, args...)
	}

	code, body, stdout, stderr := run("owner", "unexpected", "settings", "get", "company")
	if code != 0 || stderr != "" || stdout == "" || body["company"].(map[string]any)["currency"] != "THB" {
		t.Fatalf("get company code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	companyInput := `{"legal_name":"Updated CLI Company","address":"2 Fictional Road","tax_id":"0105557777777","branch":"00001","output_language":"th","currency":"THB","time_zone":"Asia/Bangkok","contact_email":"owner@example.test","website":"https://example.test","include_signature":true,"include_stamp":false}`
	args := []string{"settings", "update", "company", "--version", "1", "--input", "-", "--idempotency-key", "cli-company-update"}
	code, updated, stdout, stderr := run("owner", companyInput, args...)
	if code != 0 || stderr != "" || stdout == "" || updated["company"].(map[string]any)["version"] != float64(2) || updated["company"].(map[string]any)["legal_name"] != "Updated CLI Company" {
		t.Fatalf("update company code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	code, replayed, stdout, stderr := run("owner", companyInput, args...)
	if code != 0 || stdout == "" || stderr != "" || replayed["company"].(map[string]any)["updated_at"] != updated["company"].(map[string]any)["updated_at"] {
		t.Fatalf("company replay code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	code, _, stdout, stderr = run("owner", strings.Replace(companyInput, "Updated", "Changed", 1), args...)
	if code != 5 || stdout != "" || !strings.Contains(stderr, "conflict") {
		t.Fatalf("company conflict code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	code, body, stdout, stderr = run("owner", "", "settings", "get", "numbering", "purchase_order")
	if code != 0 || stdout == "" || stderr != "" || body["numbering"].(map[string]any)["next_value"] != float64(1) {
		t.Fatalf("get numbering code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	numberingPath := writeCLIInput(t, "numbering.json", `{"prefix":"BUY","period_rule":"yearly","next_value":5,"format":"prefix-period-sequence","format_version":1}`)
	args = []string{"settings", "update", "numbering", "purchase_order", "--version", "1", "--input", numberingPath, "--idempotency-key", "cli-numbering-update"}
	code, body, stdout, stderr = run("owner", "", args...)
	if code != 0 || stdout == "" || stderr != "" || body["numbering"].(map[string]any)["version"] != float64(2) || body["numbering"].(map[string]any)["next_value"] != float64(5) {
		t.Fatalf("update numbering code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	code, body, stdout, stderr = run("owner", "", args...)
	if code != 0 || stdout == "" || stderr != "" || body["numbering"].(map[string]any)["version"] != float64(2) {
		t.Fatalf("numbering replay code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	for _, test := range []struct {
		name, token, stdin string
		args               []string
		code               int
		stderr             string
	}{
		{"zero company version", "owner", companyInput, []string{"settings", "update", "company", "--version", "0", "--input", "-", "--idempotency-key", "key"}, 2, "usage:"},
		{"blank company key", "owner", companyInput, []string{"settings", "update", "company", "--version", "1", "--input", "-", "--idempotency-key", " "}, 2, "usage:"},
		{"missing company input", "owner", "", []string{"settings", "update", "company", "--version", "1", "--idempotency-key", "key"}, 2, "usage:"},
		{"zero numbering version", "owner", "", []string{"settings", "update", "numbering", "purchase_order", "--version", "0", "--input", numberingPath, "--idempotency-key", "key"}, 2, "usage:"},
		{"blank numbering key", "owner", "", []string{"settings", "update", "numbering", "purchase_order", "--version", "1", "--input", numberingPath, "--idempotency-key", " "}, 2, "usage:"},
		{"wrong output", "owner", "", []string{"settings", "get", "company", "--output", "table"}, 2, "usage:"},
		{"extra get argument", "owner", "", []string{"settings", "get", "company", "extra"}, 2, "usage:"},
		{"authentication", "wrong", "", []string{"settings", "get", "company"}, 3, "authentication_required"},
		{"role", "preparer", "", []string{"settings", "update", "numbering", "purchase_order", "--version", "2", "--input", numberingPath, "--idempotency-key", "role"}, 3, "permission_denied"},
		{"stale", "owner", "", []string{"settings", "update", "numbering", "purchase_order", "--version", "1", "--input", numberingPath, "--idempotency-key", "stale"}, 5, "conflict"},
	} {
		t.Run(test.name, func(t *testing.T) {
			code, _, stdout, stderr := run(test.token, test.stdin, test.args...)
			if code != test.code || stdout != "" || !strings.Contains(stderr, test.stderr) {
				t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
		})
	}
}
