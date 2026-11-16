package httpapi_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func TestWebPayableCashPaymentsFiltersHistoryReplayAndReversal(t *testing.T) {
	handler := testServer(t)
	expenseID := approvedExpenseForPayment(t, handler, paymentFixture(expenseInput, "WEB-PAYABLE-001"))
	approver := loginWeb(t, handler, "demo-approver")
	preparer := loginWeb(t, handler, "demo-preparer")

	page := webRequest(t, handler, http.MethodGet, "/payables?party=sup-001&status=unpaid&from=2026-11-14&to=2026-11-14&sort=gross_desc&page_size=1", approver, nil)
	assertBodyContains(t, page, "Accrual expense gross", "Expected withholding", "Actual cash paid", "Confirmed withholding", "Outstanding cash", "Outstanding total", "not bank balances", "○ Unpaid", "1127.30", "32.70", "Record cash")
	if strings.Contains(page.Body.String(), "bank balance</h1>") {
		t.Fatal("payables described an outstanding balance as a bank balance")
	}
	preparerPage := webRequest(t, handler, http.MethodGet, "/payables", preparer, nil)
	if strings.Contains(preparerPage.Body.String(), "Record cash") || strings.Contains(preparerPage.Body.String(), "Confirm withholding") {
		t.Fatal("preparer was offered a payment mutation")
	}
	if denied := webRequest(t, handler, http.MethodGet, "/payments/new?expense_id="+expenseID, preparer, nil); denied.Code != http.StatusForbidden {
		t.Fatalf("preparer payment form = %d", denied.Code)
	}

	form := paymentFormFor(t, handler, approver, expenseID, payment.Cash, "web-pay-1")
	form.Set("reference", "WEB-PAYMENT-1")
	form.Set("cash", "100.00")
	form.Set("allocation_0_cash", "100.00")
	preview := boostedPaymentRequest(t, handler, "/payments/preview", approver, form, "payment-form")
	assertBodyContains(t, preview, `id="preview-payment-cash">100.00`, `id="preview-allocated-cash">100.00`, `id="preview-cash-difference">0.00`, `id="preview-confirmed-withholding">0.00`)
	if strings.Contains(preview.Body.String(), `class="nav"`) || !strings.Contains(preview.Body.String(), `name="idempotency_key" value="web-pay-1"`) {
		t.Fatalf("targeted preview did not preserve the form/key: %s", preview.Body.String())
	}
	created := webRequest(t, handler, http.MethodPost, "/payments", approver, form)
	if created.Code != http.StatusSeeOther || created.Header().Get("Location") != "/payments/exp-test-005" {
		t.Fatalf("first web payment = %d %s", created.Code, created.Body.String())
	}
	replayed := webRequest(t, handler, http.MethodPost, "/payments", approver, form)
	if replayed.Code != http.StatusSeeOther || replayed.Header().Get("Location") != created.Header().Get("Location") {
		t.Fatalf("web payment replay = %d %s", replayed.Code, replayed.Body.String())
	}
	paymentURL := created.Header().Get("Location")
	detail := webRequest(t, handler, http.MethodGet, paymentURL, preparer, nil)
	assertBodyContains(t, detail, "Outgoing cash payment", "bank_transfer", "100.00", "Reversal requires an approver or owner")
	if strings.Contains(detail.Body.String(), `id="reverse-payment"`) {
		t.Fatal("preparer was offered payment reversal")
	}
	anonymous := webRequest(t, handler, http.MethodGet, paymentURL, nil, nil)
	if anonymous.Code != http.StatusSeeOther || !strings.HasPrefix(anonymous.Header().Get("Location"), "/login") {
		t.Fatalf("anonymous payment detail = %d %s", anonymous.Code, anonymous.Header().Get("Location"))
	}
	apiResponse, apiBody := apiRequest(t, handler, http.MethodGet, "/api/v1/payments/exp-test-005", "preparer-token", "", "")
	if apiResponse.Code != http.StatusOK || paymentFrom(t, apiBody)["web_url"] != paymentURL {
		t.Fatalf("restored API payment link = %d %s", apiResponse.Code, apiResponse.Body.String())
	}

	second := paymentFormFor(t, handler, approver, expenseID, payment.Cash, "web-pay-2")
	second.Set("reference", "WEB-PAYMENT-2")
	second.Set("cash", "1027.30")
	second.Set("allocation_0_cash", "1027.30")
	second.Set("allocation_0_confirmed_withholding", "32.70")
	second.Set("allocation_0_withholding_reference", "WEB-WHT-CERT")
	created = webRequest(t, handler, http.MethodPost, "/payments", approver, second)
	if created.Code != http.StatusSeeOther {
		t.Fatalf("second web payment = %d %s", created.Code, created.Body.String())
	}
	settled := webRequest(t, handler, http.MethodGet, "/payables?status=settled&party=sup-001", approver, nil)
	assertBodyContains(t, settled, "✓ Settled", `id="total-cash-paid">1127.30`, `id="total-outstanding">0.00`, "No settlement action")
	history := webRequest(t, handler, http.MethodGet, "/expenses/"+expenseID+"/payments", preparer, nil)
	assertBodyContains(t, history, "WEB-PAYMENT-1", "WEB-PAYMENT-2", `id="history-outstanding-total">0.00`)
	if count := strings.Count(history.Body.String(), `class="card payment-history-record"`); count != 2 {
		t.Fatalf("payment history count = %d, want 2", count)
	}

	firstDetail := webRequest(t, handler, http.MethodGet, paymentURL, approver, nil)
	csrf := extractCSRF(t, firstDetail.Body.String())
	invalidReverse := webRequest(t, handler, http.MethodPost, paymentURL+"/reverse", approver, url.Values{"csrf": {csrf}, "idempotency_key": {"web-reverse-invalid"}, "reason": {""}, "confirm": {"yes"}})
	assertInlineError(t, invalidReverse.Body.String(), "error-reason")
	missingConfirmation := webRequest(t, handler, http.MethodPost, paymentURL+"/reverse", approver, url.Values{"csrf": {csrf}, "idempotency_key": {"web-reverse-no-confirm"}, "reason": {"Duplicate observed transfer"}})
	assertInlineError(t, missingConfirmation.Body.String(), "error-confirm")
	reverseForm := url.Values{"csrf": {csrf}, "idempotency_key": {"web-reverse-1"}, "reason": {"Duplicate observed transfer"}, "confirm": {"yes"}}
	reversed := webRequest(t, handler, http.MethodPost, paymentURL+"/reverse", approver, reverseForm)
	if reversed.Code != http.StatusSeeOther || reversed.Header().Get("Location") != paymentURL {
		t.Fatalf("web reversal = %d %s", reversed.Code, reversed.Body.String())
	}
	reverseReplay := webRequest(t, handler, http.MethodPost, paymentURL+"/reverse", approver, reverseForm)
	if reverseReplay.Code != http.StatusSeeOther {
		t.Fatalf("web reversal replay = %d %s", reverseReplay.Code, reverseReplay.Body.String())
	}
	reversedDetail := webRequest(t, handler, http.MethodGet, paymentURL, approver, nil)
	assertBodyContains(t, reversedDetail, "↶ Reversed", "Duplicate observed transfer", "-100.00", "Append-only reversal history")
	afterReverse := webRequest(t, handler, http.MethodGet, "/payables?status=partially_paid", approver, nil)
	assertBodyContains(t, afterReverse, "◐ Partially paid", `id="total-cash-paid">1027.30`, `id="total-outstanding">100.00`)
	historyAfterReverse := webRequest(t, handler, http.MethodGet, "/expenses/"+expenseID+"/payments", preparer, nil)
	assertBodyContains(t, historyAfterReverse, "Negative reversal", "-100.00", "Duplicate observed transfer", `id="history-outstanding-total">100.00`)
	if count := strings.Count(historyAfterReverse.Body.String(), `class="card payment-history-record"`); count != 2 {
		t.Fatal("reversal deleted or duplicated append-only payment history")
	}
}

func TestWebMultipleAllocationsAndZeroCashWithholdingSettlement(t *testing.T) {
	handler := testServer(t)
	firstID := approvedExpenseForPayment(t, handler, paymentFixture(expenseInput, "WEB-SPLIT-A"))
	secondInput := strings.Replace(paymentFixture(expenseInput, "WEB-SPLIT-B"), `"supplier_id":"sup-001"`, `"supplier_id":"sup-002"`, 1)
	secondInput = strings.Replace(secondInput, `"document_date":"2026-11-14"`, `"document_date":"2026-11-13"`, 1)
	secondID := approvedExpenseForPayment(t, handler, secondInput)
	approver := loginWeb(t, handler, "demo-approver")

	form := paymentFormFor(t, handler, approver, firstID, payment.Cash, "web-split")
	form.Set("reference", "WEB-SPLIT-PAYMENT")
	form.Set("cash", "200.00")
	form.Set("allocation_0_cash", "100.00")
	added := boostedPaymentRequest(t, handler, "/payments/allocations/add", approver, form, "payment-form")
	assertBodyContains(t, added, `id="allocation_1_expense_id"`)
	form.Set("allocation_1_present", "1")
	form.Set("allocation_1_expense_id", secondID)
	form.Set("allocation_1_cash", "100.00")
	form.Set("allocation_1_confirmed_withholding", "0.00")
	preview := boostedPaymentRequest(t, handler, "/payments/preview", approver, form, "payment-form")
	assertBodyContains(t, preview, `id="preview-allocated-cash">200.00`, `id="preview-cash-difference">0.00`)
	created := webRequest(t, handler, http.MethodPost, "/payments", approver, form)
	if created.Code != http.StatusSeeOther {
		t.Fatalf("multi-allocation web payment = %d %s", created.Code, created.Body.String())
	}
	detail := webRequest(t, handler, http.MethodGet, created.Header().Get("Location"), approver, nil)
	assertBodyContains(t, detail, firstID, secondID, "WEB-SPLIT-PAYMENT")
	secondPage := webRequest(t, handler, http.MethodGet, "/payables?sort=document_date_asc&page=2&page_size=1", approver, nil)
	assertBodyContains(t, secondPage, `data-expense-id="`+firstID+`"`, `rel="prev"`, "page 2 of 2", `id="total-cash-paid">200.00`)
	filtered := webRequest(t, handler, http.MethodGet, "/payables?party=sup-002&status=partially_paid", approver, nil)
	assertBodyContains(t, filtered, secondID, `id="total-gross">1160.00`, `id="total-outstanding-cash">1027.30`, `id="total-outstanding">1060.00`)
	if strings.Contains(filtered.Body.String(), `data-expense-id="`+firstID+`"`) {
		t.Fatal("party/status filter included another payable")
	}

	withheldID := approvedExpenseForPayment(t, handler, fullyWithheldFixture("WEB-FULLY-WITHHELD"))
	owner := loginWeb(t, handler, "demo-owner")
	withholding := paymentFormFor(t, handler, owner, withheldID, payment.Withholding, "web-withholding")
	withholding.Set("reference", "WEB-WHT-SETTLEMENT")
	withholding.Set("allocation_0_withholding_reference", "WEB-WHT-EVIDENCE")
	withholdingPreview := boostedPaymentRequest(t, handler, "/payments/preview", owner, withholding, "payment-form")
	assertBodyContains(t, withholdingPreview, `id="preview-payment-cash">0.00`, `id="preview-confirmed-withholding">1090.00`)
	if strings.Contains(withholdingPreview.Body.String(), `name="method"`) || strings.Contains(withholdingPreview.Body.String(), `name="cash"`) {
		t.Fatal("zero-cash withholding form offered cash transfer fields")
	}
	withheldCreated := webRequest(t, handler, http.MethodPost, "/payments", owner, withholding)
	if withheldCreated.Code != http.StatusSeeOther {
		t.Fatalf("web withholding settlement = %d %s", withheldCreated.Code, withheldCreated.Body.String())
	}
	withheldDetail := webRequest(t, handler, http.MethodGet, withheldCreated.Header().Get("Location"), owner, nil)
	assertBodyContains(t, withheldDetail, "Zero-cash withholding settlement", "None · 0.00 THB", "no bank transfer", "WEB-WHT-EVIDENCE", "1090.00")
	withheldPayable := webRequest(t, handler, http.MethodGet, "/payables?party=sup-001&status=settled", owner, nil)
	assertBodyContains(t, withheldPayable, withheldID, `id="total-cash-paid">0.00`)
	withheldOnly := webRequest(t, handler, http.MethodGet, "/payables?status=settled&from=2026-11-14&to=2026-11-14", owner, nil)
	assertBodyContains(t, withheldOnly, withheldID)
	allPayables := webRequest(t, handler, http.MethodGet, "/payables", owner, nil)
	assertPayableRowWithholding(t, allPayables.Body.String(), firstID, "32.70", "32.70")
	assertPayableRowWithholding(t, allPayables.Body.String(), withheldID, "1090.00", "0.00")
	withheldHistory := webRequest(t, handler, http.MethodGet, "/expenses/"+withheldID+"/payments", owner, nil)
	assertBodyContains(t, withheldHistory, `id="history-expected-withholding">1090.00`, `id="history-outstanding-withholding">0.00`, `id="history-outstanding-cash">0.00`)
}

func TestWebPaymentValidationUsesActualAllocationIndexesAndBoostedLayout(t *testing.T) {
	handler := testServer(t)
	expenseID := approvedExpenseForPayment(t, handler, paymentFixture(expenseInput, "WEB-VALIDATION"))
	approver := loginWeb(t, handler, "demo-approver")

	form := paymentFormFor(t, handler, approver, expenseID, payment.Cash, "web-invalid-allocation")
	form.Set("reference", "INVALID-ALLOCATION")
	form.Set("cash", "2000.00")
	form.Set("allocation_0_cash", "2000.00")
	response := boostedPaymentRequest(t, handler, "/payments", approver, form, "payment-form")
	assertInlineError(t, response.Body.String(), "error-allocation_0_cash")
	assertBodyContains(t, response, "allocations[0].cash", `name="idempotency_key" value="web-invalid-allocation"`)
	if strings.Contains(response.Body.String(), `class="nav"`) {
		t.Fatal("targeted payment validation replaced the whole layout")
	}

	request := httptest.NewRequest(http.MethodPost, "/payments", strings.NewReader(form.Encode()))
	request.AddCookie(approver)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("HX-Request", "true")
	boosted := httptest.NewRecorder()
	handler.ServeHTTP(boosted, request)
	assertInlineError(t, boosted.Body.String(), "error-allocation_0_cash")
	assertBodyContains(t, boosted, `class="nav"`, `id="payment-form"`)

	form.Set("cash", "1.00")
	form.Set("allocation_0_cash", "1.00")
	form.Set("allocation_0_confirmed_withholding", "1.00")
	form.Set("allocation_0_withholding_reference", "")
	missingEvidence := webRequest(t, handler, http.MethodPost, "/payments", approver, form)
	assertInlineError(t, missingEvidence.Body.String(), "error-allocation_0_withholding_reference")
	form.Set("allocation_0_confirmed_withholding", "0.00")
	form.Set("payment_date", "15/11/2026")
	badDate := webRequest(t, handler, http.MethodPost, "/payments", approver, form)
	assertInlineError(t, badDate.Body.String(), "error-payment_date")
	form.Set("payment_date", "2026-11-15")
	form.Set("cash", "2.00")
	mismatch := webRequest(t, handler, http.MethodPost, "/payments", approver, form)
	assertInlineError(t, mismatch.Body.String(), "error-cash")

	withoutCSRF := form
	withoutCSRF.Del("csrf")
	denied := webRequest(t, handler, http.MethodPost, "/payments", approver, withoutCSRF)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("payment without CSRF = %d", denied.Code)
	}
}

var payment = struct {
	Cash        string
	Withholding string
}{Cash: "cash_payment", Withholding: "withholding_settlement"}

func paymentFormFor(t *testing.T, handler http.Handler, cookie *http.Cookie, expenseID, kind, key string) url.Values {
	t.Helper()
	page := webRequest(t, handler, http.MethodGet, "/payments/new?kind="+kind+"&expense_id="+expenseID, cookie, nil)
	if page.Code != http.StatusOK {
		t.Fatalf("payment form = %d %s", page.Code, page.Body.String())
	}
	form := url.Values{"csrf": {extractCSRF(t, page.Body.String())}, "idempotency_key": {key}, "kind": {kind},
		"payment_date": {"2026-11-15"}, "reference": {"WEB-PAYMENT"}, "allocation_0_present": {"1"}, "allocation_0_expense_id": {expenseID},
		"allocation_0_cash": {"0.00"}, "allocation_0_confirmed_withholding": {"0.00"}}
	if kind == payment.Cash {
		form.Set("method", "bank_transfer")
		form.Set("cash", "0.00")
	}
	if kind == payment.Withholding {
		match := regexp.MustCompile(`name="allocation_0_confirmed_withholding"[^>]*value="([^"]+)"`).FindStringSubmatch(page.Body.String())
		if len(match) != 2 {
			t.Fatalf("withholding default not found: %s", page.Body.String())
		}
		form.Set("allocation_0_confirmed_withholding", match[1])
	}
	return form
}

func boostedPaymentRequest(t *testing.T, handler http.Handler, path string, cookie *http.Cookie, form url.Values, target string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	request.AddCookie(cookie)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("HX-Request", "true")
	request.Header.Set("HX-Target", target)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("boosted payment response = %d %s", response.Code, response.Body.String())
	}
	return response
}

func assertBodyContains(t *testing.T, response *httptest.ResponseRecorder, values ...string) {
	t.Helper()
	for _, value := range values {
		if !strings.Contains(response.Body.String(), value) {
			t.Errorf("response does not contain %q: %s", value, response.Body.String())
		}
	}
}

func assertPayableRowWithholding(t *testing.T, html, expenseID, expected, outstanding string) {
	t.Helper()
	start := strings.Index(html, `data-expense-id="`+expenseID+`"`)
	if start < 0 {
		t.Fatalf("payable row %s not found: %s", expenseID, html)
	}
	end := strings.Index(html[start:], "</tr>")
	if end < 0 {
		t.Fatalf("payable row %s is not closed: %s", expenseID, html)
	}
	row := html[start : start+end]
	for _, value := range []string{`data-label="Expected withholding THB">` + expected, `data-label="Outstanding withholding THB">` + outstanding} {
		if !strings.Contains(row, value) {
			t.Errorf("payable row %s does not contain %q: %s", expenseID, value, row)
		}
	}
}

func TestWebPaymentFormRejectsUnknownExpenseWithoutCreatingHistory(t *testing.T) {
	handler := testServer(t)
	approver := loginWeb(t, handler, "demo-approver")
	form := paymentFormFor(t, handler, approver, approvedExpenseForPayment(t, handler, paymentFixture(expenseInput, "WEB-NOT-FOUND")), payment.Cash, "web-not-found")
	form.Set("allocation_0_expense_id", "missing-expense")
	form.Set("cash", "1.00")
	form.Set("allocation_0_cash", "1.00")
	response := webRequest(t, handler, http.MethodPost, "/payments", approver, form)
	if response.Code != http.StatusBadRequest && response.Code != http.StatusNotFound {
		t.Fatalf("unknown expense payment = %d %s", response.Code, response.Body.String())
	}
	_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/payables", "approver-token", "", "")
	if got := body["totals"].(map[string]any)["cash_paid"]; got != "0.00" {
		t.Fatalf("failed payment changed cash totals: %s", fmt.Sprint(got))
	}
}
