package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestWebIncomingPaymentLifecycleSalesBalanceStaleAndReplay(t *testing.T) {
	handler := testServer(t)
	invoice := issueSalesActionFixture(t, handler, "incoming-web", "invoice")
	invoiceID := invoice["id"].(string)
	approver := loginWeb(t, handler, "demo-approver")
	preparer := loginWeb(t, handler, "demo-preparer")

	detail := webRequest(t, handler, http.MethodGet, "/sales/"+invoiceID, preparer, nil)
	assertBodyContains(t, detail, `id="invoice-cash-received">0.00`, `id="invoice-outstanding-cash">1127.30`, `id="invoice-outstanding-withholding">32.70`, "No incoming payment allocations", "Payment history")
	if strings.Contains(detail.Body.String(), "Record incoming payment") {
		t.Fatal("preparer was offered an incoming payment mutation")
	}
	if denied := webRequest(t, handler, http.MethodGet, "/payments/incoming/new?invoice_id="+invoiceID, preparer, nil); denied.Code != http.StatusForbidden {
		t.Fatalf("preparer incoming form = %d", denied.Code)
	}

	first := incomingPaymentFormFor(t, handler, approver, invoiceID, "incoming-web-1")
	first.Set("reference", "INCOMING-WEB-1")
	first.Set("cash", "100.00")
	first.Set("allocation_0_cash", "100.00")
	first.Set("allocation_0_confirmed_withholding", "0.00")
	first.Set("allocation_0_withholding_reference", "")
	preview := boostedIncomingPaymentRequest(t, handler, "/payments/incoming/preview", approver, first)
	assertBodyContains(t, preview, `id="preview-payment-cash">100.00`, `id="preview-allocated-cash">100.00`, `id="preview-cash-difference">0.00`, `id="preview-confirmed-withholding">0.00`)
	if strings.Contains(preview.Body.String(), `class="nav"`) || !strings.Contains(preview.Body.String(), `name="idempotency_key" value="incoming-web-1"`) {
		t.Fatal("targeted incoming preview did not preserve the form")
	}
	withoutConfirmation := webRequest(t, handler, http.MethodPost, "/payments/incoming", approver, first)
	assertInlineError(t, withoutConfirmation.Body.String(), "error-confirm")
	first.Set("confirm", "yes")
	created := webRequest(t, handler, http.MethodPost, "/payments/incoming", approver, first)
	if created.Code != http.StatusSeeOther || !strings.HasPrefix(created.Header().Get("Location"), "/payments/incoming/") {
		t.Fatalf("first incoming payment = %d %s", created.Code, created.Body.String())
	}
	paymentURL := created.Header().Get("Location")
	replayed := webRequest(t, handler, http.MethodPost, "/payments/incoming", approver, first)
	if replayed.Code != http.StatusSeeOther || replayed.Header().Get("Location") != paymentURL {
		t.Fatalf("incoming replay = %d %s", replayed.Code, replayed.Body.String())
	}
	paymentID := strings.TrimPrefix(paymentURL, "/payments/incoming/")
	apiResponse, apiBody := apiRequest(t, handler, http.MethodGet, "/api/v1/payments/incoming/"+paymentID, "preparer-token", "", "")
	if apiResponse.Code != http.StatusOK || paymentFrom(t, apiBody)["web_url"] != paymentURL || paymentFrom(t, apiBody)["allocations"].([]any)[0].(map[string]any)["web_url"] != "/sales/"+invoiceID {
		t.Fatalf("incoming canonical links = %d %s", apiResponse.Code, apiResponse.Body.String())
	}
	paymentDetail := webRequest(t, handler, http.MethodGet, paymentURL, preparer, nil)
	assertBodyContains(t, paymentDetail, "Incoming cash payment", "100.00", "Reversal requires an approver or owner")
	if strings.Contains(paymentDetail.Body.String(), `id="reverse-incoming-payment"`) {
		t.Fatal("preparer was offered incoming reversal")
	}

	stale := incomingPaymentFormFor(t, handler, approver, invoiceID, "incoming-web-stale")
	stale.Set("reference", "STALE-PREVIEW")
	stale.Set("cash", "2000.00")
	stale.Set("allocation_0_cash", "2000.00")
	stale.Set("allocation_0_confirmed_withholding", "0.00")
	stale.Set("confirm", "yes")
	staleResponse := webRequest(t, handler, http.MethodPost, "/payments/incoming", approver, stale)
	assertInlineError(t, staleResponse.Body.String(), "error-allocation_0_cash")
	assertBodyContains(t, staleResponse, `name="reference" value="STALE-PREVIEW"`, `name="idempotency_key" value="incoming-web-stale"`)

	second := incomingPaymentFormFor(t, handler, approver, invoiceID, "incoming-web-2")
	second.Set("reference", "INCOMING-WEB-2")
	second.Set("cash", "1027.30")
	second.Set("allocation_0_cash", "1027.30")
	second.Set("confirm", "yes")
	created = webRequest(t, handler, http.MethodPost, "/payments/incoming", approver, second)
	if created.Code != http.StatusSeeOther {
		t.Fatalf("settling incoming payment = %d %s", created.Code, created.Body.String())
	}
	settled := webRequest(t, handler, http.MethodGet, "/sales/"+invoiceID, approver, nil)
	assertBodyContains(t, settled, `id="invoice-cash-received">1127.30`, `id="invoice-confirmed-withholding">32.70`, `id="invoice-outstanding-cash">0.00`, `id="invoice-outstanding-withholding">0.00`, "INCOMING-WEB-1")
	if strings.Contains(settled.Body.String(), `id="record-incoming-payment-link"`) {
		t.Fatal("settled invoice offered another payment")
	}
	history := webRequest(t, handler, http.MethodGet, "/sales/"+invoiceID+"/payments", preparer, nil)
	assertBodyContains(t, history, "INCOMING-WEB-1", "INCOMING-WEB-2", `id="invoice-outstanding-cash">0.00`)
	if count := strings.Count(history.Body.String(), `class="card payment-history-record"`); count != 2 {
		t.Fatalf("incoming history count = %d, want 2", count)
	}

	firstDetail := webRequest(t, handler, http.MethodGet, paymentURL, approver, nil)
	csrf := extractCSRF(t, firstDetail.Body.String())
	missingConfirmation := webRequest(t, handler, http.MethodPost, paymentURL+"/reverse", approver, url.Values{"csrf": {csrf}, "idempotency_key": {"incoming-web-reverse-no-confirm"}, "reason": {"Duplicate customer transfer"}})
	assertInlineError(t, missingConfirmation.Body.String(), "error-confirm")
	reverse := url.Values{"csrf": {csrf}, "idempotency_key": {"incoming-web-reverse"}, "reason": {"Duplicate customer transfer"}, "confirm": {"yes"}}
	reversed := webRequest(t, handler, http.MethodPost, paymentURL+"/reverse", approver, reverse)
	if reversed.Code != http.StatusSeeOther || reversed.Header().Get("Location") != paymentURL {
		t.Fatalf("incoming reversal = %d %s", reversed.Code, reversed.Body.String())
	}
	if replay := webRequest(t, handler, http.MethodPost, paymentURL+"/reverse", approver, reverse); replay.Code != http.StatusSeeOther {
		t.Fatalf("incoming reversal replay = %d %s", replay.Code, replay.Body.String())
	}
	reversedDetail := webRequest(t, handler, http.MethodGet, paymentURL, approver, nil)
	assertBodyContains(t, reversedDetail, "↶ Reversed", "Duplicate customer transfer", "-100.00", "Append-only reversal history")
	afterReverse := webRequest(t, handler, http.MethodGet, "/sales/"+invoiceID+"/payments", preparer, nil)
	assertBodyContains(t, afterReverse, `id="invoice-cash-received">1027.30`, `id="invoice-outstanding-cash">100.00`, "Negative reversal", "Duplicate customer transfer")
}

func TestWebIncomingPaymentValidationAccountsMultiAllocationAndCSRF(t *testing.T) {
	handler := testServer(t)
	firstInvoice := issueSalesActionFixture(t, handler, "incoming-web-a", "invoice")
	secondInvoice := issueSalesActionFixture(t, handler, "incoming-web-b", "invoice")
	firstID, secondID := firstInvoice["id"].(string), secondInvoice["id"].(string)
	approver := loginWeb(t, handler, "demo-approver")

	form := incomingPaymentFormFor(t, handler, approver, firstID, "incoming-web-split")
	form.Set("reference", "INCOMING-WEB-SPLIT")
	form.Set("payment_account_id", "missing-account")
	form.Set("cash", "200.00")
	form.Set("allocation_0_cash", "100.00")
	added := boostedIncomingPaymentRequest(t, handler, "/payments/incoming/allocations/add", approver, form)
	assertBodyContains(t, added, `id="allocation_1_invoice_id"`, `id="payment_account_id"`)
	form.Set("allocation_1_present", "1")
	form.Set("allocation_1_invoice_id", secondID)
	form.Set("allocation_1_cash", "100.00")
	form.Set("allocation_1_confirmed_withholding", "0.00")
	form.Set("confirm", "yes")
	invalidAccount := webRequest(t, handler, http.MethodPost, "/payments/incoming", approver, form)
	assertBodyContains(t, invalidAccount, "payment account")
	form.Set("payment_account_id", "")
	created := webRequest(t, handler, http.MethodPost, "/payments/incoming", approver, form)
	if created.Code != http.StatusSeeOther {
		t.Fatalf("multi-invoice payment = %d %s", created.Code, created.Body.String())
	}
	detail := webRequest(t, handler, http.MethodGet, created.Header().Get("Location"), approver, nil)
	assertBodyContains(t, detail, firstID, secondID, "INCOMING-WEB-SPLIT")

	form.Set("idempotency_key", "incoming-web-missing-evidence")
	form.Set("allocation_0_confirmed_withholding", "1.00")
	form.Set("allocation_0_withholding_reference", "")
	missingEvidence := webRequest(t, handler, http.MethodPost, "/payments/incoming", approver, form)
	assertInlineError(t, missingEvidence.Body.String(), "error-allocation_0_withholding_reference")
	form.Set("allocation_0_confirmed_withholding", "0.00")
	form.Set("payment_date", "15/11/2026")
	badDate := webRequest(t, handler, http.MethodPost, "/payments/incoming", approver, form)
	assertInlineError(t, badDate.Body.String(), "error-payment_date")
	withoutCSRF := cloneValues(form)
	withoutCSRF.Del("csrf")
	if denied := webRequest(t, handler, http.MethodPost, "/payments/incoming", approver, withoutCSRF); denied.Code != http.StatusForbidden {
		t.Fatalf("incoming payment without CSRF = %d", denied.Code)
	}
}

func incomingPaymentFormFor(t *testing.T, handler http.Handler, cookie *http.Cookie, invoiceID, key string) url.Values {
	t.Helper()
	page := webRequest(t, handler, http.MethodGet, "/payments/incoming/new?invoice_id="+invoiceID, cookie, nil)
	if page.Code != http.StatusOK {
		t.Fatalf("incoming payment form = %d %s", page.Code, page.Body.String())
	}
	return url.Values{"csrf": {extractCSRF(t, page.Body.String())}, "idempotency_key": {key}, "payment_date": {"2026-11-15"},
		"method": {"bank_transfer"}, "reference": {"INCOMING-WEB"}, "cash": {"1127.30"}, "allocation_0_present": {"1"},
		"allocation_0_invoice_id": {invoiceID}, "allocation_0_cash": {"1127.30"}, "allocation_0_confirmed_withholding": {"32.70"},
		"allocation_0_withholding_reference": {"INCOMING-WHT-CERT"}}
}

func boostedIncomingPaymentRequest(t *testing.T, handler http.Handler, path string, cookie *http.Cookie, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	request.AddCookie(cookie)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("HX-Request", "true")
	request.Header.Set("HX-Target", "incoming-payment-form")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("boosted incoming response = %d %s", response.Code, response.Body.String())
	}
	return response
}
