package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"agentaccount/accounting"
	"agentaccount/agent"
	"agentaccount/document"
	"agentaccount/httpapi"
	"agentaccount/masterdata"
	"agentaccount/party"
	"agentaccount/pdf"
	"agentaccount/sqlite"
	"agentaccount/storage"
	"agentaccount/xlsxexport"
)

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now().UTC() }

type randomIDs struct{}

func (randomIDs) NewID() (string, error) {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return "exp_" + hex.EncodeToString(bytes), nil
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: agentaccount serve [-addr 127.0.0.1:8080] [-db FILE] [-storage-dir DIR] | dashboard|expense|payment|payments|payable|purchase|sales|receipt|tax-invoice|credit-note|debit-note|settings|attachment|contacts|items|projects|categories|payment-accounts|export COMMAND [flags]")
		return 2
	}
	if args[0] == "serve" {
		return serve(args[1:])
	}
	environment := func(name, fallback string) string {
		if value := os.Getenv(name); value != "" {
			return value
		}
		return fallback
	}
	cli := agent.CLI{
		BaseURL: environment("AGENTACCOUNT_URL", "http://127.0.0.1:8080"),
		Token:   os.Getenv("AGENTACCOUNT_TOKEN"), AgentID: os.Getenv("AGENTACCOUNT_AGENT_ID"),
		Client: &http.Client{Timeout: 30 * time.Second}, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
	}
	return cli.Run(context.Background(), args)
}

func newHandler(store *sqlite.Store, auth httpapi.Authenticator, clock accounting.Clock, ids accounting.IDGenerator) (http.Handler, error) {
	return newHandlerWithFiles(store, auth, clock, ids, nil)
}

func newHandlerWithFiles(store *sqlite.Store, auth httpapi.Authenticator, clock accounting.Clock, ids accounting.IDGenerator, files document.FileStore) (http.Handler, error) {
	expenses := accounting.NewExpensesWithPurchase(store, store, clock, ids)
	payments := accounting.NewPayments(store, clock, ids)
	incomingPayments := accounting.NewIncomingPayments(store, clock, ids)
	purchases := accounting.NewPurchases(store, clock, ids)
	sales := accounting.NewSales(store, clock, ids)
	renderer := pdf.NewRenderer()
	purchasePDFs := accounting.NewPurchasePDFs(store, renderer)
	salesPDFs := accounting.NewSalesPDFs(store, renderer)
	exports := accounting.NewAccountingExports(store, xlsxexport.NewRenderer(), store, clock, ids)
	dashboard := accounting.NewDashboard(store, clock)
	var attachments *accounting.Attachments
	if files != nil {
		attachments = accounting.NewAttachments(store, files, clock, ids)
		purchasePDFs = accounting.NewPurchasePDFsWithAssets(store, renderer, attachments)
		salesPDFs = accounting.NewSalesPDFsWithAssets(store, renderer, attachments)
	}
	settings := accounting.NewCompanySettings(store, clock, ids)
	contacts := party.NewContacts(store, clock, ids)
	items := masterdata.NewItems(store, clock, ids)
	projects := masterdata.NewProjects(store, clock, ids)
	categories := masterdata.NewCategories(store, clock, ids)
	paymentAccounts := masterdata.NewPaymentAccounts(store, clock, ids)
	handler, err := httpapi.NewWithServices(httpapi.Services{
		Expenses: expenses, Payments: payments, IncomingPayments: incomingPayments, Purchases: purchases, Sales: sales, PurchasePDFs: purchasePDFs, SalesPDFs: salesPDFs, Exports: exports, Dashboard: dashboard, Attachments: attachments, Settings: settings, Contacts: contacts,
		Items: items, Projects: projects, Categories: categories, PaymentAccounts: paymentAccounts, Auth: auth,
	})
	if err != nil {
		return nil, err
	}
	return handler.Handler(), nil
}

func serve(args []string) int {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	address := flags.String("addr", "127.0.0.1:8080", "HTTP listen address (loopback by default)")
	database := flags.String("db", "agentaccount.db", "SQLite database file")
	storageDirectory := flags.String("storage-dir", "storage", "local private attachment directory")
	flags.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: agentaccount serve [-addr 127.0.0.1:8080] [-db FILE] [-storage-dir DIR]")
		fmt.Fprintln(os.Stderr, "Local demo: sign in at /login as a fictional preparer, approver, owner, or accountant.")
		fmt.Fprintln(os.Stderr, "CLI tokens: demo-preparer, demo-approver, demo-owner, or demo-accountant in AGENTACCOUNT_TOKEN.")
		fmt.Fprintln(os.Stderr, "Use real authentication and TLS before any non-local deployment.")
	}
	if err := flags.Parse(args); err != nil {
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	store, err := sqlite.Open(ctx, *database)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open database:", err)
		return 1
	}
	defer store.Close()
	files, err := storage.OpenLocal(*storageDirectory)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open private storage:", err)
		return 1
	}
	defer files.Close()
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"demo-preparer":   {UserID: "user-ploy-preparer", CompanyID: "company-demo-th", Role: party.RolePreparer},
		"demo-approver":   {UserID: "user-arthit-approver", CompanyID: "company-demo-th", Role: party.RoleApprover},
		"demo-owner":      {UserID: "user-owner", CompanyID: "company-demo-th", Role: party.RoleOwner},
		"demo-accountant": {UserID: "user-accountant", CompanyID: "company-demo-th", Role: party.RoleAccountant},
	})
	handler, err := newHandlerWithFiles(store, auth, systemClock{}, randomIDs{}, files)
	if err != nil {
		fmt.Fprintln(os.Stderr, "initialize web assets:", err)
		return 1
	}
	server := &http.Server{Addr: *address, Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second}
	errorsFromServer := make(chan error, 1)
	go func() {
		fmt.Fprintf(os.Stderr, "agentaccount listening on http://%s using fictional Demo Company data\n", *address)
		errorsFromServer <- server.ListenAndServe()
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			fmt.Fprintln(os.Stderr, "shutdown:", err)
			return 1
		}
		if err := <-errorsFromServer; err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintln(os.Stderr, "server:", err)
			return 1
		}
		return 0
	case err := <-errorsFromServer:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintln(os.Stderr, "server:", err)
			return 1
		}
		return 0
	}
}
