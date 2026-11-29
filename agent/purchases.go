package agent

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func (c *CLI) purchase(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return c.usage()
	}
	command := args[0]
	switch command {
	case "create":
		return c.purchaseEdit(ctx, command, "", args[1:])
	case "list":
		return c.purchaseList(ctx, args[1:])
	case "get":
		if len(args) < 2 {
			return c.usage()
		}
		return c.purchaseGet(ctx, args[1], args[2:])
	case "update":
		if len(args) < 2 {
			return c.usage()
		}
		return c.purchaseEdit(ctx, command, args[1], args[2:])
	case "issue":
		if len(args) < 2 {
			return c.usage()
		}
		return c.purchaseIssue(ctx, args[1], args[2:])
	case "close", "void":
		if len(args) < 2 {
			return c.usage()
		}
		return c.purchaseTransition(ctx, command, args[1], args[2:])
	case "receive":
		if len(args) < 2 {
			return c.usage()
		}
		return c.purchaseReceive(ctx, args[1], args[2:])
	case "pdf":
		if len(args) < 2 {
			return c.usage()
		}
		return c.purchasePDF(ctx, args[1], args[2:])
	default:
		return c.usage()
	}
}

func (c *CLI) purchaseEdit(ctx context.Context, command, id string, args []string) int {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	input := flags.String("input", "", "JSON input file, or - for stdin")
	key := flags.String("idempotency-key", "", "company-scoped idempotency key")
	output := flags.String("output", "json", "output format (json)")
	var version uint64
	if command == "update" {
		flags.Uint64Var(&version, "version", 0, "expected purchase order version")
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
	path := "/api/v1/purchase-orders"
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

func (c *CLI) purchaseList(ctx context.Context, args []string) int {
	flags := flag.NewFlagSet("list", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	status := flags.String("status", "", "status filter")
	query := flags.String("query", "", "search text")
	party := flags.String("party", "", "supplier ID or exact legal name")
	project := flags.String("project", "", "project filter")
	sortOption := flags.String("sort", "document_date_desc", "document_date_desc, document_date_asc, supplier_asc, gross_asc, or gross_desc")
	page := flags.Int("page", 1, "one-based result page")
	pageSize := flags.Int("page-size", 20, "results per page (1-100)")
	from := flags.String("from", "", "first purchase order date (YYYY-MM-DD)")
	to := flags.String("to", "", "last purchase order date (YYYY-MM-DD)")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *output != "json" || *page < 1 || *pageSize < 1 || *pageSize > 100 || flags.NArg() != 0 {
		return c.usage()
	}
	values := url.Values{}
	for name, value := range map[string]string{"status": *status, "q": *query, "party": *party, "project": *project, "sort": *sortOption, "from": *from, "to": *to} {
		if value != "" {
			values.Set(name, value)
		}
	}
	values.Set("page", strconv.Itoa(*page))
	values.Set("page_size", strconv.Itoa(*pageSize))
	return c.request(ctx, http.MethodGet, "/api/v1/purchase-orders?"+values.Encode(), nil, "")
}

func (c *CLI) purchaseGet(ctx context.Context, id string, args []string) int {
	flags := flag.NewFlagSet("get", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *output != "json" || flags.NArg() != 0 {
		return c.usage()
	}
	return c.request(ctx, http.MethodGet, "/api/v1/purchase-orders/"+url.PathEscape(id), nil, "")
}

func (c *CLI) purchaseIssue(ctx context.Context, id string, args []string) int {
	flags := flag.NewFlagSet("issue", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	version := flags.Uint64("version", 0, "expected purchase order version")
	number := flags.String("number", "", "purchase order number")
	reason := flags.String("reason", "", "issue reason")
	key := flags.String("idempotency-key", "", "company-scoped idempotency key")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *version == 0 || strings.TrimSpace(*key) == "" || *output != "json" || flags.NArg() != 0 {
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
	path := "/api/v1/purchase-orders/" + url.PathEscape(id) + "/issue"
	return c.request(ctx, http.MethodPost, path, body, *key)
}

func (c *CLI) purchaseTransition(ctx context.Context, command, id string, args []string) int {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	version := flags.Uint64("version", 0, "expected purchase order version")
	reason := flags.String("reason", "", command+" reason")
	key := flags.String("idempotency-key", "", "company-scoped idempotency key")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *version == 0 || strings.TrimSpace(*reason) == "" || strings.TrimSpace(*key) == "" || *output != "json" || flags.NArg() != 0 {
		return c.usage()
	}
	body, _ := json.Marshal(map[string]any{"expected_version": *version, "reason": *reason})
	path := "/api/v1/purchase-orders/" + url.PathEscape(id) + "/" + command
	return c.request(ctx, http.MethodPost, path, body, *key)
}

func (c *CLI) purchaseReceive(ctx context.Context, id string, args []string) int {
	flags := flag.NewFlagSet("receive", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	version := flags.Uint64("version", 0, "expected purchase order version")
	input := flags.String("input", "", "JSON input file, or - for stdin")
	key := flags.String("idempotency-key", "", "company-scoped idempotency key")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *version == 0 || *input == "" || strings.TrimSpace(*key) == "" || *output != "json" || flags.NArg() != 0 {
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
	path := "/api/v1/purchase-orders/" + url.PathEscape(id) + "/receipts"
	return c.request(ctx, http.MethodPost, path, body, *key)
}
