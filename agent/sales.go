package agent

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

func (c *CLI) sales(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return c.usage()
	}
	command := args[0]
	switch command {
	case "create":
		return c.salesEdit(ctx, command, "", args[1:])
	case "list":
		return c.salesList(ctx, args[1:])
	case "get", "pdf":
		if len(args) < 2 {
			return c.usage()
		}
		if command == "pdf" {
			return c.salesPDF(ctx, args[1], args[2:])
		}
		return c.salesGet(ctx, args[1], args[2:])
	case "update":
		if len(args) < 2 {
			return c.usage()
		}
		return c.salesEdit(ctx, command, args[1], args[2:])
	case "issue", "accept", "reject", "convert", "void":
		if len(args) < 2 {
			return c.usage()
		}
		return c.salesAction(ctx, command, args[1], args[2:])
	default:
		return c.usage()
	}
}

func (c *CLI) salesEdit(ctx context.Context, command, id string, args []string) int {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	input := flags.String("input", "", "JSON input file, or - for stdin")
	key := flags.String("idempotency-key", "", "company-scoped idempotency key")
	output := flags.String("output", "json", "output format (json)")
	var version uint64
	if command == "update" {
		flags.Uint64Var(&version, "version", 0, "expected sales document version")
	}
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *output != "json" || *input == "" || (command == "update" && version == 0) || flags.NArg() != 0 {
		return c.usage()
	}
	body, err := c.readInput(*input)
	if err != nil {
		fmt.Fprintln(c.Stderr, err)
		return 2
	}
	path := "/api/v1/sales"
	method := http.MethodPost
	if command == "update" {
		body, err = withExpectedVersion(body, version)
		if err != nil {
			fmt.Fprintln(c.Stderr, "invalid input JSON:", err)
			return 2
		}
		path += "/" + url.PathEscape(id)
		method = http.MethodPatch
	}
	return c.request(ctx, method, path, body, *key)
}

func (c *CLI) salesList(ctx context.Context, args []string) int {
	flags := flag.NewFlagSet("list", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	documentType := flags.String("type", "", "quotation, invoice, receipt, tax_invoice, credit_note, or debit_note")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *output != "json" || flags.NArg() != 0 {
		return c.usage()
	}
	values := url.Values{}
	if *documentType != "" {
		values.Set("type", *documentType)
	}
	path := "/api/v1/sales"
	if len(values) != 0 {
		path += "?" + values.Encode()
	}
	return c.request(ctx, http.MethodGet, path, nil, "")
}

func (c *CLI) salesAction(ctx context.Context, command, id string, args []string) int {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	version := flags.Uint64("version", 0, "expected sales document version")
	number := flags.String("number", "", "sales document number (issue only; quotation issue means sent)")
	reason := flags.String("reason", "", "action reason (required for reject and void)")
	key := flags.String("idempotency-key", "", "company-scoped idempotency key")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *version == 0 || strings.TrimSpace(*key) == "" || *output != "json" || flags.NArg() != 0 ||
		((command == "reject" || command == "void") && strings.TrimSpace(*reason) == "") {
		return c.usage()
	}
	input := map[string]any{"expected_version": *version}
	if *number != "" {
		input["number"] = *number
	}
	if *reason != "" {
		input["reason"] = *reason
	}
	body, _ := json.Marshal(input)
	path := "/api/v1/sales/" + url.PathEscape(id) + "/" + command
	return c.request(ctx, http.MethodPost, path, body, *key)
}

func (c *CLI) salesGet(ctx context.Context, id string, args []string) int {
	flags := flag.NewFlagSet("get", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *output != "json" || flags.NArg() != 0 {
		return c.usage()
	}
	return c.request(ctx, http.MethodGet, "/api/v1/sales/"+url.PathEscape(id), nil, "")
}
