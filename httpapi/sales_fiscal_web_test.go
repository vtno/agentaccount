package httpapi_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestWebFiscalDocumentWorkflowsAndPermissions(t *testing.T) {
	handler := testServer(t)
	invoice := issueSalesActionFixture(t, handler, "fiscal-web", "invoice")
	invoiceID := invoice["id"].(string)
	payment, allocation := fiscalPaymentFixture(t, handler, invoiceID, "fiscal-web-payment", "100.00")
	allocationID := allocation["id"].(string)
	owner := loginWeb(t, handler, "demo-owner")

	invoicePage := webRequest(t, handler, http.MethodGet, "/sales/"+invoiceID, owner, nil)
	assertBodyContains(t, invoicePage, `id="new-receipt-link"`, `id="new-tax-invoice-link"`)
	receiptForm := webRequest(t, handler, http.MethodGet, "/receipts/new?invoice_id="+invoiceID, owner, nil)
	assertBodyContains(t, receiptForm, "New receipt", "Actual payment allocations", allocationID, invoice["number"].(string))
	receiptValues := url.Values{
		"csrf": {extractCSRF(t, receiptForm.Body.String())}, "idempotency_key": {"fiscal-web-receipt-create"},
		"source_invoice_id": {invoiceID}, "allocation_ids": {allocationID}, "document_date": {"2026-11-16"},
		"reference": {"ใบเสร็จ-WEB-001"}, "remarks": {"Fictional browser receipt"},
	}
	createdReceipt := webRequest(t, handler, http.MethodPost, "/receipts", owner, receiptValues)
	if createdReceipt.Code != http.StatusSeeOther || !strings.HasPrefix(createdReceipt.Header().Get("Location"), "/sales/") {
		t.Fatalf("web receipt create = %d %s", createdReceipt.Code, createdReceipt.Body.String())
	}
	receiptPath := createdReceipt.Header().Get("Location")
	receiptDetail := webRequest(t, handler, http.MethodGet, receiptPath, owner, nil)
	assertBodyContains(t, receiptDetail, `id="fiscal-source-invoice"`, `id="receipt-payment-snapshots"`, `data-payment-allocation-id="`+allocationID+`"`,
		`data-related-sales-id="`+invoiceID+`"`, "sales.create_receipt", "ใบเสร็จ-WEB-001", `id="receipt-received-cash">100.00`)
	if strings.Contains(receiptDetail.Body.String(), `id="edit-sale"`) {
		t.Fatal("fiscal draft exposed ordinary editor")
	}
	if response := webRequest(t, handler, http.MethodGet, receiptPath+"/edit", owner, nil); response.Code != http.StatusConflict {
		t.Fatalf("fiscal edit = %d %s", response.Code, response.Body.String())
	}
	list := webRequest(t, handler, http.MethodGet, "/sales?type=receipt", owner, nil)
	assertBodyContains(t, list, "1 matching sales documents", `data-sales-id="`+strings.TrimPrefix(receiptPath, "/sales/")+`"`)

	issuePage := webRequest(t, handler, http.MethodGet, receiptPath+"/issue", owner, nil)
	assertBodyContains(t, issuePage, "issue receipt", `id="sales-issue-form"`, "Actual cash received", `id="sales-issue-total">100.00 THB`,
		"Confirmed withholding", `id="sales-issue-withholding">0.00 THB`, "Source invoice gross")
	issued := webRequest(t, handler, http.MethodPost, receiptPath+"/issue", owner, url.Values{
		"csrf": {extractCSRF(t, issuePage.Body.String())}, "version": {"1"}, "idempotency_key": {"fiscal-web-receipt-issue"}, "number": {"RC-WEB-001"},
	})
	if issued.Code != http.StatusSeeOther {
		t.Fatalf("web receipt issue = %d %s", issued.Code, issued.Body.String())
	}
	voidPage := webRequest(t, handler, http.MethodGet, receiptPath+"/void", owner, nil)
	assertBodyContains(t, voidPage, "void receipt", `id="sales-void-form"`, "Actual cash received", `id="sales-void-total">100.00 THB`)
	voided := webRequest(t, handler, http.MethodPost, receiptPath+"/void", owner, url.Values{
		"csrf": {extractCSRF(t, voidPage.Body.String())}, "version": {"2"}, "idempotency_key": {"fiscal-web-receipt-void"}, "reason": {"Browser fiscal correction"},
	})
	if voided.Code != http.StatusSeeOther {
		t.Fatalf("web receipt void = %d %s", voided.Code, voided.Body.String())
	}
	receiptDetail = webRequest(t, handler, http.MethodGet, receiptPath, owner, nil)
	assertBodyContains(t, receiptDetail, "RC-WEB-001", "Browser fiscal correction", "sales.issue", "sales.void", "100.00")

	taxForm := webRequest(t, handler, http.MethodGet, "/tax-invoices/new?invoice_id="+invoiceID, owner, nil)
	assertBodyContains(t, taxForm, "New tax invoice", "Explicit tax date", invoice["number"].(string))
	taxValues := url.Values{
		"csrf": {extractCSRF(t, taxForm.Body.String())}, "idempotency_key": {"fiscal-web-tax-create"},
		"source_invoice_id": {invoiceID}, "document_date": {"2026-11-16"}, "tax_date": {"2026-11-15"},
		"reference": {"TAX-WEB-001"}, "remarks": {"Fictional browser tax invoice"},
	}
	createdTax := webRequest(t, handler, http.MethodPost, "/tax-invoices", owner, taxValues)
	if createdTax.Code != http.StatusSeeOther {
		t.Fatalf("web tax create = %d %s", createdTax.Code, createdTax.Body.String())
	}
	taxPath := createdTax.Header().Get("Location")
	taxDetail := webRequest(t, handler, http.MethodGet, taxPath, owner, nil)
	assertBodyContains(t, taxDetail, "2026-11-15", "user-owner", "sales.create_tax_invoice", `id="fiscal-source-invoice"`, `data-related-sales-id="`+invoiceID+`"`)
	taxIssuePage := webRequest(t, handler, http.MethodGet, taxPath+"/issue", owner, nil)
	issued = webRequest(t, handler, http.MethodPost, taxPath+"/issue", owner, url.Values{
		"csrf": {extractCSRF(t, taxIssuePage.Body.String())}, "version": {"1"}, "idempotency_key": {"fiscal-web-tax-issue"}, "number": {"TX-WEB-001"},
	})
	if issued.Code != http.StatusSeeOther {
		t.Fatalf("web tax issue = %d %s", issued.Code, issued.Body.String())
	}
	taxVoidPage := webRequest(t, handler, http.MethodGet, taxPath+"/void", owner, nil)
	voided = webRequest(t, handler, http.MethodPost, taxPath+"/void", owner, url.Values{
		"csrf": {extractCSRF(t, taxVoidPage.Body.String())}, "version": {"2"}, "idempotency_key": {"fiscal-web-tax-void"}, "reason": {"Browser tax correction"},
	})
	if voided.Code != http.StatusSeeOther {
		t.Fatalf("web tax void = %d %s", voided.Code, voided.Body.String())
	}
	taxDetail = webRequest(t, handler, http.MethodGet, taxPath, owner, nil)
	assertBodyContains(t, taxDetail, "TX-WEB-001", "Browser tax correction", "sales.void")

	preparer := loginWeb(t, handler, "demo-preparer")
	approver := loginWeb(t, handler, "demo-approver")
	if response := webRequest(t, handler, http.MethodGet, "/tax-invoices/new?invoice_id="+invoiceID, preparer, nil); response.Code != http.StatusForbidden {
		t.Fatalf("preparer tax form = %d", response.Code)
	}
	if response := webRequest(t, handler, http.MethodGet, "/receipts/new?invoice_id="+invoiceID, approver, nil); response.Code != http.StatusForbidden {
		t.Fatalf("approver receipt form = %d", response.Code)
	}
	withoutCSRF := receiptValues
	withoutCSRF.Del("csrf")
	if response := webRequest(t, handler, http.MethodPost, "/receipts", owner, withoutCSRF); response.Code != http.StatusForbidden {
		t.Fatalf("fiscal create without CSRF = %d", response.Code)
	}

	response, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming/"+payment["id"].(string)+"/reverse", "approver-token", "fiscal-web-reverse", `{"reason":"Reverse browser allocation"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("reverse browser payment = %d %s", response.Code, response.Body.String())
	}
	receiptForm = webRequest(t, handler, http.MethodGet, "/receipts/new?invoice_id="+invoiceID, owner, nil)
	assertBodyContains(t, receiptForm, "No remaining payment allocations")
	if strings.Contains(receiptForm.Body.String(), `name="allocation_ids" type="checkbox" value="`+allocationID+`"`) {
		t.Fatal("fully reversed allocation remains selectable")
	}
	receiptDetail = webRequest(t, handler, http.MethodGet, receiptPath, owner, nil)
	assertBodyContains(t, receiptDetail, `id="receipt-received-cash">100.00`)
}

func TestWebFiscalValidationAndIdempotencyRecovery(t *testing.T) {
	handler := testServer(t)
	invoice := issueSalesActionFixture(t, handler, "fiscal-web-validation", "invoice")
	invoiceID := invoice["id"].(string)
	_, allocation := fiscalPaymentFixture(t, handler, invoiceID, "fiscal-web-validation-payment", "100.00")
	owner := loginWeb(t, handler, "demo-owner")
	formPage := webRequest(t, handler, http.MethodGet, "/receipts/new?invoice_id="+invoiceID, owner, nil)
	values := url.Values{
		"csrf": {extractCSRF(t, formPage.Body.String())}, "idempotency_key": {"fiscal-web-invalid-allocation"},
		"source_invoice_id": {invoiceID}, "allocation_ids": {"missing-allocation"}, "document_date": {"2026-11-16"}, "reference": {"PRESERVE-ME"},
	}
	invalid := webRequest(t, handler, http.MethodPost, "/receipts", owner, values)
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid web allocation = %d %s", invalid.Code, invalid.Body.String())
	}
	assertBodyContains(t, invalid, "PRESERVE-ME", "payment allocation", `id="error-payment_allocations"`, `aria-describedby="error-payment_allocations"`)

	values.Set("allocation_ids", allocation["id"].(string))
	values.Set("idempotency_key", "fiscal-web-valid")
	created := webRequest(t, handler, http.MethodPost, "/receipts", owner, values)
	if created.Code != http.StatusSeeOther {
		t.Fatalf("valid web allocation = %d %s", created.Code, created.Body.String())
	}
	values.Set("reference", "CONFLICTING-VALUE")
	conflict := webRequest(t, handler, http.MethodPost, "/receipts", owner, values)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("web fiscal idempotency conflict = %d %s", conflict.Code, conflict.Body.String())
	}
	assertBodyContains(t, conflict, "CONFLICTING-VALUE", "new idempotency key")
	if key := purchaseEditorFormValue(t, conflict.Body.String(), "idempotency_key"); key == "" || key == "fiscal-web-valid" {
		t.Fatalf("fiscal conflict retained key %q", key)
	}

	taxPage := webRequest(t, handler, http.MethodGet, "/tax-invoices/new?invoice_id="+invoiceID, owner, nil)
	missingTaxDate := webRequest(t, handler, http.MethodPost, "/tax-invoices", owner, url.Values{
		"csrf": {extractCSRF(t, taxPage.Body.String())}, "idempotency_key": {"fiscal-web-missing-tax-date"},
		"source_invoice_id": {invoiceID}, "document_date": {"2026-11-16"}, "reference": {"TAX-PRESERVE"},
	})
	if missingTaxDate.Code != http.StatusBadRequest {
		t.Fatalf("missing browser tax date = %d %s", missingTaxDate.Code, missingTaxDate.Body.String())
	}
	assertBodyContains(t, missingTaxDate, "TAX-PRESERVE", "explicit tax date is required")
}
