package httpapi_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestWebReadOnlyPayablesFiltersBalancesAndAllocationHistory(t *testing.T) {
	handler := testServer(t)
	firstID := approvedExpenseForPayment(t, handler, paymentFixture(expenseInput, "READ-ONLY-PAYABLE"))
	withheldInput := strings.Replace(fullyWithheldFixture("READ-ONLY-WITHHELD"), `"supplier_id":"sup-001"`, `"supplier_id":"sup-wht"`, 1)
	withheldInput = strings.Replace(withheldInput, `"document_date":"2026-11-14"`, `"document_date":"2026-11-13"`, 1)
	withheldID := approvedExpenseForPayment(t, handler, withheldInput)

	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/payments", "approver-token", "read-only-cash", cashPaymentFixture(firstID, "100.00", "0.00", "READ-ONLY-PAYMENT"))
	if response.Code != http.StatusCreated {
		t.Fatalf("cash history fixture = %d %s", response.Code, response.Body.String())
	}
	cashPayment := paymentFrom(t, body)
	if _, present := cashPayment["web_url"]; present {
		t.Fatalf("read-only stage returned a payment web link without a detail route: %+v", cashPayment)
	}
	cashPaymentID := cashPayment["id"].(string)
	withholdingInput := fmt.Sprintf(`{"payment_date":"2026-11-15","reference":"READ-ONLY-WHT","allocations":[{"expense_id":%q,"confirmed_withholding":"1090.00","withholding_reference":"READ-ONLY-CERT"}]}`, withheldID)
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/withholding-settlements", "approver-token", "read-only-wht", withholdingInput)
	if response.Code != http.StatusCreated {
		t.Fatalf("withholding history fixture = %d %s", response.Code, response.Body.String())
	}

	approver := loginWeb(t, handler, "demo-approver")
	preparer := loginWeb(t, handler, "demo-preparer")
	page := webRequest(t, handler, http.MethodGet, "/payables", approver, nil)
	assertReadOnlyBodyContains(t, page.Body.String(), "Accrual expense gross", "Expected withholding", "Actual cash paid", "Confirmed withholding", "Outstanding cash", "Outstanding total",
		`id="total-gross">2250.00`, `id="total-cash-paid">100.00`, `id="total-outstanding-cash">1027.30`, `id="total-outstanding">1060.00`)
	assertReadOnlyPayableRow(t, page.Body.String(), firstID, "32.70", "32.70")
	assertReadOnlyPayableRow(t, page.Body.String(), withheldID, "1090.00", "0.00")
	assertReadOnlyBodyContains(t, page.Body.String(), `data-label="Expected withholding THB"`, `data-label="Outstanding withholding THB"`, "◐ Partially paid", "✓ Settled")
	assertNoPaymentActions(t, page.Body.String())

	preparerPage := webRequest(t, handler, http.MethodGet, "/payables", preparer, nil)
	assertNoPaymentActions(t, preparerPage.Body.String())
	filtered := webRequest(t, handler, http.MethodGet, "/payables?party=sup-001&status=partially_paid&from=2026-11-14&to=2026-11-14&sort=gross_desc", preparer, nil)
	assertReadOnlyBodyContains(t, filtered.Body.String(), `data-expense-id="`+firstID+`"`, `id="total-gross">1160.00`, `id="total-cash-paid">100.00`, `id="total-outstanding-cash">1027.30`, `id="total-outstanding">1060.00`)
	if strings.Contains(filtered.Body.String(), `data-expense-id="`+withheldID+`"`) {
		t.Fatal("party/status/date filter included the fully withheld payable")
	}
	secondPage := webRequest(t, handler, http.MethodGet, "/payables?sort=document_date_asc&page=2&page_size=1", approver, nil)
	assertReadOnlyBodyContains(t, secondPage.Body.String(), `data-expense-id="`+firstID+`"`, `rel="prev"`, "page 2 of 2", `id="total-gross">2250.00`)
	outstanding := webRequest(t, handler, http.MethodGet, "/payables/outstanding", approver, nil)
	assertReadOnlyBodyContains(t, outstanding.Body.String(), `data-expense-id="`+firstID+`"`)
	if strings.Contains(outstanding.Body.String(), `data-expense-id="`+withheldID+`"`) {
		t.Fatal("outstanding-only view included a settled payable")
	}
	invalid := webRequest(t, handler, http.MethodGet, "/payables?status=invalid", approver, nil)
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid payable filter = %d", invalid.Code)
	}
	assertReadOnlyBodyContains(t, invalid.Body.String(), `id="payable-error-summary"`)

	history := webRequest(t, handler, http.MethodGet, "/expenses/"+firstID+"/payments", preparer, nil)
	assertReadOnlyBodyContains(t, history.Body.String(), "READ-ONLY-PAYMENT", `id="history-expected-withholding">32.70`, `id="history-cash-paid">100.00`,
		`id="history-outstanding-cash">1027.30`, `id="history-outstanding-withholding">32.70`, `id="history-outstanding-total">1060.00`, "Outgoing cash · bank_transfer")
	assertNoPaymentActions(t, history.Body.String())
	withheldHistory := webRequest(t, handler, http.MethodGet, "/expenses/"+withheldID+"/payments", preparer, nil)
	assertReadOnlyBodyContains(t, withheldHistory.Body.String(), "READ-ONLY-WHT", "READ-ONLY-CERT", "Zero-cash withholding settlement · no bank transfer",
		`id="history-expected-withholding">1090.00`, `id="history-cash-paid">0.00`, `id="history-confirmed-withholding">1090.00`, `id="history-outstanding-withholding">0.00`)

	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/"+cashPaymentID+"/reverse", "approver-token", "read-only-reversal", `{"reason":"Read-only history reversal"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("reversal history fixture = %d %s", response.Code, response.Body.String())
	}
	reversedHistory := webRequest(t, handler, http.MethodGet, "/expenses/"+firstID+"/payments", preparer, nil)
	assertReadOnlyBodyContains(t, reversedHistory.Body.String(), "Negative reversal", "-100.00", "Read-only history reversal",
		`id="history-cash-paid">0.00`, `id="history-outstanding-cash">1127.30`, `id="history-outstanding-withholding">32.70`, `id="history-outstanding-total">1160.00`)
	assertNoPaymentActions(t, reversedHistory.Body.String())
	missingDetail := webRequest(t, handler, http.MethodGet, "/payments/"+cashPaymentID, approver, nil)
	if missingDetail.Code != http.StatusNotFound {
		t.Fatalf("read-only stage unexpectedly exposed payment detail: %d", missingDetail.Code)
	}
	anonymous := webRequest(t, handler, http.MethodGet, "/payables", nil, nil)
	if anonymous.Code != http.StatusSeeOther || !strings.HasPrefix(anonymous.Header().Get("Location"), "/login") {
		t.Fatalf("anonymous payables request = %d %s", anonymous.Code, anonymous.Header().Get("Location"))
	}
}

func assertNoPaymentActions(t *testing.T, html string) {
	t.Helper()
	for _, forbidden := range []string{"/payments/new", "/payments/preview", "/payments/allocations", "/reverse", `href="/payments/`, `id="payment-form"`, `id="reverse-payment"`} {
		if strings.Contains(html, forbidden) {
			t.Errorf("read-only page contains payment action/link %q: %s", forbidden, html)
		}
	}
}

func assertReadOnlyPayableRow(t *testing.T, html, expenseID, expected, outstanding string) {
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

func assertReadOnlyBodyContains(t *testing.T, html string, values ...string) {
	t.Helper()
	for _, value := range values {
		if !strings.Contains(html, value) {
			t.Errorf("response does not contain %q: %s", value, html)
		}
	}
}
