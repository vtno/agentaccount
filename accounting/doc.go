// Package accounting coordinates cross-domain accounting use cases, role
// authorization, idempotency, and audit recording.
//
// Each workflow defines its own narrow caller-side store/renderer interface
// (e.g., ExpenseStore, SalesStore, PurchaseStore, PaymentStore,
// IncomingPaymentStore, DashboardReader, ExportReader, AttachmentStore).
//
// Entry points: Expenses, Purchases, Sales, Payments, IncomingPayments,
// DashboardService, AccountingExports, Attachments, CompanySettings,
// PurchasePDFs, and SalesPDFs.
//
// Boundary: imports domain packages only; never imports sqlite, httpapi,
// agent, pdf, xlsxexport, or storage.
package accounting
