package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
)

type CLI struct {
	BaseURL string
	Token   string
	AgentID string
	Client  *http.Client
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
}

func (c *CLI) Run(ctx context.Context, args []string) int {
	if len(args) < 2 {
		return c.usage()
	}
	if args[0] != "dashboard" && args[0] != "expense" && args[0] != "payment" && args[0] != "payments" && args[0] != "payable" && args[0] != "purchase" && args[0] != "sales" && args[0] != "receipt" && args[0] != "tax-invoice" && args[0] != "credit-note" && args[0] != "debit-note" && args[0] != "attachment" && args[0] != "settings" && args[0] != "contacts" &&
		args[0] != "items" && args[0] != "projects" && args[0] != "categories" && args[0] != "payment-accounts" && args[0] != "export" {
		return c.usage()
	}
	if c.Token == "" {
		fmt.Fprintln(c.Stderr, "AGENTACCOUNT_TOKEN is required")
		return 3
	}
	if args[0] == "dashboard" {
		return c.dashboard(ctx, args[1:])
	}
	if args[0] == "export" {
		return c.export(ctx, args[1:])
	}
	if args[0] == "payment" {
		return c.payment(ctx, args[1:])
	}
	if args[0] == "payments" {
		return c.payments(ctx, args[1:])
	}
	if args[0] == "payable" {
		return c.payable(ctx, args[1:])
	}
	if args[0] == "purchase" {
		return c.purchase(ctx, args[1:])
	}
	if args[0] == "sales" {
		return c.sales(ctx, args[1:])
	}
	if args[0] == "receipt" || args[0] == "tax-invoice" || args[0] == "credit-note" || args[0] == "debit-note" {
		return c.fiscal(ctx, args[0], args[1:])
	}
	if args[0] == "attachment" {
		return c.attachment(ctx, args[1:])
	}
	if args[0] == "settings" {
		return c.settings(ctx, args[1:])
	}
	if args[0] == "contacts" {
		return c.contacts(ctx, args[1:])
	}
	if args[0] == "items" || args[0] == "projects" || args[0] == "categories" || args[0] == "payment-accounts" {
		return c.masterData(ctx, args[0], args[1:])
	}
	command := args[1]
	if command == "approved-total" {
		return c.approvedTotal(ctx, args[2:])
	}
	if command == "list" {
		return c.list(ctx, args[2:])
	}
	if command == "get" && len(args) == 3 {
		return c.request(ctx, http.MethodGet, "/api/v1/expenses/"+url.PathEscape(args[2]), nil, "")
	}
	if (command == "create" || command == "update") && len(args) >= 3 {
		return c.edit(ctx, command, args[2:])
	}
	if (command == "submit" || command == "approve" || command == "reject") && len(args) >= 3 {
		return c.transition(ctx, command, args[2:])
	}
	if (command == "link" || command == "unlink") && len(args) >= 3 {
		return c.linkPurchase(ctx, command, args[2:])
	}
	return c.usage()
}

func (c *CLI) usage() int {
	fmt.Fprintln(c.Stderr, "usage: agentaccount dashboard get [--from YYYY-MM-DD] [--to YYYY-MM-DD] [--date-basis document_date|tax_date] [--time-zone TZ] [--output json]")
	fmt.Fprintln(c.Stderr, "       agentaccount export preview|create|get|download [ID] [flags]")
	fmt.Fprintln(c.Stderr, "       agentaccount expense create|list|get|update|link|unlink|submit|approve|reject|approved-total [flags]")
	fmt.Fprintln(c.Stderr, "       agentaccount payment create|settle-withholding|reverse|get|history [flags]")
	fmt.Fprintln(c.Stderr, "       agentaccount payments incoming preview|record|get|history|balance|reverse [flags]")
	fmt.Fprintln(c.Stderr, "       agentaccount payable list [flags]")
	fmt.Fprintln(c.Stderr, "       agentaccount purchase create|list|get|update|issue|close|void|receive|pdf [flags]")
	fmt.Fprintln(c.Stderr, "       agentaccount sales create|list|get|update|issue|accept|reject|convert|void|pdf [flags]")
	fmt.Fprintln(c.Stderr, "       agentaccount receipt create|list|get|audit|issue|void|pdf [flags]")
	fmt.Fprintln(c.Stderr, "       agentaccount tax-invoice create|list|get|audit|issue|void|pdf [flags]")
	fmt.Fprintln(c.Stderr, "       agentaccount credit-note create|list|get|audit|issue|void|pdf [flags]")
	fmt.Fprintln(c.Stderr, "       agentaccount debit-note create|list|get|audit|issue|void|pdf [flags]")
	fmt.Fprintln(c.Stderr, "       agentaccount attachment upload|list|get|download [ID] [flags]")
	fmt.Fprintln(c.Stderr, "       agentaccount settings get|update company|numbering [TYPE] [flags]")
	fmt.Fprintln(c.Stderr, "       agentaccount settings asset list|upload [logo|signature|stamp] [flags]")
	fmt.Fprintln(c.Stderr, "       agentaccount contacts list|create [flags]")
	fmt.Fprintln(c.Stderr, "       agentaccount items|projects|categories|payment-accounts list|create [flags]")
	return 2
}

func (c *CLI) edit(ctx context.Context, command string, args []string) int {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	input := flags.String("input", "", "JSON input file, or - for stdin")
	key := flags.String("idempotency-key", "", "company-scoped idempotency key")
	output := flags.String("output", "json", "output format (json)")
	version := flags.Uint64("version", 0, "expected expense version (update only)")
	start := 1
	if command == "create" {
		start = 0
	}
	if err := flags.Parse(args[start:]); err != nil {
		return 2
	}
	if *output != "json" || *input == "" || (command == "update" && *version == 0) {
		return c.usage()
	}
	body, err := c.readInput(*input)
	if err != nil {
		fmt.Fprintln(c.Stderr, err)
		return 2
	}
	path := "/api/v1/expenses"
	method := http.MethodPost
	if command == "update" {
		body, err = withExpectedVersion(body, *version)
		if err != nil {
			fmt.Fprintln(c.Stderr, "invalid input JSON:", err)
			return 2
		}
		path += "/" + url.PathEscape(args[0])
		method = http.MethodPatch
	}
	return c.request(ctx, method, path, body, *key)
}

func (c *CLI) transition(ctx context.Context, command string, args []string) int {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	version := flags.Uint64("version", 0, "expected expense version")
	key := flags.String("idempotency-key", "", "company-scoped idempotency key")
	reason := flags.String("reason", "", "rejection reason")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args[1:]); err != nil {
		return 2
	}
	if *version == 0 || *output != "json" || (command == "reject" && strings.TrimSpace(*reason) == "") {
		return c.usage()
	}
	body, _ := json.Marshal(map[string]any{"expected_version": *version, "reason": *reason})
	path := "/api/v1/expenses/" + url.PathEscape(args[0]) + "/" + command
	return c.request(ctx, http.MethodPost, path, body, *key)
}

func (c *CLI) linkPurchase(ctx context.Context, command string, args []string) int {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	purchaseOrderID := flags.String("purchase-order", "", "purchase order ID (link only)")
	version := flags.Uint64("version", 0, "expected expense version")
	key := flags.String("idempotency-key", "", "company-scoped idempotency key")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args[1:]); err != nil {
		return 2
	}
	if *version == 0 || strings.TrimSpace(*key) == "" || *output != "json" || (command == "link" && strings.TrimSpace(*purchaseOrderID) == "") {
		return c.usage()
	}
	target := ""
	if command == "link" {
		target = *purchaseOrderID
	}
	body, _ := json.Marshal(map[string]any{"expected_version": *version, "purchase_order_id": target})
	path := "/api/v1/expenses/" + url.PathEscape(args[0]) + "/purchase-order"
	return c.request(ctx, http.MethodPut, path, body, *key)
}

func (c *CLI) list(ctx context.Context, args []string) int {
	flags := flag.NewFlagSet("list", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	status := flags.String("status", "", "status filter")
	query := flags.String("query", "", "search text")
	party := flags.String("party", "", "supplier ID or exact legal name")
	project := flags.String("project", "", "project filter")
	sortOption := flags.String("sort", "document_date_desc", "document_date_desc, document_date_asc, supplier_asc, gross_asc, or gross_desc")
	page := flags.Int("page", 1, "one-based result page")
	pageSize := flags.Int("page-size", 20, "results per page (1-100)")
	from := flags.String("from", "", "first supplier document date (YYYY-MM-DD)")
	to := flags.String("to", "", "last supplier document date (YYYY-MM-DD)")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *output != "json" || *page < 1 || *pageSize < 1 || *pageSize > 100 {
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
	return c.request(ctx, http.MethodGet, "/api/v1/expenses?"+values.Encode(), nil, "")
}

func (c *CLI) approvedTotal(ctx context.Context, args []string) int {
	flags := flag.NewFlagSet("approved-total", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	from := flags.String("from", "", "first supplier document date (YYYY-MM-DD)")
	to := flags.String("to", "", "last supplier document date (YYYY-MM-DD)")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *output != "json" {
		return c.usage()
	}
	values := url.Values{}
	if *from != "" {
		values.Set("from", *from)
	}
	if *to != "" {
		values.Set("to", *to)
	}
	return c.request(ctx, http.MethodGet, "/api/v1/reports/approved-expenses?"+values.Encode(), nil, "")
}

func withExpectedVersion(body []byte, version uint64) ([]byte, error) {
	var object map[string]any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&object); err != nil {
		return nil, err
	}
	if object == nil {
		return nil, errors.New("input must be a JSON object")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, errors.New("input must contain exactly one JSON object")
	}
	object["expected_version"] = version
	return json.Marshal(object)
}

func (c *CLI) readInput(path string) ([]byte, error) {
	const maxInputSize = 1 << 20
	var body []byte
	var err error
	if path == "-" {
		body, err = io.ReadAll(io.LimitReader(c.Stdin, maxInputSize+1))
	} else {
		body, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, fmt.Errorf("read input: %w", err)
	}
	if len(body) > maxInputSize {
		return nil, errors.New("input exceeds 1 MiB")
	}
	return body, nil
}

func (c *CLI) request(ctx context.Context, method, path string, body []byte, key string) int {
	response, err := c.doRequest(ctx, method, path, body, key, "application/json")
	if err != nil {
		fmt.Fprintln(c.Stderr, err)
		return 1
	}
	return c.responseResult(response)
}

func (c *CLI) responseResult(response *http.Response) int {
	defer response.Body.Close()
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		fmt.Fprintln(c.Stderr, "read response:", err)
		return 1
	}
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		if !json.Valid(responseBody) {
			fmt.Fprintln(c.Stderr, "server returned invalid JSON")
			return 1
		}
		_, err = c.Stdout.Write(responseBody)
		if err != nil {
			fmt.Fprintln(c.Stderr, "write output:", err)
			return 1
		}
		return 0
	}
	return c.responseError(response, responseBody)
}

func (c *CLI) doRequest(ctx context.Context, method, path string, body []byte, key, accept string) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	return c.doContentRequest(ctx, method, path, reader, "application/json", key, accept)
}

func (c *CLI) doContentRequest(ctx context.Context, method, path string, body io.Reader, contentType, key, accept string) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+c.Token)
	request.Header.Set("Accept", accept)
	if body != nil {
		request.Header.Set("Content-Type", contentType)
	}
	if key != "" {
		request.Header.Set("Idempotency-Key", key)
	}
	if c.AgentID != "" {
		request.Header.Set("X-Agent-ID", c.AgentID)
	}
	client := c.Client
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	return response, nil
}

func (c *CLI) responseError(response *http.Response, responseBody []byte) int {
	var failure struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(responseBody, &failure) == nil && failure.Error.Message != "" {
		fmt.Fprintf(c.Stderr, "%s: %s\n", failure.Error.Code, failure.Error.Message)
	} else {
		fmt.Fprintf(c.Stderr, "server returned %s\n", response.Status)
	}
	switch response.StatusCode {
	case http.StatusBadRequest:
		return 2
	case http.StatusUnauthorized, http.StatusForbidden:
		return 3
	case http.StatusNotFound, http.StatusGone:
		return 4
	case http.StatusConflict:
		return 5
	case http.StatusServiceUnavailable:
		return 6
	default:
		return 1
	}
}
