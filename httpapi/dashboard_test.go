package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"agentaccount/accounting"
	"agentaccount/httpapi"
	"agentaccount/money"
	"agentaccount/party"
)

func seedHTTPDashboardScenario(t *testing.T, handler http.Handler) (string, string) {
	t.Helper()
	// 1. Open PO (excluded from expenses).
	po := issuePurchaseHTTP(t, handler, "dash-http-po", "PO-DASH-001")
	poGross := po["totals"].(map[string]any)["gross"].(string)

	// 2. Approved expense + outgoing partial payment + confirmed WHT.
	expenseID := approvedExpenseForPayment(t, handler, paymentFixture(expenseInput, "BILL-DASH-APPR"))
	response, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/payments", "approver-token", "dash-http-out", cashPaymentFixture(expenseID, "100.00", "5.00", "OUT-DASH-001"))
	if response.Code != http.StatusCreated {
		t.Fatalf("record outgoing payment = %d %s", response.Code, response.Body.String())
	}

	// 3. Draft expense + submitted expense for operational queues.
	if resp, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "dash-http-draft-exp", paymentFixture(expenseInput, "BILL-DASH-DRAFT")); resp.Code != http.StatusCreated {
		t.Fatalf("draft expense = %d %s", resp.Code, resp.Body.String())
	}
	subResp, subBody := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "dash-http-sub-exp", paymentFixture(expenseInput, "BILL-DASH-SUB"))
	if subResp.Code != http.StatusCreated {
		t.Fatalf("submitted create = %d %s", subResp.Code, subResp.Body.String())
	}
	subID := expenseFrom(t, subBody)["id"].(string)
	if resp, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/"+subID+"/submit", "preparer-token", "dash-http-sub-submit", `{"expected_version":1}`); resp.Code != http.StatusOK {
		t.Fatalf("submit expense = %d %s", resp.Code, resp.Body.String())
	}

	// 4. Issued invoice + incoming partial cash & confirmed WHT + credit note on different tax_date.
	invoice := issueSalesActionFixture(t, handler, "dash-http-inv", "invoice")
	invoiceID := invoice["id"].(string)
	if resp, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming", "approver-token", "dash-http-in", incomingPaymentFixture(invoiceID, "200.00", "10.00")); resp.Code != http.StatusCreated {
		t.Fatalf("incoming payment = %d %s", resp.Code, resp.Body.String())
	}
	creditInput := strings.Replace(adjustmentInput(invoiceID, "credit_note"), `"document_date":"2026-11-17"`, `"document_date":"2026-11-15"`, 1)
	creditResp, creditBody := apiRequest(t, handler, http.MethodPost, "/api/v1/credit-notes", "preparer-token", "dash-http-cn-create", creditInput)
	if creditResp.Code != http.StatusCreated {
		t.Fatalf("credit note create = %d %s", creditResp.Code, creditResp.Body.String())
	}
	creditID := salesFrom(t, creditBody)["id"].(string)
	if resp, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+creditID+"/issue", "preparer-token", "dash-http-cn-issue", `{"expected_version":1}`); resp.Code != http.StatusOK {
		t.Fatalf("credit note issue = %d %s", resp.Code, resp.Body.String())
	}
	draftCNInput := strings.Replace(adjustmentInput(invoiceID, "credit_note"), `"document_date":"2026-11-17"`, `"document_date":"2026-11-16"`, 1)
	if resp, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/credit-notes", "preparer-token", "dash-http-cn-draft", draftCNInput); resp.Code != http.StatusCreated {
		t.Fatalf("draft credit note = %d %s", resp.Code, resp.Body.String())
	}

	// 5. Overdue out-of-period invoice.
	overdueInput := strings.NewReplacer(
		`"type":"quotation"`, `"type":"invoice"`,
		`"document_date":"2026-11-14"`, `"document_date":"2026-10-01"`,
		`"due_date":"2026-11-30"`, `"due_date":"2026-10-15"`,
	).Replace(salesFixture(t, handler))
	overResp, overBody := apiRequest(t, handler, http.MethodPost, "/api/v1/sales", "preparer-token", "dash-http-over-create", overdueInput)
	if overResp.Code != http.StatusCreated {
		t.Fatalf("overdue invoice create = %d %s", overResp.Code, overResp.Body.String())
	}
	overID := salesFrom(t, overBody)["id"].(string)
	if resp, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+overID+"/issue", "preparer-token", "dash-http-over-issue", `{"expected_version":1}`); resp.Code != http.StatusOK {
		t.Fatalf("overdue invoice issue = %d %s", resp.Code, resp.Body.String())
	}

	// 6. Accountant export job so recent_exports queue is populated.
	expResp, expBody := apiRequest(t, handler, http.MethodPost, "/api/v1/exports", "owner-token", "dash-http-export", exportAPIFilter)
	if expResp.Code != http.StatusCreated {
		t.Fatalf("export create = %d %s", expResp.Code, expResp.Body.String())
	}
	return poGross, exportFromBody(t, expBody)["id"].(string)
}

func TestHTTPDashboardAPIReconciliationRolesValidationAndIsolation(t *testing.T) {
	handler := testServer(t)
	poGross, exportJobID := seedHTTPDashboardScenario(t, handler)

	if resp, _ := apiRequest(t, handler, http.MethodGet, "/api/v1/dashboard", "", "", ""); resp.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous dashboard status = %d", resp.Code)
	}
	postResp, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/dashboard", "owner-token", "", "{}")
	if postResp.Code != http.StatusMethodNotAllowed || postResp.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("POST dashboard status=%d allow=%q", postResp.Code, postResp.Header().Get("Allow"))
	}

	for _, badQuery := range []string{
		"?from=bad",
		"?from=2026-11-30&to=2026-11-01",
		"?from=2026-11-01&to=2026-11-30&date_basis=payment_date",
		"?from=2026-11-01&to=2026-11-30&time_zone=Invalid/Zone",
	} {
		resp, body := apiRequest(t, handler, http.MethodGet, "/api/v1/dashboard"+badQuery, "owner-token", "", "")
		if resp.Code != http.StatusBadRequest || errorFrom(t, body)["code"] != "validation_failed" {
			t.Fatalf("bad query %q got %d %+v", badQuery, resp.Code, body)
		}
	}

	// Missing company profile for company-other rejects with not_found rather than falling back.
	if resp, _ := apiRequest(t, handler, http.MethodGet, "/api/v1/dashboard", "other-owner-token", "", ""); resp.Code != http.StatusNotFound {
		t.Fatalf("other company status = %d", resp.Code)
	}

	// Owner dashboard matches XLSX preview Summary measure-for-measure.
	dashResp, dashBody := apiRequest(t, handler, http.MethodGet, "/api/v1/dashboard?from=2026-11-01&to=2026-11-30&date_basis=document_date&time_zone=Asia/Bangkok", "owner-token", "", "")
	if dashResp.Code != http.StatusOK {
		t.Fatalf("owner dashboard = %d %s", dashResp.Code, dashResp.Body.String())
	}
	prevResp, prevBody := apiRequest(t, handler, http.MethodPost, "/api/v1/exports/preview", "owner-token", "", exportAPIFilter)
	if prevResp.Code != http.StatusOK {
		t.Fatalf("export preview = %d %s", prevResp.Code, prevResp.Body.String())
	}

	dash := dashBody["dashboard"].(map[string]any)
	measures := dash["measures"].(map[string]any)
	commitments := measures["open_purchase_commitments"].(map[string]any)
	if commitments["excluded_from_expenses"] != true || commitments["gross"] != poGross || commitments["count"] != float64(1) {
		t.Fatalf("commitments = %+v, want gross %q", commitments, poGross)
	}
	cash := measures["cash_movement"].(map[string]any)
	if cash["is_bank_balance"] != false || cash["incoming_cash"] != "200.00" || cash["outgoing_cash"] != "100.00" ||
		cash["net_cash_movement"] != "100.00" || cash["confirmed_withholding"] != "15.00" {
		t.Fatalf("cash movement = %+v", cash)
	}
	approvedExp := measures["approved_expenses"].(map[string]any)
	if approvedExp["gross"] != "1160.00" || approvedExp["count"] != float64(1) {
		t.Fatalf("approved expenses (must exclude PO & draft/submitted) = %+v", approvedExp)
	}
	receivables := measures["outstanding_receivables"].(map[string]any)
	if receivables["outstanding_total"] != "950.00" || receivables["signed_adjustments"] != "-267.50" ||
		receivables["net_after_adjustments"] != "682.50" || receivables["document_count"] != float64(1) ||
		receivables["open_document_count"] != float64(1) {
		t.Fatalf("outstanding receivables = %+v", receivables)
	}
	if types := receivables["document_types"].([]any); len(types) != 1 || types[0] != "invoice" {
		t.Fatalf("outstanding receivables document_types = %+v", types)
	}

	// Compare dashboard export_summary rows with export preview summary.
	dashSummary := dash["export_summary"].([]any)
	prevSummary := prevBody["preview"].(map[string]any)["summary"].([]any)
	if len(dashSummary) != len(prevSummary) {
		t.Fatalf("summary len %d != %d", len(dashSummary), len(prevSummary))
	}
	for i := range dashSummary {
		dRow := dashSummary[i].(map[string]any)
		pRow := prevSummary[i].(map[string]any)
		amountCents := pRow["amount_satang"].(string)
		var satang int64
		if _, err := fmt.Sscan(amountCents, &satang); err != nil {
			t.Fatal(err)
		}
		if dRow["measure"] != pRow["measure"] || dRow["date_basis"] != pRow["date_basis"] || dRow["count"] != pRow["count"] {
			t.Fatalf("summary row %d mismatch: dash=%+v preview=%+v", i, dRow, pRow)
		}
		if dRow["amount"] != money.THB(satang).String() {
			t.Fatalf("summary row %d amount mismatch: dash=%s preview=%s", i, dRow["amount"], money.THB(satang).String())
		}
		if dRow["measure"] == "Outstanding receivable" && dRow["amount"] != receivables["net_after_adjustments"] {
			t.Fatalf("export_summary receivable %s != net_after_adjustments %v", dRow["amount"], receivables["net_after_adjustments"])
		}
	}

	// Queues and role gating.
	ownerQueues := dash["queues"].(map[string]any)
	exportsQueue := ownerQueues["recent_exports"].(map[string]any)
	if exportsQueue["total_count"] != float64(1) || exportsQueue["items"].([]any)[0].(map[string]any)["id"] != exportJobID {
		t.Fatalf("owner recent exports = %+v", exportsQueue)
	}
	overdue := ownerQueues["overdue_invoices"].(map[string]any)
	if overdue["total_count"] != float64(1) || ownerQueues["drafts"].(map[string]any)["total_count"] != float64(2) ||
		ownerQueues["expenses_awaiting_review"].(map[string]any)["total_count"] != float64(1) {
		t.Fatalf("queues = %+v", ownerQueues)
	}

	for _, token := range []string{"preparer-token", "approver-token"} {
		resp, body := apiRequest(t, handler, http.MethodGet, "/api/v1/dashboard?from=2026-11-01&to=2026-11-30", token, "", "")
		if resp.Code != http.StatusOK {
			t.Fatalf("%s dashboard = %d %s", token, resp.Code, resp.Body.String())
		}
		q := body["dashboard"].(map[string]any)["queues"].(map[string]any)
		if _, hasExports := q["recent_exports"]; hasExports {
			t.Fatalf("%s unexpectedly saw recent_exports: %+v", token, q["recent_exports"])
		}
		rawActions, _ := json.Marshal(body["next_actions"])
		if strings.Contains(string(rawActions), "/exports/") {
			t.Fatalf("%s saw export next_actions: %s", token, rawActions)
		}
	}

	// Tax date basis filters credit note (tax_date 2026-11-17) while keeping period-matched payments/PO/expenses on their documented bases.
	taxResp, taxBody := apiRequest(t, handler, http.MethodGet, "/api/v1/dashboard?from=2026-11-17&to=2026-11-17&date_basis=tax_date", "accountant-token", "", "")
	if taxResp.Code != http.StatusOK {
		t.Fatalf("tax_date dashboard = %d %s", taxResp.Code, taxResp.Body.String())
	}
	taxDash := taxBody["dashboard"].(map[string]any)
	taxMeasures := taxDash["measures"].(map[string]any)
	taxSales := taxMeasures["issued_sales"].(map[string]any)
	if taxSales["date_basis"] != "tax_date" || taxSales["credit_note_count"] != float64(1) || taxSales["invoice_count"] != float64(0) {
		t.Fatalf("tax_date sales = %+v", taxSales)
	}
	if taxMeasures["approved_expenses"].(map[string]any)["date_basis"] != "document_date" ||
		taxMeasures["outstanding_payables"].(map[string]any)["date_basis"] != "document_date" {
		t.Fatalf("tax_date expense measures must stay document_date: %+v", taxMeasures)
	}
	for _, rawRow := range taxDash["export_summary"].([]any) {
		row := rawRow.(map[string]any)
		if (row["measure"] == "Approved expenses" || row["measure"] == "Outstanding payable") && row["date_basis"] != "document_date" {
			t.Fatalf("tax_date export_summary %v lost honest document_date basis: %+v", row["measure"], row)
		}
	}

	// Payment activity API endpoint (GET /api/v1/payments).
	if resp, _ := apiRequest(t, handler, http.MethodGet, "/api/v1/payments", "", "", ""); resp.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous /api/v1/payments = %d", resp.Code)
	}
	if resp, body := apiRequest(t, handler, http.MethodGet, "/api/v1/payments?direction=bogus", "owner-token", "", ""); resp.Code != http.StatusBadRequest || errorFrom(t, body)["code"] != "validation_failed" {
		t.Fatalf("invalid payment direction = %d %+v", resp.Code, body)
	}
	inResp, inBody := apiRequest(t, handler, http.MethodGet, "/api/v1/payments?direction=incoming&from=2026-11-01&to=2026-11-30", "owner-token", "", "")
	if inResp.Code != http.StatusOK {
		t.Fatalf("incoming /api/v1/payments = %d %s", inResp.Code, inResp.Body.String())
	}
	inActivity, ok := inBody["payment_activity"].(map[string]any)
	if !ok {
		t.Fatalf("expected payment_activity object in /api/v1/payments, got %s", inResp.Body.String())
	}
	if items := inActivity["items"].([]any); len(items) != 1 || items[0].(map[string]any)["direction"] != "incoming" {
		t.Fatalf("incoming payment items = %+v", inActivity["items"])
	}
	outResp, outBody := apiRequest(t, handler, http.MethodGet, "/api/v1/payments?direction=outgoing&from=2026-11-01&to=2026-11-30", "owner-token", "", "")
	if outResp.Code != http.StatusOK {
		t.Fatalf("outgoing /api/v1/payments = %d %s", outResp.Code, outResp.Body.String())
	}
	outActivity := outBody["payment_activity"].(map[string]any)
	if items := outActivity["items"].([]any); len(items) != 1 || items[0].(map[string]any)["direction"] != "outgoing" {
		t.Fatalf("outgoing payment items = %+v", outActivity["items"])
	}
	if summary := outActivity["summary"].(map[string]any); summary["outgoing_cash"] != "100.00" || summary["confirmed_withholding"] != "5.00" {
		t.Fatalf("outgoing payment summary = %+v", summary)
	}
}

type overflowDashboardReader struct {
	submittedOverflow bool
}

func (overflowDashboardReader) ExportTimeZone(context.Context, string) (string, error) {
	return "Asia/Bangkok", nil
}

func (r overflowDashboardReader) ReadDashboardSnapshot(_ context.Context, companyID string, _ accounting.DashboardFilter, asOfDate string, _ bool) (accounting.DashboardSnapshot, error) {
	snap := accounting.DashboardSnapshot{
		Metadata: accounting.DashboardMetadata{
			CompanyID:        companyID,
			CompanyLegalName: "Overflow Co.",
			CompanyTaxID:     "0105551111111",
			Currency:         "THB",
			AsOfDate:         asOfDate,
			SourceTimestamp:  testClock{}.Now(),
			SourceRevision:   "test",
		},
	}
	if r.submittedOverflow {
		snap.SubmittedExpenses = []accounting.DashboardExpenseQueueItem{
			{ID: "sub-ovf-1", GrossSatang: math.MaxInt64},
			{ID: "sub-ovf-2", GrossSatang: 1},
		}
		return snap, nil
	}
	snap.Expenses = []accounting.DashboardExpenseRow{
		{Expense: accounting.ExportExpense{DocumentID: "exp-ovf-1", DocumentDate: "2026-11-10", Status: "approved", GrossSatang: math.MaxInt64}},
		{Expense: accounting.ExportExpense{DocumentID: "exp-ovf-2", DocumentDate: "2026-11-11", Status: "approved", GrossSatang: 1}},
	}
	return snap, nil
}

func (overflowDashboardReader) ReadPaymentActivity(context.Context, string, accounting.PaymentActivityFilter) (accounting.DashboardMetadata, []accounting.ExportPayment, error) {
	return accounting.DashboardMetadata{
		CompanyID:        "company-test",
		CompanyLegalName: "Overflow Co.",
		CompanyTaxID:     "0105551111111",
		Currency:         "THB",
		AsOfDate:         "2026-11-15",
		SourceTimestamp:  testClock{}.Now(),
		SourceRevision:   "test",
	}, []accounting.ExportPayment{}, nil
}

func TestHTTPDashboardSatangOverflowMapsToValidationFailed(t *testing.T) {
	auth := httpapi.NewDemoAuth(map[string]party.Actor{
		"owner-token": {UserID: "user-owner", CompanyID: "company-test", Role: party.RoleOwner},
		"demo-owner":  {UserID: "user-owner", CompanyID: "company-test", Role: party.RoleOwner},
	})
	for _, tc := range []struct {
		name   string
		reader overflowDashboardReader
	}{
		{name: "approved_expenses", reader: overflowDashboardReader{}},
		{name: "submitted_queue", reader: overflowDashboardReader{submittedOverflow: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, err := httpapi.NewWithServices(httpapi.Services{
				Dashboard: accounting.NewDashboard(tc.reader, testClock{}),
				Auth:      auth,
			})
			if err != nil {
				t.Fatal(err)
			}
			handler := server.Handler()

			resp, body := apiRequest(t, handler, http.MethodGet, "/api/v1/dashboard?from=2026-11-01&to=2026-11-30", "owner-token", "", "")
			if resp.Code != http.StatusBadRequest || errorFrom(t, body)["code"] != "validation_failed" {
				t.Fatalf("overflow dashboard API = %d %s", resp.Code, resp.Body.String())
			}

			owner := loginWeb(t, handler, "demo-owner")
			webResp := webRequest(t, handler, http.MethodGet, "/overview?from=2026-11-01&to=2026-11-30", owner, nil)
			if webResp.Code != http.StatusBadRequest || !strings.Contains(webResp.Body.String(), `id="dashboard-error"`) {
				t.Fatalf("overflow dashboard web = %d %s", webResp.Code, webResp.Body.String())
			}
		})
	}

	// Verify /api/v1/payments works when Dashboard is wired without Payments service.
	dashOnlyServer, err := httpapi.NewWithServices(httpapi.Services{
		Dashboard: accounting.NewDashboard(overflowDashboardReader{}, testClock{}),
		Auth:      auth,
	})
	if err != nil {
		t.Fatal(err)
	}
	dashOnlyHandler := dashOnlyServer.Handler()
	if resp, _ := apiRequest(t, dashOnlyHandler, http.MethodGet, "/api/v1/payments?from=2026-11-01&to=2026-11-30", "owner-token", "", ""); resp.Code != http.StatusOK {
		t.Fatalf("dashboard-only GET /api/v1/payments = %d %s", resp.Code, resp.Body.String())
	}
	if postResp, _ := apiRequest(t, dashOnlyHandler, http.MethodPost, "/api/v1/payments", "owner-token", "", "{}"); postResp.Code != http.StatusMethodNotAllowed || postResp.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("dashboard-only POST /api/v1/payments status=%d allow=%q", postResp.Code, postResp.Header().Get("Allow"))
	}
}

func TestWebDashboardRenderingFiltersClickThroughsAndRedirect(t *testing.T) {
	handler := testServer(t)
	_, _ = seedHTTPDashboardScenario(t, handler)

	anon := httptest.NewRequest(http.MethodGet, "/overview", nil)
	anonRec := httptest.NewRecorder()
	handler.ServeHTTP(anonRec, anon)
	if anonRec.Code != http.StatusSeeOther || anonRec.Header().Get("Location") != "/login?next=/overview" {
		t.Fatalf("anonymous /overview = %d %q", anonRec.Code, anonRec.Header().Get("Location"))
	}
	anonPay := httptest.NewRequest(http.MethodGet, "/payments", nil)
	anonPayRec := httptest.NewRecorder()
	handler.ServeHTTP(anonPayRec, anonPay)
	if anonPayRec.Code != http.StatusSeeOther || anonPayRec.Header().Get("Location") != "/login?next=/payments" {
		t.Fatalf("anonymous /payments = %d %q", anonPayRec.Code, anonPayRec.Header().Get("Location"))
	}

	owner := loginWeb(t, handler, "demo-owner")
	redir := webRequest(t, handler, http.MethodGet, "/dashboard?from=2026-11-01&to=2026-11-15", owner, nil)
	if redir.Code != http.StatusSeeOther || redir.Header().Get("Location") != "/overview?from=2026-11-01&to=2026-11-15" {
		t.Fatalf("/dashboard redirect = %d %q", redir.Code, redir.Header().Get("Location"))
	}

	page := webRequest(t, handler, http.MethodGet, "/overview?from=2026-11-01&to=2026-11-30", owner, nil)
	if page.Code != http.StatusOK {
		t.Fatalf("owner /overview = %d %s", page.Code, page.Body.String())
	}
	html := page.Body.String()
	for _, want := range []string{
		`class="active" aria-current="page" href="/overview"`,
		"Not a bank balance",
		"Excluded from approved expenses",
		`id="queue-drafts"`,
		`id="queue-awaiting-review"`,
		`id="queue-overdue"`,
		`id="queue-exports"`,
		`trend-bar-sales`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("dashboard HTML missing %q", want)
		}
	}
	if strings.Count(html, "metric-accent") != 1 {
		t.Fatalf("expected exactly 1 metric-accent card, found %d", strings.Count(html, "metric-accent"))
	}
	if strings.Contains(html, ` style="`) {
		t.Fatalf("dashboard HTML must not contain inline style attributes for strict CSP")
	}

	// Verify all measure click-through and queue links return 200 OK without alert errors.
	linkPattern := regexp.MustCompile(`class="metric-link" href="([^"]+)"`)
	matches := linkPattern.FindAllStringSubmatch(html, -1)
	if len(matches) < 7 {
		t.Fatalf("expected metric drilldown links, got %d", len(matches))
	}
	for _, match := range matches {
		target := strings.ReplaceAll(match[1], "&amp;", "&")
		linked := webRequest(t, handler, http.MethodGet, target, owner, nil)
		if linked.Code != http.StatusOK || strings.Contains(linked.Body.String(), `class="alert"`) {
			t.Fatalf("drilldown link %q failed: status=%d", target, linked.Code)
		}
	}
	if queueIdx := strings.Index(html, `id="dashboard-queues"`); queueIdx < 0 {
		t.Fatalf("missing #dashboard-queues")
	} else {
		queueHTML := html[queueIdx:]
		if endIdx := strings.Index(queueHTML, `aria-labelledby="dashboard-activity-heading"`); endIdx > 0 {
			queueHTML = queueHTML[:endIdx]
		}
		queueLinks := regexp.MustCompile(`<a [^>]*href="([^"]+)"`).FindAllStringSubmatch(queueHTML, -1)
		if len(queueLinks) < 5 {
			t.Fatalf("expected queue drilldown links, got %d", len(queueLinks))
		}
		for _, match := range queueLinks {
			target := strings.ReplaceAll(match[1], "&amp;", "&")
			linked := webRequest(t, handler, http.MethodGet, target, owner, nil)
			if linked.Code != http.StatusOK || strings.Contains(linked.Body.String(), `class="alert"`) {
				t.Fatalf("queue link %q failed: status=%d", target, linked.Code)
			}
		}
	}

	// Verify /sales recognized & draft scopes and /payments page contents match the dashboard measures.
	recSales := webRequest(t, handler, http.MethodGet, "/sales?scope=recognized&status=issued&from=2026-11-01&to=2026-11-30&date_basis=document_date", owner, nil)
	if recSales.Code != http.StatusOK || !strings.Contains(recSales.Body.String(), "892.50") ||
		!strings.Contains(recSales.Body.String(), "1160.00") || !strings.Contains(recSales.Body.String(), "-267.50") {
		t.Fatalf("/sales recognized drilldown status=%d missing signed totals", recSales.Code)
	}
	if badSales := webRequest(t, handler, http.MethodGet, "/sales?scope=bogus", owner, nil); badSales.Code != http.StatusBadRequest {
		t.Fatalf("invalid sales scope status = %d", badSales.Code)
	}
	draftSales := webRequest(t, handler, http.MethodGet, "/sales?scope=all&status=draft", owner, nil)
	if draftSales.Code != http.StatusOK || !strings.Contains(draftSales.Body.String(), "-267.50") {
		t.Fatalf("/sales draft queue link status=%d missing draft adjustment", draftSales.Code)
	}
	payPage := webRequest(t, handler, http.MethodGet, "/payments?from=2026-11-01&to=2026-11-30", owner, nil)
	if payPage.Code != http.StatusOK || !strings.Contains(payPage.Body.String(), "200.00") || !strings.Contains(payPage.Body.String(), "100.00") {
		t.Fatalf("/payments page status=%d missing incoming/outgoing rows", payPage.Code)
	}

	// Preparer does not see Recent exports queue.
	preparer := loginWeb(t, handler, "demo-preparer")
	prepPage := webRequest(t, handler, http.MethodGet, "/overview", preparer, nil)
	if prepPage.Code != http.StatusOK || strings.Contains(prepPage.Body.String(), `id="queue-exports"`) {
		t.Fatalf("preparer /overview status=%d saw exports=%v", prepPage.Code, strings.Contains(prepPage.Body.String(), `id="queue-exports"`))
	}

	// Invalid filter renders cleanly in native HTML (400) and htmx (200).
	badNative := webRequest(t, handler, http.MethodGet, "/overview?from=2026-11-30&to=2026-11-01", owner, nil)
	if badNative.Code != http.StatusBadRequest || !strings.Contains(badNative.Body.String(), `id="dashboard-error"`) {
		t.Fatalf("bad native filter = %d", badNative.Code)
	}
	badHTMXReq := httptest.NewRequest(http.MethodGet, "/overview?from=2026-11-30&to=2026-11-01", nil)
	badHTMXReq.AddCookie(owner)
	badHTMXReq.Header.Set("HX-Request", "true")
	badHTMXRec := httptest.NewRecorder()
	handler.ServeHTTP(badHTMXRec, badHTMXReq)
	if badHTMXRec.Code != http.StatusOK || !strings.Contains(badHTMXRec.Body.String(), `id="dashboard-error"`) {
		t.Fatalf("bad htmx filter = %d", badHTMXRec.Code)
	}
}
