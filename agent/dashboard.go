package agent

import (
	"context"
	"flag"
	"net/http"
	"net/url"
	"strings"
)

func (c *CLI) dashboard(ctx context.Context, args []string) int {
	if len(args) < 1 || args[0] != "get" {
		return c.usage()
	}
	flags := flag.NewFlagSet("dashboard get", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	from := flags.String("from", "", "inclusive period start date (YYYY-MM-DD)")
	to := flags.String("to", "", "inclusive period end date (YYYY-MM-DD)")
	dateBasis := flags.String("date-basis", "", "sales recognition basis (document_date or tax_date)")
	timeZone := flags.String("time-zone", "", "IANA time zone (for example Asia/Bangkok)")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args[1:]); err != nil {
		return 2
	}
	if *output != "json" || flags.NArg() != 0 {
		return c.usage()
	}
	values := url.Values{}
	for name, value := range map[string]string{
		"from":       strings.TrimSpace(*from),
		"to":         strings.TrimSpace(*to),
		"date_basis": strings.TrimSpace(*dateBasis),
		"time_zone":  strings.TrimSpace(*timeZone),
	} {
		if value != "" {
			values.Set(name, value)
		}
	}
	path := "/api/v1/dashboard"
	if encoded := values.Encode(); encoded != "" {
		path += "?" + encoded
	}
	return c.request(ctx, http.MethodGet, path, nil, "")
}
