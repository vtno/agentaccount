package httpapi

import (
	"embed"
	"html/template"
	"net/http"
	"slices"
	"time"

	"agentaccount/accounting"
	"agentaccount/masterdata"
	"agentaccount/party"
)

//go:embed templates/*.html static
var assets embed.FS

type Server struct {
	expenses         *accounting.Expenses
	payments         *accounting.Payments
	incomingPayments *accounting.IncomingPayments
	purchases        *accounting.Purchases
	sales            *accounting.Sales
	purchasePDFs     *accounting.PurchasePDFs
	salesPDFs        *accounting.SalesPDFs
	exports          *accounting.AccountingExports
	dashboard        *accounting.DashboardService
	attachments      *accounting.Attachments
	settings         *accounting.CompanySettings
	contacts         *party.Contacts
	items            *masterdata.Items
	projects         *masterdata.Projects
	categories       *masterdata.Categories
	paymentAccounts  *masterdata.PaymentAccounts
	auth             Authenticator
	templates        *template.Template
	sessions         sessionStore
	now              func() time.Time
}

type Services struct {
	Expenses         *accounting.Expenses
	Payments         *accounting.Payments
	IncomingPayments *accounting.IncomingPayments
	Purchases        *accounting.Purchases
	Sales            *accounting.Sales
	PurchasePDFs     *accounting.PurchasePDFs
	SalesPDFs        *accounting.SalesPDFs
	Exports          *accounting.AccountingExports
	Dashboard        *accounting.DashboardService
	Attachments      *accounting.Attachments
	Settings         *accounting.CompanySettings
	Contacts         *party.Contacts
	Items            *masterdata.Items
	Projects         *masterdata.Projects
	Categories       *masterdata.Categories
	PaymentAccounts  *masterdata.PaymentAccounts
	Auth             Authenticator
}

func New(expenses *accounting.Expenses, auth Authenticator) (*Server, error) {
	templates, err := template.New("pages").Funcs(template.FuncMap{
		"dict": func(values ...any) map[string]any {
			result := map[string]any{}
			for i := 0; i+1 < len(values); i += 2 {
				key, _ := values[i].(string)
				result[key] = values[i+1]
			}
			return result
		},
		"contains":      slices.Contains[[]string, string],
		"payableAmount": formatPayableAmount,
	}).ParseFS(assets, "templates/*.html")
	if err != nil {
		return nil, err
	}
	return &Server{expenses: expenses, auth: auth, templates: templates, now: time.Now}, nil
}

func NewWithPayments(expenses *accounting.Expenses, payments *accounting.Payments, auth Authenticator) (*Server, error) {
	return NewWithServices(Services{Expenses: expenses, Payments: payments, Auth: auth})
}

func NewWithPaymentsAndPurchases(expenses *accounting.Expenses, payments *accounting.Payments, purchases *accounting.Purchases, auth Authenticator) (*Server, error) {
	return NewWithServices(Services{Expenses: expenses, Payments: payments, Purchases: purchases, Auth: auth})
}

func NewWithServices(services Services) (*Server, error) {
	server, err := New(services.Expenses, services.Auth)
	if err != nil {
		return nil, err
	}
	server.payments = services.Payments
	server.incomingPayments = services.IncomingPayments
	server.purchases = services.Purchases
	server.sales = services.Sales
	server.purchasePDFs = services.PurchasePDFs
	server.salesPDFs = services.SalesPDFs
	server.exports = services.Exports
	server.dashboard = services.Dashboard
	server.attachments = services.Attachments
	server.settings = services.Settings
	server.contacts = services.Contacts
	server.items = services.Items
	server.projects = services.Projects
	server.categories = services.Categories
	server.paymentAccounts = services.PaymentAccounts
	return server, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	for _, sheet := range []string{
		"tokens.css",
		"base.css",
		"layout.css",
		"components/buttons.css",
		"components/cards.css",
		"components/forms.css",
		"components/filters.css",
		"components/tables.css",
		"pages/login.css",
		"pages/dashboard.css",
		"pages/payments.css",
		"pages/payables.css",
		"pages/detail.css",
		"pages/settings.css",
	} {
		mux.HandleFunc("GET /static/css/"+sheet, func(w http.ResponseWriter, _ *http.Request) {
			content, _ := assets.ReadFile("static/css/" + sheet)
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
			_, _ = w.Write(content)
		})
	}
	for _, font := range []string{"NotoSansThai-Regular.ttf", "NotoSansThai-Bold.ttf", "NotoSans-Regular.ttf", "NotoSans-Bold.ttf"} {
		mux.HandleFunc("GET /static/"+font, func(w http.ResponseWriter, _ *http.Request) {
			content, _ := assets.ReadFile("static/" + font)
			w.Header().Set("Content-Type", "font/ttf")
			_, _ = w.Write(content)
		})
	}
	mux.HandleFunc("GET /static/app.js", s.staticAppJS)
	mux.HandleFunc("GET /static/htmx.min.js", s.staticHTMX)
	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("POST /logout", s.logout)
	api := newAPIRouter("/api/v1").
		Use(s.requireAPIAuth).
		Mount(s.dashboardAPIRoutes).
		Mount(s.exportAPIRoutes).
		Mount(s.attachmentAPIRoutes).
		Mount(s.contactsAPIRoutes).
		Mount(s.masterDataAPIRoutes).
		Mount(s.settingsAPIRoutes).
		Mount(s.purchaseAPIRoutes).
		Mount(s.salesAPIRoutes).
		Mount(s.paymentAPIRoutes).
		Mount(s.incomingPaymentAPIRoutes).
		Mount(s.expenseAPIRoutes)
	mux.Handle("/api/v1/", api)
	web := newWebRouter(s).
		Use(redirectRoot, s.requireWebSession, normalizeTrailingSlash, stripHeadAllow).
		Mount(s.dashboardWebRoutes).
		Mount(s.attachmentWebRoutes).
		Mount(s.exportsWebRoutes).
		Mount(s.contactsWebRoutes).
		Mount(s.masterDataWebRoutes).
		Mount(s.settingsWebRoutes).
		Mount(s.paymentWebRoutes).
		Mount(s.salesWebRoutes).
		Mount(s.purchaseWebRoutes).
		Mount(s.expenseWebRoutes)
	mux.Handle("/", web)
	return securityHeaders(mux)
}

func (s *Server) staticAppJS(w http.ResponseWriter, _ *http.Request) {
	content, _ := assets.ReadFile("static/app.js")
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	_, _ = w.Write(content)
}

func (s *Server) staticHTMX(w http.ResponseWriter, _ *http.Request) {
	content, _ := assets.ReadFile("static/htmx-2.0.4.min.js")
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	_, _ = w.Write(content)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store, max-age=0")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; base-uri 'self'; frame-ancestors 'none'; form-action 'self'")
		next.ServeHTTP(w, r)
	})
}
