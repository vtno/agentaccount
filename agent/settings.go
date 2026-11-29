package agent

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

func (c *CLI) settings(ctx context.Context, args []string) int {
	if len(args) >= 1 && args[0] == "asset" {
		return c.settingsAsset(ctx, args[1:])
	}
	if len(args) < 2 {
		return c.usage()
	}
	group, resource := args[0], args[1]
	if (group != "get" && group != "update") || (resource != "company" && resource != "numbering") {
		return c.usage()
	}
	if resource == "numbering" {
		if len(args) < 3 {
			return c.usage()
		}
		return c.settingsNumbering(ctx, group, args[2], args[3:])
	}
	if group == "get" {
		return c.settingsCompanyGet(ctx, args[2:])
	}
	return c.settingsCompanyUpdate(ctx, args[2:])
}

func (c *CLI) settingsCompanyGet(ctx context.Context, args []string) int {
	flags := flag.NewFlagSet("settings get company", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *output != "json" || flags.NArg() != 0 {
		return c.usage()
	}
	return c.request(ctx, http.MethodGet, "/api/v1/settings/company", nil, "")
}

func (c *CLI) settingsCompanyUpdate(ctx context.Context, args []string) int {
	flags := flag.NewFlagSet("settings update company", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	version := flags.Uint64("version", 0, "expected company version")
	input := flags.String("input", "", "JSON input file, or - for stdin")
	key := flags.String("idempotency-key", "", "company-scoped idempotency key")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *version == 0 || strings.TrimSpace(*input) == "" || strings.TrimSpace(*key) == "" || *output != "json" || flags.NArg() != 0 {
		return c.usage()
	}
	body, err := c.readInput(*input)
	if err != nil {
		fmt.Fprintln(c.Stderr, err)
		return 2
	}
	body, err = withExpectedVersion(body, *version)
	if err != nil {
		fmt.Fprintln(c.Stderr, "invalid input JSON:", err)
		return 2
	}
	return c.request(ctx, http.MethodPatch, "/api/v1/settings/company", body, *key)
}

func (c *CLI) settingsNumbering(ctx context.Context, group, documentType string, args []string) int {
	flags := flag.NewFlagSet("settings "+group+" numbering", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	output := flags.String("output", "json", "output format (json)")
	var version *uint64
	var input, key *string
	if group == "update" {
		version = flags.Uint64("version", 0, "expected numbering version")
		input = flags.String("input", "", "JSON input file, or - for stdin")
		key = flags.String("idempotency-key", "", "company-scoped idempotency key")
	}
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *output != "json" || flags.NArg() != 0 {
		return c.usage()
	}
	path := "/api/v1/settings/numbering/" + url.PathEscape(documentType)
	if group == "get" {
		return c.request(ctx, http.MethodGet, path, nil, "")
	}
	if *version == 0 || strings.TrimSpace(*input) == "" || strings.TrimSpace(*key) == "" {
		return c.usage()
	}
	body, err := c.readInput(*input)
	if err != nil {
		fmt.Fprintln(c.Stderr, err)
		return 2
	}
	body, err = withExpectedVersion(body, *version)
	if err != nil {
		fmt.Fprintln(c.Stderr, "invalid input JSON:", err)
		return 2
	}
	return c.request(ctx, http.MethodPatch, path, body, *key)
}
