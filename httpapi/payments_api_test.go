package httpapi_test

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func approvedExpenseForPayment(t *testing.T, handler http.Handler, input string) string {
	t.Helper()
	createKey := fmt.Sprintf("payment-fixture-create-%x", sha256.Sum256([]byte(input)))
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", createKey, input)
	if response.Code != http.StatusCreated {
		t.Fatalf("create payment fixture = %d %s", response.Code, response.Body.String())
	}
	id := expenseFrom(t, body)["id"].(string)
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/"+id+"/submit", "preparer-token", "payment-fixture-submit-"+id, `{"expected_version":1}`)
	if response.Code != http.StatusOK {
		t.Fatalf("submit payment fixture = %d %s", response.Code, response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/"+id+"/approve", "approver-token", "payment-fixture-approve-"+id, `{"expected_version":2}`)
	if response.Code != http.StatusOK {
		t.Fatalf("approve payment fixture = %d %s", response.Code, response.Body.String())
	}
	return id
}

func paymentFixture(input, number string) string {
	return strings.Replace(input, `"BILL-042"`, `"`+number+`"`, 1)
}

func fullyWithheldFixture(number string) string {
	input := paymentFixture(expenseInput, number)
	input = strings.Replace(input, `"withholding_rate":"3"`, `"withholding_rate":"100"`, 1)
	return strings.Replace(input, `"vat_treatment":"excluded","vat_rate":"7"`, `"vat_treatment":"none","vat_rate":"0"`, 1)
}

func cashPaymentFixture(expenseID, cash, withholding, reference string) string {
	return fmt.Sprintf(`{"payment_date":"2026-11-15","method":"bank_transfer","reference":%q,"cash":%q,"allocations":[{"expense_id":%q,"cash":%q,"confirmed_withholding":%q,"withholding_reference":"WHT-CERT-001"}]}`,
		reference, cash, expenseID, cash, withholding)
}

func paymentFrom(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	value, ok := body["payment"].(map[string]any)
	if !ok {
		t.Fatalf("missing payment: %+v", body)
	}
	return value
}

func errorFrom(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	value, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("missing error: %+v", body)
	}
	return value
}

func TestHTTPPaymentLifecycleReplayAuthorizationAndHistory(t *testing.T) {
	handler := testServer(t)
	expenseID := approvedExpenseForPayment(t, handler, paymentFixture(expenseInput, "PAY-HTTP-001"))
	input := cashPaymentFixture(expenseID, "100.00", "0.00", "PAYMENT-001")
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/payments", "approver-token", "http-pay-1", input)
	if response.Code != http.StatusCreated {
		t.Fatalf("record payment = %d %s", response.Code, response.Body.String())
	}
	first := paymentFrom(t, body)
	if first["id"] != "exp-test-005" || first["version"] != float64(1) || first["status"] != "recorded" ||
		first["kind"] != "cash_payment" || first["direction"] != "outgoing" || first["cash"] != "100.00" ||
		first["currency"] != "THB" {
		t.Fatalf("cash payment representation = %+v", first)
	}
	if first["web_url"] != "/payments/"+first["id"].(string) {
		t.Fatalf("payment web view link = %+v", first)
	}
	allocations := first["allocations"].([]any)
	allocation := allocations[0].(map[string]any)
	if allocation["id"] != "exp-test-006" || allocation["allocated_at"] != "2026-11-15T10:30:00Z" ||
		allocation["cash"] != "100.00" || allocation["confirmed_withholding"] != "0.00" || allocation["web_url"] != "/expenses/"+expenseID {
		t.Fatalf("generated allocation identity = %+v", allocation)
	}
	if len(first["next_actions"].([]any)) != 1 || first["next_actions"].([]any)[0].(map[string]any)["action"] != "reverse" {
		t.Fatalf("approver payment actions = %+v", first["next_actions"])
	}

	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/payments", "approver-token", "http-pay-1", input)
	if response.Code != http.StatusCreated || paymentFrom(t, body)["id"] != first["id"] {
		t.Fatalf("payment replay = %d %s", response.Code, response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/payments", "preparer-token", "http-pay-1", input)
	if response.Code != http.StatusForbidden {
		t.Fatalf("preparer replayed payment = %d %s", response.Code, response.Body.String())
	}
	conflicting := strings.Replace(input, "PAYMENT-001", "PAYMENT-CHANGED", 1)
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/payments", "approver-token", "http-pay-1", conflicting)
	if response.Code != http.StatusConflict {
		t.Fatalf("payment idempotency conflict = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/payments/"+first["id"].(string), "preparer-token", "", "")
	if response.Code != http.StatusOK || len(paymentFrom(t, body)["next_actions"].([]any)) != 0 {
		t.Fatalf("preparer payment read = %d %s", response.Code, response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodGet, "/api/v1/payments/"+first["id"].(string), "other-token", "", "")
	if response.Code != http.StatusNotFound {
		t.Fatalf("cross-company payment get = %d", response.Code)
	}

	secondInput := cashPaymentFixture(expenseID, "1027.30", "32.70", "PAYMENT-002")
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/payments", "approver-token", "http-pay-2", secondInput)
	second := paymentFrom(t, body)
	if response.Code != http.StatusCreated || second["cash"] != "1027.30" {
		t.Fatalf("second payment = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/payables?party=sup-001&status=settled", "preparer-token", "", "")
	payables := body["payables"].([]any)
	if response.Code != http.StatusOK || len(payables) != 1 {
		t.Fatalf("settled payable = %d %s", response.Code, response.Body.String())
	}
	settled := payables[0].(map[string]any)
	if settled["gross"] != "1160.00" || settled["expected_withholding"] != "32.70" || settled["cash_paid"] != "1127.30" ||
		settled["confirmed_withholding"] != "32.70" || settled["outstanding_cash"] != "0.00" || settled["outstanding_total"] != "0.00" ||
		settled["status"] != "settled" || len(settled["next_actions"].([]any)) != 0 {
		t.Fatalf("settled payable totals = %+v", settled)
	}

	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/"+first["id"].(string)+"/reverse", "preparer-token", "http-reverse-1", `{"reason":"Duplicate transfer"}`)
	if response.Code != http.StatusForbidden {
		t.Fatalf("preparer reverse = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/"+first["id"].(string)+"/reverse", "approver-token", "http-reverse-1", `{"reason":"Duplicate transfer"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("reverse = %d %s", response.Code, response.Body.String())
	}
	reversed := paymentFrom(t, body)
	reversal := reversed["reversal"].(map[string]any)
	if reversed["version"] != float64(2) || reversed["status"] != "reversed" || reversal["reason"] != "Duplicate transfer" ||
		reversal["allocations"].([]any)[0].(map[string]any)["cash"] != "-100.00" || len(reversed["next_actions"].([]any)) != 0 {
		t.Fatalf("reversal representation = %+v", reversed)
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/"+first["id"].(string)+"/reverse", "approver-token", "http-reverse-1", `{"reason":"Duplicate transfer"}`)
	if response.Code != http.StatusOK || paymentFrom(t, body)["reversal"].(map[string]any)["id"] != reversal["id"] {
		t.Fatalf("reverse replay = %d %s", response.Code, response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/"+first["id"].(string)+"/reverse", "preparer-token", "http-reverse-1", `{"reason":"Duplicate transfer"}`)
	if response.Code != http.StatusForbidden {
		t.Fatalf("preparer reverse replay = %d", response.Code)
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/"+first["id"].(string)+"/reverse", "approver-token", "http-reverse-1", `{"reason":"Changed"}`)
	if response.Code != http.StatusConflict {
		t.Fatalf("reverse idempotency conflict = %d", response.Code)
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/"+first["id"].(string)+"/reverse", "approver-token", "http-reverse-2", `{"reason":"Duplicate transfer"}`)
	current := errorFrom(t, body)
	if response.Code != http.StatusConflict || current["current_status"] != "reversed" || current["current_version"] != float64(2) {
		t.Fatalf("second reverse = %d %s", response.Code, response.Body.String())
	}

	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/expenses/"+expenseID+"/payments", "preparer-token", "", "")
	history := body["payments"].([]any)
	if response.Code != http.StatusOK || len(history) != 2 {
		t.Fatalf("payment history = %d %s", response.Code, response.Body.String())
	}
	var historyReversal map[string]any
	for _, item := range history {
		record := item.(map[string]any)
		if record["kind"] != "cash_payment" || record["direction"] != "outgoing" {
			t.Fatalf("cash history kind = %+v", record)
		}
		if record["id"] == first["id"] {
			historyReversal = record
		}
	}
	if historyReversal == nil || historyReversal["reversal"].(map[string]any)["allocations"].([]any)[0].(map[string]any)["cash"] != "-100.00" {
		t.Fatalf("history lacks negative reversal effect: %+v", history)
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/payables/outstanding", "preparer-token", "", "")
	outstanding := body["payables"].([]any)[0].(map[string]any)
	if outstanding["status"] != "partially_paid" || outstanding["cash_paid"] != "1027.30" || outstanding["outstanding_total"] != "100.00" {
		t.Fatalf("payable after reversal = %+v", outstanding)
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/expenses/"+expenseID+"/payments", "other-token", "", "")
	if response.Code != http.StatusOK || body["count"] != float64(0) {
		t.Fatalf("cross-company history = %d %s", response.Code, response.Body.String())
	}
}

func TestHTTPWithholdingSettlementHasNoCashTransferAndReverses(t *testing.T) {
	handler := testServer(t)
	expenseID := approvedExpenseForPayment(t, handler, fullyWithheldFixture("WHT-HTTP-001"))
	response, body := apiRequest(t, handler, http.MethodGet, "/api/v1/payables?status=unpaid", "approver-token", "", "")
	payable := body["payables"].([]any)[0].(map[string]any)
	actions := payable["next_actions"].([]any)
	if payable["outstanding_cash"] != "0.00" || len(actions) != 1 || actions[0].(map[string]any)["action"] != "record_withholding" {
		t.Fatalf("withholding next action = %+v", payable)
	}
	input := fmt.Sprintf(`{"payment_date":"2026-11-15","reference":"WHT-SETTLEMENT-001","allocations":[{"expense_id":%q,"confirmed_withholding":"1090.00","withholding_reference":"WHT-CERT-1090"}]}`, expenseID)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/withholding-settlements", "approver-token", "http-wht-1", input)
	if response.Code != http.StatusCreated {
		t.Fatalf("withholding settlement = %d %s", response.Code, response.Body.String())
	}
	record := paymentFrom(t, body)
	if record["kind"] != "withholding_settlement" || record["cash"] != "0.00" || record["allocations"].([]any)[0].(map[string]any)["confirmed_withholding"] != "1090.00" {
		t.Fatalf("withholding representation = %+v", record)
	}
	if _, ok := record["direction"]; ok {
		t.Fatalf("withholding settlement described as a cash direction: %+v", record)
	}
	if _, ok := record["method"]; ok {
		t.Fatalf("withholding settlement described as a bank transfer: %+v", record)
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/payables?status=settled", "preparer-token", "", "")
	settled := body["payables"].([]any)[0].(map[string]any)
	if settled["cash_paid"] != "0.00" || settled["confirmed_withholding"] != "1090.00" || settled["outstanding_total"] != "0.00" {
		t.Fatalf("withheld payable = %+v", settled)
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/"+record["id"].(string)+"/reverse", "approver-token", "http-wht-reverse", `{"reason":"Certificate cancelled"}`)
	reversal := paymentFrom(t, body)["reversal"].(map[string]any)["allocations"].([]any)[0].(map[string]any)
	if response.Code != http.StatusOK || reversal["cash"] != "0.00" || reversal["confirmed_withholding"] != "-1090.00" {
		t.Fatalf("withholding reversal = %d %s", response.Code, response.Body.String())
	}
}

func TestHTTPPaymentValidationMultipleAllocationsAndPayableQueries(t *testing.T) {
	handler := testServer(t)
	firstID := approvedExpenseForPayment(t, handler, paymentFixture(expenseInput, "PAY-FILTER-A"))
	secondInput := strings.Replace(paymentFixture(expenseInput, "PAY-FILTER-B"), `"supplier_id":"sup-001"`, `"supplier_id":"sup-002"`, 1)
	secondInput = strings.Replace(secondInput, `"document_date":"2026-11-14"`, `"document_date":"2026-11-13"`, 1)
	secondID := approvedExpenseForPayment(t, handler, secondInput)
	thirdID := approvedExpenseForPayment(t, handler, fullyWithheldFixture("PAY-FILTER-C"))

	multiple := fmt.Sprintf(`{"payment_date":"2026-11-15","method":"bank_transfer","reference":"SPLIT-PAYMENT","cash":"200.00","allocations":[{"expense_id":%q,"cash":"100.00","confirmed_withholding":"0.00"},{"expense_id":%q,"cash":"100.00","confirmed_withholding":"0.00"}]}`, firstID, secondID)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/payments", "approver-token", "http-split-payment", multiple)
	if response.Code != http.StatusCreated || len(paymentFrom(t, body)["allocations"].([]any)) != 2 {
		t.Fatalf("multiple allocations = %d %s", response.Code, response.Body.String())
	}
	withholding := fmt.Sprintf(`{"payment_date":"2026-11-15","reference":"FILTER-WHT","allocations":[{"expense_id":%q,"confirmed_withholding":"1090.00","withholding_reference":"FILTER-CERT"}]}`, thirdID)
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/withholding-settlements", "approver-token", "http-filter-wht", withholding)
	if response.Code != http.StatusCreated {
		t.Fatalf("filter withholding = %d %s", response.Code, response.Body.String())
	}

	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/payables?sort=document_date_asc&page=2&page_size=1", "approver-token", "", "")
	payables := body["payables"].([]any)
	if response.Code != http.StatusOK || body["total"] != float64(3) || body["total_pages"] != float64(3) || len(payables) != 1 || payables[0].(map[string]any)["expense_id"] != firstID {
		t.Fatalf("payable deterministic pagination = %d %s", response.Code, response.Body.String())
	}
	totals := body["totals"].(map[string]any)
	if totals["count"] != float64(3) || totals["gross"] != "3410.00" || totals["expected_withholding"] != "1155.40" ||
		totals["cash_paid"] != "200.00" || totals["confirmed_withholding"] != "1090.00" || totals["outstanding_cash"] != "2054.60" ||
		totals["outstanding_withholding"] != "65.40" || totals["outstanding_total"] != "2120.00" {
		t.Fatalf("filtered payable totals = %+v", totals)
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/payables?party=sup-001&status=partially_paid&from=2026-11-14&to=2026-11-14", "preparer-token", "", "")
	payables = body["payables"].([]any)
	if len(payables) != 1 || payables[0].(map[string]any)["expense_id"] != firstID || len(payables[0].(map[string]any)["next_actions"].([]any)) != 0 {
		t.Fatalf("filtered preparer payables = %s", response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/payables/outstanding?party=sup-001&sort=outstanding_total_desc&page=1&page_size=1", "approver-token", "", "")
	payables = body["payables"].([]any)
	if body["outstanding_only"] != true || body["total"] != float64(1) || payables[0].(map[string]any)["expense_id"] != firstID {
		t.Fatalf("outstanding payable query = %s", response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/payables?status=invalid", "preparer-token", "", "")
	if response.Code != http.StatusBadRequest || errorFrom(t, body)["field"] != "status" {
		t.Fatalf("payable status validation = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/payables?page_size=101", "preparer-token", "", "")
	if response.Code != http.StatusBadRequest || errorFrom(t, body)["field"] != "page_size" {
		t.Fatalf("payable page validation = %d %s", response.Code, response.Body.String())
	}

	invalid := cashPaymentFixture(firstID, "2000.00", "0.00", "INVALID-DECIMAL")
	invalid = strings.Replace(invalid, `"cash":"2000.00","confirmed_withholding"`, `"cash":"2000.001","confirmed_withholding"`, 1)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/payments", "approver-token", "http-invalid-decimal", invalid)
	detail := errorFrom(t, body)
	if response.Code != http.StatusBadRequest || detail["field"] != "cash" || detail["allocation_index"] != float64(0) {
		t.Fatalf("decimal validation metadata = %d %s", response.Code, response.Body.String())
	}
	invalid = cashPaymentFixture(firstID, "2000.00", "0.00", "OVER-ALLOCATION")
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/payments", "approver-token", "http-over-allocation", invalid)
	detail = errorFrom(t, body)
	if response.Code != http.StatusBadRequest || detail["field"] != "cash" || detail["allocation_index"] != float64(0) {
		t.Fatalf("allocation validation metadata = %d %s", response.Code, response.Body.String())
	}
	invalid = strings.Replace(cashPaymentFixture(firstID, "1.00", "0.00", "BAD-DATE"), `"2026-11-15"`, `"15/11/2026"`, 1)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/payments", "approver-token", "http-invalid-date", invalid)
	if response.Code != http.StatusBadRequest || errorFrom(t, body)["field"] != "payment_date" {
		t.Fatalf("date validation metadata = %d %s", response.Code, response.Body.String())
	}
	malicious := strings.TrimSuffix(cashPaymentFixture(firstID, "1.00", "0.00", "BAD-ACTOR"), "}") + `,"actor":{"role":"owner","company_id":"company-other"}}`
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/payments", "preparer-token", "http-bad-actor", malicious)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("free-form payment actor accepted = %d", response.Code)
	}
}
