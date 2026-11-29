package agent

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"strings"
)

func (c *CLI) masterData(ctx context.Context, resource string, args []string) int {
	if len(args) == 0 {
		return c.usage()
	}
	switch args[0] {
	case "list":
		flags := flag.NewFlagSet(resource+" list", flag.ContinueOnError)
		flags.SetOutput(c.Stderr)
		output := flags.String("output", "json", "output format (json)")
		if err := flags.Parse(args[1:]); err != nil {
			return 2
		}
		if *output != "json" || flags.NArg() != 0 {
			return c.usage()
		}
		return c.request(ctx, http.MethodGet, "/api/v1/"+resource, nil, "")
	case "create":
		flags := flag.NewFlagSet(resource+" create", flag.ContinueOnError)
		flags.SetOutput(c.Stderr)
		input := flags.String("input", "", "JSON input file, or - for stdin")
		key := flags.String("idempotency-key", "", "company-scoped idempotency key")
		output := flags.String("output", "json", "output format (json)")
		if err := flags.Parse(args[1:]); err != nil {
			return 2
		}
		if strings.TrimSpace(*input) == "" || *output != "json" || flags.NArg() != 0 {
			return c.usage()
		}
		body, err := c.readInput(*input)
		if err != nil {
			fmt.Fprintln(c.Stderr, err)
			return 2
		}
		return c.request(ctx, http.MethodPost, "/api/v1/"+resource, body, *key)
	default:
		return c.usage()
	}
}
