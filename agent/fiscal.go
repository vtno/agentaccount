package agent

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

func (c *CLI) fiscal(ctx context.Context, kind string, args []string) int {
	if len(args) == 0 {
		return c.usage()
	}
	command := args[0]
	switch command {
	case "create":
		return c.fiscalCreate(ctx, kind, args[1:])
	case "list":
		return c.fiscalList(ctx, kind, args[1:])
	case "get", "issue", "void":
		if len(args) < 2 {
			return c.usage()
		}
		if command == "get" {
			return c.salesGet(ctx, args[1], args[2:])
		}
		return c.salesAction(ctx, command, args[1], args[2:])
	default:
		return c.usage()
	}
}

func (c *CLI) fiscalCreate(ctx context.Context, kind string, args []string) int {
	flags := flag.NewFlagSet(kind+" create", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	input := flags.String("input", "", "JSON input file, or - for stdin")
	key := flags.String("idempotency-key", "", "company-scoped idempotency key")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *input == "" || strings.TrimSpace(*key) == "" || *output != "json" || flags.NArg() != 0 {
		return c.usage()
	}
	body, err := c.readInput(*input)
	if err != nil {
		fmt.Fprintln(c.Stderr, err)
		return 2
	}
	collection := "/api/v1/receipts"
	if kind == "tax-invoice" {
		collection = "/api/v1/tax-invoices"
	}
	return c.request(ctx, http.MethodPost, collection, body, *key)
}

func (c *CLI) fiscalList(ctx context.Context, kind string, args []string) int {
	flags := flag.NewFlagSet(kind+" list", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *output != "json" || flags.NArg() != 0 {
		return c.usage()
	}
	documentType := "receipt"
	if kind == "tax-invoice" {
		documentType = "tax_invoice"
	}
	return c.request(ctx, http.MethodGet, "/api/v1/sales?type="+url.QueryEscape(documentType), nil, "")
}
