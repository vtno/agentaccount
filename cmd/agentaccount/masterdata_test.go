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

func TestRealCLIMasterData(t *testing.T) {
	binary := buildCLI(t)
	store, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"preparer": {UserID: "master-preparer", CompanyID: "master-cli-company", Role: party.RolePreparer},
		"approver": {UserID: "master-approver", CompanyID: "master-cli-company", Role: party.RoleApprover},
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
	tests := []struct {
		resource, input, result, list, id string
	}{
		{resource: "items", input: `{"description":"CLI Service","unit":"hour","default_sell_price":"100.00","default_purchase_price":"50.00","default_vat_treatment":"excluded","stock_tracked":false}`, result: "item", list: "items", id: "exp-cli-001"},
		{resource: "projects", input: `{"name":"CLI Project","code":"CLI","active":true}`, result: "project", list: "projects", id: "exp-cli-003"},
		{resource: "categories", input: `{"name":"CLI Category","code":"CLI","account_mapping":"5100","active":true,"mapping_valid_from":"","mapping_valid_to":""}`, result: "category", list: "categories", id: "exp-cli-005"},
		{resource: "payment-accounts", input: `{"display_name":"CLI Bank","method_type":"bank","bank_details":"private-cli-account"}`, result: "payment_account", list: "payment_accounts", id: "exp-cli-007"},
	}
	for _, test := range tests {
		t.Run(test.resource, func(t *testing.T) {
			args := []string{test.resource, "create", "--input", "-", "--idempotency-key", "cli-" + test.resource, "--output", "json"}
			code, created, stdout, stderr := run("preparer", test.input, args...)
			prefix := map[string]string{"items": "item", "projects": "project", "categories": "category", "payment-accounts": "payment-account"}[test.resource]
			webURL := "/" + test.resource + "#" + prefix + "-" + test.id
			if code != 0 || stdout == "" || stderr != "" || created[test.result].(map[string]any)["id"] != test.id ||
				created[test.result].(map[string]any)["web_url"] != webURL || len(created[test.result].(map[string]any)["next_actions"].([]any)) != 0 {
				t.Fatalf("create code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
			if test.resource == "payment-accounts" && strings.Contains(stdout, "private-cli-account") {
				t.Fatalf("create exposed bank details: %s", stdout)
			}
			code, replayed, stdout, stderr := run("preparer", test.input, args...)
			if code != 0 || stdout == "" || stderr != "" || replayed[test.result].(map[string]any)["id"] != test.id {
				t.Fatalf("replay code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
			code, listed, stdout, stderr := run("approver", "ignored", test.resource, "list")
			if code != 0 || stdout == "" || stderr != "" || listed["count"] != float64(1) || listed[test.list].([]any)[0].(map[string]any)["id"] != test.id {
				t.Fatalf("list code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
			if test.resource == "payment-accounts" && strings.Contains(stdout, "private-cli-account") {
				t.Fatalf("list exposed bank details: %s", stdout)
			}
			code, _, stdout, stderr = run("approver", test.input, test.resource, "create", "--input", "-")
			if code != 3 || stdout != "" || !strings.Contains(stderr, "permission_denied") {
				t.Fatalf("role code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
			code, _, stdout, stderr = run("wrong", "", test.resource, "list")
			if code != 3 || stdout != "" || !strings.Contains(stderr, "authentication_required") {
				t.Fatalf("auth code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
		})
	}
	for _, test := range []struct {
		name   string
		args   []string
		stderr string
	}{
		{name: "missing input", args: []string{"items", "create"}, stderr: "usage:"},
		{name: "wrong output", args: []string{"projects", "list", "--output", "table"}, stderr: "usage:"},
		{name: "extra argument", args: []string{"categories", "list", "extra"}, stderr: "usage:"},
		{name: "typed validation", args: []string{"payment-accounts", "create", "--input", "-"}, stderr: "method_type"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stdin := ""
			if test.name == "typed validation" {
				stdin = `{"display_name":"Card","method_type":"card"}`
			}
			code, _, stdout, stderr := run("preparer", stdin, test.args...)
			if code != 2 || stdout != "" || !strings.Contains(stderr, test.stderr) {
				t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
		})
	}
}
