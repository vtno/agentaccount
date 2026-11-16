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

func (c *CLI) payment(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return c.usage()
	}
	switch args[0] {
	case "create", "settle-withholding":
		return c.paymentCreate(ctx, args[0], args[1:])
	case "reverse":
		if len(args) < 2 {
			return c.usage()
		}
		return c.paymentReverse(ctx, args[1], args[2:])
	case "get", "history":
		if len(args) < 2 {
			return c.usage()
		}
		return c.paymentRead(ctx, args[0], args[1], args[2:])
	default:
		return c.usage()
	}
}

func (c *CLI) paymentCreate(ctx context.Context, command string, args []string) int {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	input := flags.String("input", "", "JSON input file, or - for stdin")
	key := flags.String("idempotency-key", "", "company-scoped idempotency key")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *output != "json" || *input == "" || flags.NArg() != 0 {
		return c.usage()
	}
	body, err := c.readInput(*input)
	if err != nil {
		fmt.Fprintln(c.Stderr, err)
		return 2
	}
	path := "/api/v1/payments"
	if command == "settle-withholding" {
		path += "/withholding-settlements"
	}
	return c.request(ctx, http.MethodPost, path, body, *key)
}

func (c *CLI) paymentReverse(ctx context.Context, id string, args []string) int {
	flags := flag.NewFlagSet("reverse", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	key := flags.String("idempotency-key", "", "company-scoped idempotency key")
	reason := flags.String("reason", "", "reversal reason")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *output != "json" || strings.TrimSpace(*reason) == "" || flags.NArg() != 0 {
		return c.usage()
	}
	body, _ := json.Marshal(map[string]string{"reason": *reason})
	path := "/api/v1/payments/" + url.PathEscape(id) + "/reverse"
	return c.request(ctx, http.MethodPost, path, body, *key)
}

func (c *CLI) paymentRead(ctx context.Context, command, id string, args []string) int {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *output != "json" || flags.NArg() != 0 {
		return c.usage()
	}
	path := "/api/v1/payments/" + url.PathEscape(id)
	if command == "history" {
		path = "/api/v1/expenses/" + url.PathEscape(id) + "/payments"
	}
	return c.request(ctx, http.MethodGet, path, nil, "")
}

func (c *CLI) payable(ctx context.Context, args []string) int {
	if len(args) == 0 || args[0] != "list" {
		return c.usage()
	}
	flags := flag.NewFlagSet("list", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	status := flags.String("status", "", "unpaid, partially_paid, or settled")
	party := flags.String("party", "", "supplier ID or exact legal name")
	sortOption := flags.String("sort", "document_date_desc", "payable sort order")
	page := flags.Int("page", 1, "one-based result page")
	pageSize := flags.Int("page-size", 20, "results per page (1-100)")
	from := flags.String("from", "", "first supplier document date (YYYY-MM-DD)")
	to := flags.String("to", "", "last supplier document date (YYYY-MM-DD)")
	outstanding := flags.Bool("outstanding", false, "exclude settled payables")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args[1:]); err != nil {
		return 2
	}
	if *output != "json" || *page < 1 || *pageSize < 1 || *pageSize > 100 || flags.NArg() != 0 {
		return c.usage()
	}
	values := url.Values{}
	for name, value := range map[string]string{"status": *status, "party": *party, "sort": *sortOption, "from": *from, "to": *to} {
		if value != "" {
			values.Set(name, value)
		}
	}
	values.Set("page", strconv.Itoa(*page))
	values.Set("page_size", strconv.Itoa(*pageSize))
	path := "/api/v1/payables"
	if *outstanding {
		path += "/outstanding"
	}
	return c.request(ctx, http.MethodGet, path+"?"+values.Encode(), nil, "")
}
