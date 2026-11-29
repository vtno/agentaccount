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
	case "get", "audit", "issue", "void", "pdf":
		if len(args) < 2 {
			return c.usage()
		}
		if command == "get" {
			return c.salesGet(ctx, args[1], args[2:])
		}
		if command == "audit" {
			return c.fiscalAudit(ctx, args[1], args[2:])
		}
		if command == "pdf" {
			return c.salesPDF(ctx, args[1], args[2:])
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
	collection, _ := fiscalResource(kind)
	return c.request(ctx, http.MethodPost, collection, body, *key)
}

func (c *CLI) fiscalAudit(ctx context.Context, id string, args []string) int {
	flags := flag.NewFlagSet("audit", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *output != "json" || flags.NArg() != 0 {
		return c.usage()
	}
	return c.request(ctx, http.MethodGet, "/api/v1/sales/"+url.PathEscape(id)+"/audit", nil, "")
}

func fiscalResource(kind string) (collection, documentType string) {
	switch kind {
	case "tax-invoice":
		return "/api/v1/tax-invoices", "tax_invoice"
	case "credit-note":
		return "/api/v1/credit-notes", "credit_note"
	case "debit-note":
		return "/api/v1/debit-notes", "debit_note"
	default:
		return "/api/v1/receipts", "receipt"
	}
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
	_, documentType := fiscalResource(kind)
	return c.request(ctx, http.MethodGet, "/api/v1/sales?type="+url.QueryEscape(documentType), nil, "")
}
