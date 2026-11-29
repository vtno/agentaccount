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

func TestRealCLIContacts(t *testing.T) {
	binary := buildCLI(t)
	store, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"preparer": {UserID: "contact-preparer", CompanyID: "contact-cli-company", Role: party.RolePreparer},
		"approver": {UserID: "contact-approver", CompanyID: "contact-cli-company", Role: party.RoleApprover},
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

	input := `{"role":"both","legal_name":"CLI Fictional Partner","display_name":"CLI Partner","tax_id":"0105557777777","branch":"00000","address":"2 Fictional Road","email":"partner@example.test","phone":"02-000-0000","default_payment_terms":"15 days"}`
	args := []string{"contacts", "create", "--input", "-", "--idempotency-key", "cli-contact-create", "--output", "json"}
	code, created, stdout, stderr := run("preparer", input, args...)
	contact := created["contact"].(map[string]any)
	if code != 0 || stdout == "" || stderr != "" || contact["id"] != "exp-cli-001" || contact["role"] != "both" || contact["version"] != float64(1) ||
		contact["web_url"] != "/contacts#contact-exp-cli-001" {
		t.Fatalf("create code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	code, replayed, stdout, stderr := run("preparer", input, args...)
	if code != 0 || stdout == "" || stderr != "" || replayed["contact"].(map[string]any)["id"] != contact["id"] {
		t.Fatalf("replay code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	code, listed, stdout, stderr := run("approver", "ignored", "contacts", "list")
	if code != 0 || stdout == "" || stderr != "" || listed["count"] != float64(1) || listed["contacts"].([]any)[0].(map[string]any)["id"] != contact["id"] ||
		listed["contacts"].([]any)[0].(map[string]any)["web_url"] != contact["web_url"] {
		t.Fatalf("list code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	for _, test := range []struct {
		name, token, stdin string
		args               []string
		code               int
		stderr             string
	}{
		{name: "changed replay", token: "preparer", stdin: strings.Replace(input, "CLI Partner", "Changed", 1), args: args, code: 5, stderr: "conflict"},
		{name: "typed validation", token: "preparer", stdin: `{"role":"vendor","legal_name":"Name"}`, args: []string{"contacts", "create", "--input", "-"}, code: 2, stderr: "role"},
		{name: "role", token: "approver", stdin: input, args: []string{"contacts", "create", "--input", "-"}, code: 3, stderr: "permission_denied"},
		{name: "authentication", token: "wrong", args: []string{"contacts", "list"}, code: 3, stderr: "authentication_required"},
		{name: "missing input", token: "preparer", args: []string{"contacts", "create"}, code: 2, stderr: "usage:"},
		{name: "wrong output", token: "preparer", args: []string{"contacts", "list", "--output", "table"}, code: 2, stderr: "usage:"},
		{name: "extra argument", token: "preparer", args: []string{"contacts", "list", "extra"}, code: 2, stderr: "usage:"},
	} {
		t.Run(test.name, func(t *testing.T) {
			code, _, stdout, stderr := run(test.token, test.stdin, test.args...)
			if code != test.code || stdout != "" || !strings.Contains(stderr, test.stderr) {
				t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
		})
	}
}
