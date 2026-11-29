package httpapi_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func incomingPaymentFixture(invoiceID, cash, withholding string) string {
	return fmt.Sprintf(`{"payment_date":"2026-11-15","method":"bank_transfer","reference":"CUSTOMER-TRANSFER-001","cash":%q,"allocations":[{"invoice_id":%q,"cash":%q,"confirmed_withholding":%q,"withholding_reference":"WHT-CERT-001"}]}`, cash, invoiceID, cash, withholding)
}

func TestHTTPIncomingPaymentLifecyclePreviewBalanceAndReverse(t *testing.T) {
	handler := testServer(t)
	invoice := issueSalesActionFixture(t, handler, "incoming-http", "invoice")
	invoiceID := invoice["id"].(string)

	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming/preview", "approver-token", "", `{"invoice_id":"`+invoiceID+`","cash":"100.00","confirmed_withholding":"0.00"}`)
	preview := body["preview"].(map[string]any)
	if response.Code != http.StatusOK || preview["cash_received"] != "100.00" || preview["outstanding_cash"] != "1027.30" ||
		preview["outstanding_withholding"] != "32.70" || preview["status"] != "partially_paid" || len(preview["next_actions"].([]any)) != 2 {
		t.Fatalf("incoming preview = %d %s", response.Code, response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming/preview", "preparer-token", "", `{"invoice_id":"`+invoiceID+`","cash":"100.00"}`)
	if response.Code != http.StatusForbidden {
		t.Fatalf("preparer preview = %d", response.Code)
	}

	input := incomingPaymentFixture(invoiceID, "100.00", "0.00")
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming", "approver-token", "incoming-http-1", input)
	if response.Code != http.StatusCreated {
		t.Fatalf("record incoming = %d %s", response.Code, response.Body.String())
	}
	first := paymentFrom(t, body)
	if first["direction"] != "incoming" || first["cash"] != "100.00" ||
		first["version"] != float64(1) || first["status"] != "recorded" {
		t.Fatalf("incoming payment = %+v", first)
	}
	if first["web_url"] != "/payments/incoming/"+first["id"].(string) {
		t.Fatalf("incoming payment web URL = %+v", first)
	}
	allocation := first["allocations"].([]any)[0].(map[string]any)
	if allocation["invoice_id"] != invoiceID || allocation["cash"] != "100.00" {
		t.Fatalf("incoming allocation = %+v", allocation)
	}
	if allocation["web_url"] != "/sales/"+invoiceID {
		t.Fatalf("incoming allocation web URL = %+v", allocation)
	}
	response, replayedBody := apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming", "approver-token", "incoming-http-1", input)
	if response.Code != http.StatusCreated || paymentFrom(t, replayedBody)["id"] != first["id"] {
		t.Fatalf("incoming replay = %d %s", response.Code, response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming", "preparer-token", "incoming-http-1", input)
	if response.Code != http.StatusForbidden {
		t.Fatalf("preparer incoming replay = %d", response.Code)
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming", "approver-token", "incoming-http-1", strings.Replace(input, "CUSTOMER-TRANSFER-001", "CHANGED", 1))
	if response.Code != http.StatusConflict {
		t.Fatalf("incoming replay conflict = %d", response.Code)
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/invoices/"+invoiceID+"/balance", "preparer-token", "", "")
	balance := body["balance"].(map[string]any)
	if response.Code != http.StatusOK || balance["cash_received"] != "100.00" || balance["outstanding_cash"] != "1027.30" || len(balance["next_actions"].([]any)) != 0 {
		t.Fatalf("invoice balance = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/payments/incoming/"+first["id"].(string), "preparer-token", "", "")
	if response.Code != http.StatusOK || paymentFrom(t, body)["id"] != first["id"] {
		t.Fatalf("incoming get = %d %s", response.Code, response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodGet, "/api/v1/payments/incoming/"+first["id"].(string), "other-token", "", "")
	if response.Code != http.StatusNotFound {
		t.Fatalf("cross-company incoming get = %d", response.Code)
	}

	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming/"+first["id"].(string)+"/reverse", "approver-token", "incoming-http-reverse", `{"reason":"Duplicate customer transfer"}`)
	reversed := paymentFrom(t, body)
	if response.Code != http.StatusOK || reversed["status"] != "reversed" || reversed["version"] != float64(2) ||
		reversed["reversal"].(map[string]any)["allocations"].([]any)[0].(map[string]any)["cash"] != "-100.00" {
		t.Fatalf("incoming reverse = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming/"+first["id"].(string)+"/reverse", "approver-token", "incoming-http-reverse", `{"reason":"Duplicate customer transfer"}`)
	if response.Code != http.StatusOK || paymentFrom(t, body)["reversal"].(map[string]any)["id"] != reversed["reversal"].(map[string]any)["id"] {
		t.Fatalf("incoming reverse replay = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming/"+first["id"].(string)+"/reverse", "approver-token", "incoming-http-reverse-2", `{"reason":"Again"}`)
	if response.Code != http.StatusConflict || errorFrom(t, body)["current_status"] != "reversed" || errorFrom(t, body)["current_version"] != float64(2) {
		t.Fatalf("second incoming reverse = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/invoices/"+invoiceID+"/payments", "preparer-token", "", "")
	if response.Code != http.StatusOK || body["count"] != float64(1) || body["payments"].([]any)[0].(map[string]any)["reversal"] == nil {
		t.Fatalf("incoming history = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/invoices/"+invoiceID+"/balance", "preparer-token", "", "")
	if response.Code != http.StatusOK || body["balance"].(map[string]any)["status"] != "unpaid" {
		t.Fatalf("balance after reversal = %d %s", response.Code, response.Body.String())
	}
}

func TestHTTPIncomingPaymentValidationAuthorizationAndRouting(t *testing.T) {
	handler := testServer(t)
	invoice := issueSalesActionFixture(t, handler, "incoming-validation", "invoice")
	invoiceID := invoice["id"].(string)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming", "approver-token", "incoming-overpay", incomingPaymentFixture(invoiceID, "2000.00", "0.00"))
	if response.Code != http.StatusBadRequest || errorFrom(t, body)["field"] != "cash" || errorFrom(t, body)["allocation_index"] != float64(0) {
		t.Fatalf("incoming overpayment = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming", "approver-token", "", incomingPaymentFixture(invoiceID, "100.00", "0.00"))
	if response.Code != http.StatusBadRequest || errorFrom(t, body)["field"] != "idempotency_key" {
		t.Fatalf("incoming missing key = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming", "wrong-token", "incoming-auth", incomingPaymentFixture(invoiceID, "100.00", "0.00"))
	if response.Code != http.StatusUnauthorized || errorFrom(t, body)["code"] != "authentication_required" {
		t.Fatalf("incoming authentication = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming", "approver-token", "incoming-decimal", strings.Replace(incomingPaymentFixture(invoiceID, "100.00", "0.00"), `"cash":"100.00","confirmed_withholding"`, `"cash":"100.001","confirmed_withholding"`, 1))
	if response.Code != http.StatusBadRequest || errorFrom(t, body)["allocation_index"] != float64(0) {
		t.Fatalf("incoming decimal = %d %s", response.Code, response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodGet, "/api/v1/payments/incoming", "approver-token", "", "")
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("incoming collection method = %d", response.Code)
	}
}
