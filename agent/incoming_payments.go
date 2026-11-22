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

func (c *CLI) payments(ctx context.Context, args []string) int {
	if len(args) < 2 || args[0] != "incoming" {
		return c.usage()
	}
	command := args[1]
	switch command {
	case "preview", "record":
		return c.incomingPaymentWrite(ctx, command, args[2:])
	case "reverse":
		if len(args) < 3 {
			return c.usage()
		}
		return c.incomingPaymentReverse(ctx, args[2], args[3:])
	case "get", "history", "balance":
		if len(args) < 3 {
			return c.usage()
		}
		return c.incomingPaymentRead(ctx, command, args[2], args[3:])
	default:
		return c.usage()
	}
}

func (c *CLI) incomingPaymentWrite(ctx context.Context, command string, args []string) int {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	input := flags.String("input", "", "JSON input file, or - for stdin")
	key := flags.String("idempotency-key", "", "company-scoped idempotency key (record only)")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *output != "json" || *input == "" || flags.NArg() != 0 || (command == "record" && strings.TrimSpace(*key) == "") || (command == "preview" && *key != "") {
		return c.usage()
	}
	body, err := c.readInput(*input)
	if err != nil {
		fmt.Fprintln(c.Stderr, err)
		return 2
	}
	path := "/api/v1/payments/incoming"
	if command == "preview" {
		path += "/preview"
	}
	return c.request(ctx, http.MethodPost, path, body, *key)
}

func (c *CLI) incomingPaymentReverse(ctx context.Context, id string, args []string) int {
	flags := flag.NewFlagSet("reverse", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	key := flags.String("idempotency-key", "", "company-scoped idempotency key")
	reason := flags.String("reason", "", "reversal reason")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *output != "json" || strings.TrimSpace(*key) == "" || strings.TrimSpace(*reason) == "" || flags.NArg() != 0 {
		return c.usage()
	}
	body, _ := json.Marshal(map[string]string{"reason": *reason})
	path := "/api/v1/payments/incoming/" + url.PathEscape(id) + "/reverse"
	return c.request(ctx, http.MethodPost, path, body, *key)
}

func (c *CLI) incomingPaymentRead(ctx context.Context, command, id string, args []string) int {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *output != "json" || flags.NArg() != 0 {
		return c.usage()
	}
	path := "/api/v1/payments/incoming/" + url.PathEscape(id)
	if command == "history" {
		path = "/api/v1/invoices/" + url.PathEscape(id) + "/payments"
	} else if command == "balance" {
		path = "/api/v1/invoices/" + url.PathEscape(id) + "/balance"
	}
	return c.request(ctx, http.MethodGet, path, nil, "")
}
