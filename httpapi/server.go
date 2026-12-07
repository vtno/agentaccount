package httpapi

import (
	"embed"
	"errors"
	"html/template"
	"net/http"
	"slices"
	"strings"
	"time"

	"agentaccount/accounting"
	"agentaccount/document"
	"agentaccount/masterdata"
	"agentaccount/party"
	"agentaccount/sales"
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
	mux.HandleFunc("/api/v1/", s.handleAPI)
	mux.HandleFunc("/", s.web)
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

func (s *Server) web(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/" {
		http.Redirect(w, r, "/expenses", http.StatusSeeOther)
		return
	}
	current, ok := s.browserSession(r)
	if !ok {
		http.Redirect(w, r, "/login?next="+r.URL.RequestURI(), http.StatusSeeOther)
		return
	}
	path := strings.TrimSuffix(r.URL.Path, "/")
	if r.Method == http.MethodPost && strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
		limit, allowed := webMultipartMaxBytes(path)
		if !allowed {
			s.webError(w, r, current, errInvalidMultipart)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		if err := r.ParseMultipartForm(64 << 10); err != nil {
			var maxBytesError *http.MaxBytesError
			if errors.As(err, &maxBytesError) {
				s.webError(w, r, current, document.ErrFileTooLarge)
				return
			}
			s.webError(w, r, current, errInvalidMultipart)
			return
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
	}
	if r.Method == http.MethodPost && !s.validCSRF(r, current) {
		http.Error(w, "The form expired. Return to the record and try again.", http.StatusForbidden)
		return
	}
	switch {
	case path == "/overview" && r.Method == http.MethodGet && s.dashboard != nil:
		s.webDashboard(w, r, current)
	case path == "/dashboard" && r.Method == http.MethodGet && s.dashboard != nil:
		target := "/overview"
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
	case strings.HasPrefix(path, "/attachments/") && r.Method == http.MethodGet && s.attachments != nil:
		s.webAttachment(w, r, current, strings.TrimPrefix(path, "/attachments/"))
	case path == "/exports" && r.Method == http.MethodGet && s.exports != nil:
		s.webExports(w, r, current)
	case path == "/exports/preview" && r.Method == http.MethodPost && s.exports != nil:
		s.webExportPreview(w, r, current)
	case path == "/exports" && r.Method == http.MethodPost && s.exports != nil:
		s.webExportCreate(w, r, current)
	case strings.HasPrefix(path, "/exports/") && s.exports != nil:
		s.webExport(w, r, current, strings.TrimPrefix(path, "/exports/"))
	case path == "/contacts" && s.contacts != nil:
		s.webContacts(w, r, current)
	case path == "/items" && s.items != nil, path == "/projects" && s.projects != nil, path == "/categories" && s.categories != nil, path == "/payment-accounts" && s.paymentAccounts != nil:
		s.webMasterData(w, r, current, strings.TrimPrefix(path, "/"))
	case path == "/settings/company" && s.settings != nil:
		s.webSettingsCompany(w, r, current)
	case strings.HasPrefix(path, "/settings/company/assets/") && s.attachments != nil:
		s.webCompanyAsset(w, r, current, strings.TrimPrefix(path, "/settings/company/assets/"))
	case strings.HasPrefix(path, "/settings/numbering/") && s.settings != nil:
		s.webSettingsNumbering(w, r, current, strings.TrimPrefix(path, "/settings/numbering/"))
	case path == "/payables" && r.Method == http.MethodGet && s.payments != nil:
		s.webPayables(w, r, current, false)
	case path == "/payables/outstanding" && r.Method == http.MethodGet && s.payments != nil:
		s.webPayables(w, r, current, true)
	case path == "/payments" && r.Method == http.MethodGet && s.dashboard != nil:
		s.webPayments(w, r, current)
	case path == "/payments/incoming/new" && r.Method == http.MethodGet && s.incomingPayments != nil:
		s.webIncomingPaymentNew(w, r, current)
	case path == "/payments/incoming/preview" && r.Method == http.MethodPost && s.incomingPayments != nil:
		s.webIncomingPaymentPreview(w, r, current)
	case path == "/payments/incoming/allocations/add" && r.Method == http.MethodPost && s.incomingPayments != nil:
		s.webIncomingPaymentAllocationAdd(w, r, current)
	case path == "/payments/incoming/allocations/remove" && r.Method == http.MethodPost && s.incomingPayments != nil:
		s.webIncomingPaymentAllocationRemove(w, r, current)
	case path == "/payments/incoming" && r.Method == http.MethodPost && s.incomingPayments != nil:
		s.webIncomingPaymentCreate(w, r, current)
	case strings.HasPrefix(path, "/payments/incoming/") && s.incomingPayments != nil:
		s.webIncomingPayment(w, r, current, strings.TrimPrefix(path, "/payments/incoming/"))
	case path == "/payments/new" && r.Method == http.MethodGet && s.payments != nil:
		s.webPaymentNew(w, r, current)
	case path == "/payments/preview" && r.Method == http.MethodPost && s.payments != nil:
		s.webPaymentPreview(w, r, current)
	case path == "/payments/allocations/add" && r.Method == http.MethodPost && s.payments != nil:
		s.webPaymentAllocationAdd(w, r, current)
	case path == "/payments/allocations/remove" && r.Method == http.MethodPost && s.payments != nil:
		s.webPaymentAllocationRemove(w, r, current)
	case path == "/payments" && r.Method == http.MethodPost && s.payments != nil:
		s.webPaymentCreate(w, r, current)
	case strings.HasPrefix(path, "/payments/") && s.payments != nil:
		s.webPayment(w, r, current, strings.TrimPrefix(path, "/payments/"))
	case path == "/receipts/new" && r.Method == http.MethodGet && s.sales != nil:
		s.webFiscalNew(w, r, current, sales.TypeReceipt)
	case path == "/receipts" && r.Method == http.MethodPost && s.sales != nil:
		s.webFiscalCreate(w, r, current, sales.TypeReceipt)
	case path == "/tax-invoices/new" && r.Method == http.MethodGet && s.sales != nil:
		s.webFiscalNew(w, r, current, sales.TypeTaxInvoice)
	case path == "/tax-invoices" && r.Method == http.MethodPost && s.sales != nil:
		s.webFiscalCreate(w, r, current, sales.TypeTaxInvoice)
	case (path == "/credit-notes/new" || path == "/debit-notes/new") && r.Method == http.MethodGet && s.sales != nil:
		s.webAdjustmentNew(w, r, current, adjustmentTypeForPath(path))
	case (path == "/credit-notes" || path == "/debit-notes") && r.Method == http.MethodPost && s.sales != nil:
		s.webAdjustmentCreate(w, r, current, adjustmentTypeForPath(path))
	case (path == "/credit-notes/source" || path == "/debit-notes/source") && r.Method == http.MethodPost && s.sales != nil:
		s.webAdjustmentSource(w, r, current, adjustmentTypeForPath(path))
	case (path == "/credit-notes/preview" || path == "/debit-notes/preview") && r.Method == http.MethodPost && s.sales != nil:
		s.webAdjustmentPreview(w, r, current, adjustmentTypeForPath(path))
	case (path == "/credit-notes/lines/add" || path == "/debit-notes/lines/add") && r.Method == http.MethodPost && s.sales != nil:
		s.webAdjustmentLineChange(w, r, current, adjustmentTypeForPath(path), false)
	case (path == "/credit-notes/lines/remove" || path == "/debit-notes/lines/remove") && r.Method == http.MethodPost && s.sales != nil:
		s.webAdjustmentLineChange(w, r, current, adjustmentTypeForPath(path), true)
	case path == "/sales" && r.Method == http.MethodGet && s.sales != nil:
		s.webSales(w, r, current)
	case path == "/sales/new" && r.Method == http.MethodGet && s.sales != nil:
		s.webSaleNew(w, r, current)
	case path == "/sales" && r.Method == http.MethodPost && s.sales != nil:
		s.webSaleCreate(w, r, current)
	case path == "/sales/preview" && r.Method == http.MethodPost && s.sales != nil:
		s.webSalePreview(w, r, current)
	case path == "/sales/customer/select" && r.Method == http.MethodPost && s.sales != nil:
		s.webSaleCustomerSelect(w, r, current)
	case path == "/sales/lines/add" && r.Method == http.MethodPost && s.sales != nil:
		s.webSaleAddLine(w, r, current)
	case path == "/sales/lines/remove" && r.Method == http.MethodPost && s.sales != nil:
		s.webSaleRemoveLine(w, r, current)
	case strings.HasPrefix(path, "/sales/") && s.sales != nil:
		s.webSale(w, r, current, strings.TrimPrefix(path, "/sales/"))
	case path == "/purchases" && r.Method == http.MethodGet && s.purchases != nil:
		s.webPurchases(w, r, current)
	case path == "/purchases/new" && r.Method == http.MethodGet && s.purchases != nil:
		s.webPurchaseNew(w, r, current)
	case path == "/purchases" && r.Method == http.MethodPost && s.purchases != nil:
		s.webPurchaseCreate(w, r, current)
	case path == "/purchases/preview" && r.Method == http.MethodPost && s.purchases != nil:
		s.webPurchasePreview(w, r, current)
	case path == "/purchases/supplier/select" && r.Method == http.MethodPost && s.purchases != nil:
		s.webPurchaseSupplierSelect(w, r, current)
	case path == "/purchases/lines/add" && r.Method == http.MethodPost && s.purchases != nil:
		s.webPurchaseAddLine(w, r, current)
	case path == "/purchases/lines/remove" && r.Method == http.MethodPost && s.purchases != nil:
		s.webPurchaseRemoveLine(w, r, current)
	case strings.HasPrefix(path, "/purchases/") && s.purchases != nil:
		s.webPurchase(w, r, current, strings.TrimPrefix(path, "/purchases/"))
	case path == "/expenses" && r.Method == http.MethodGet:
		s.webList(w, r, current)
	case path == "/expenses/new" && r.Method == http.MethodGet:
		s.webNew(w, r, current)
	case path == "/expenses" && r.Method == http.MethodPost:
		s.webCreate(w, r, current)
	case path == "/expenses/preview" && r.Method == http.MethodPost:
		s.webPreview(w, r, current)
	case path == "/expenses/supplier/select" && r.Method == http.MethodPost:
		s.webExpenseSupplierSelect(w, r, current)
	case path == "/expenses/lines/add" && r.Method == http.MethodPost:
		s.webAddLine(w, r, current)
	case path == "/expenses/lines/remove" && r.Method == http.MethodPost:
		s.webRemoveLine(w, r, current)
	case strings.HasPrefix(path, "/expenses/"):
		s.webExpense(w, r, current, strings.TrimPrefix(path, "/expenses/"))
	default:
		http.NotFound(w, r)
	}
}

func webMultipartMaxBytes(path string) (int64, bool) {
	if strings.HasPrefix(path, "/settings/company/assets/") {
		return document.AssetMaxBytes + (64 << 10), true
	}
	if strings.HasSuffix(path, "/attachments") && (strings.HasPrefix(path, "/expenses/") || strings.HasPrefix(path, "/payments/")) {
		return document.EvidenceMaxBytes + (64 << 10), true
	}
	return 0, false
}
