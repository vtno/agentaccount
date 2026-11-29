package httpapi_test

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestRealSalesPDFRoutesStatusesCopiesHeadersAndNoMutation(t *testing.T) {
	handler := testServer(t)
	cookie := loginWeb(t, handler, "demo-preparer")
	for _, status := range []string{"draft", "issued", "void"} {
		t.Run(status, func(t *testing.T) {
			created := createSalesActionFixture(t, handler, "sales-pdf-"+status, "invoice")
			id := created["id"].(string)
			number := "INV-PDF-" + strings.ToUpper(status)
			if status != "draft" {
				response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/issue", "preparer-token", "sales-pdf-issue-"+status, fmt.Sprintf(`{"expected_version":1,"number":%q}`, number))
				if response.Code != http.StatusOK {
					t.Fatalf("issue = %d %s", response.Code, response.Body.String())
				}
				created = salesFrom(t, body)
			}
			if status == "void" {
				response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/void", "approver-token", "sales-pdf-void", `{"expected_version":2,"reason":"Synthetic cancellation"}`)
				if response.Code != http.StatusOK || salesFrom(t, body)["status"] != "void" {
					t.Fatalf("void = %d %s", response.Code, response.Body.String())
				}
			}

			_, before := apiRequest(t, handler, http.MethodGet, "/api/v1/sales/"+id, "preparer-token", "", "")
			_, beforeAudit := apiRequest(t, handler, http.MethodGet, "/api/v1/sales/"+id+"/audit", "preparer-token", "", "")
			path := "/api/v1/sales/" + id + "/pdf"
			apiResponse := rawPurchasePDFRequest(t, handler, http.MethodGet, path, "preparer-token", nil)
			webResponse := rawPurchasePDFRequest(t, handler, http.MethodGet, "/sales/"+id+"/pdf", "", cookie)
			if apiResponse.Code != http.StatusOK || webResponse.Code != http.StatusOK || !bytes.Equal(apiResponse.Body.Bytes(), webResponse.Body.Bytes()) {
				t.Fatalf("API/web PDF = %d/%d, equal %v", apiResponse.Code, webResponse.Code, bytes.Equal(apiResponse.Body.Bytes(), webResponse.Body.Bytes()))
			}
			filename := "invoice-" + number + ".pdf"
			if status == "draft" {
				filename = "invoice-draft-" + id + ".pdf"
			}
			for name, response := range map[string]*http.Response{"api": apiResponse.Result(), "web": webResponse.Result()} {
				if response.Header.Get("Content-Type") != "application/pdf" || response.Header.Get("Content-Disposition") != `inline; filename="`+filename+`"` ||
					response.Header.Get("Content-Length") != strconv.Itoa(apiResponse.Body.Len()) || response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("X-Content-Type-Options") != "nosniff" {
					t.Fatalf("%s headers = %+v", name, response.Header)
				}
			}
			text := salesHTTPPDFText(t, apiResponse.Body.Bytes())
			if status == "draft" && !strings.Contains(text, "DRAFT") || status == "void" && !strings.Contains(text, "VOID") || status != "draft" && !strings.Contains(text, number) {
				t.Fatalf("%s PDF text has wrong markings:\n%s", status, text)
			}

			if status != "draft" {
				apiCopy := rawPurchasePDFRequest(t, handler, http.MethodGet, path+"?copy=true", "preparer-token", nil)
				webCopy := rawPurchasePDFRequest(t, handler, http.MethodGet, "/sales/"+id+"/pdf?copy=true", "", cookie)
				if !bytes.Equal(apiCopy.Body.Bytes(), webCopy.Body.Bytes()) || bytes.Equal(apiCopy.Body.Bytes(), apiResponse.Body.Bytes()) || !strings.Contains(salesHTTPPDFText(t, apiCopy.Body.Bytes()), "COPY") {
					t.Fatal("original/copy downloads are inconsistent")
				}
				if got := apiCopy.Header().Get("Content-Disposition"); got != `inline; filename="invoice-`+number+`-copy.pdf"` {
					t.Fatalf("copy filename = %q", got)
				}
			}
			_, after := apiRequest(t, handler, http.MethodGet, "/api/v1/sales/"+id, "preparer-token", "", "")
			_, afterAudit := apiRequest(t, handler, http.MethodGet, "/api/v1/sales/"+id+"/audit", "preparer-token", "", "")
			if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(beforeAudit, afterAudit) {
				t.Fatal("PDF downloads mutated the sales document or audit history")
			}
		})
	}
}

func TestRealReceiptPDFUsesActualPaymentSnapshots(t *testing.T) {
	handler := testServer(t)
	invoice := issueSalesActionFixture(t, handler, "receipt-pdf-invoice", "invoice")
	invoiceID := invoice["id"].(string)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming", "approver-token", "receipt-pdf-payment", incomingPaymentFixture(invoiceID, "100.00", "10.00"))
	if response.Code != http.StatusCreated {
		t.Fatalf("payment = %d %s", response.Code, response.Body.String())
	}
	firstPayment := paymentFrom(t, body)
	allocationID := firstPayment["allocations"].([]any)[0].(map[string]any)["id"].(string)
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming", "approver-token", "receipt-pdf-payment-unselected", incomingPaymentFixture(invoiceID, "200.00", "5.00"))
	if response.Code != http.StatusCreated {
		t.Fatalf("unselected payment = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/receipts", "preparer-token", "receipt-pdf-create", receiptInput(invoiceID, allocationID))
	if response.Code != http.StatusCreated {
		t.Fatalf("receipt = %d %s", response.Code, response.Body.String())
	}
	receipt := salesFrom(t, body)
	id := receipt["id"].(string)
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/issue", "preparer-token", "receipt-pdf-issue", `{"expected_version":1,"number":"REC-PDF-001"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("issue receipt = %d %s", response.Code, response.Body.String())
	}
	pdfResponse := rawPurchasePDFRequest(t, handler, http.MethodGet, "/api/v1/sales/"+id+"/pdf", "demo-unknown", nil)
	text := salesHTTPPDFText(t, pdfResponse.Body.Bytes())
	for _, expected := range []string{
		"REC-PDF-001", invoice["number"].(string), "2026-11-15", "bank_transfer", "CUSTOMER-TRANSFER-001", "WHT-CERT-001", "100.00", "10.00", "ACTUAL CASH RECEIVED",
		"OUTSTANDING CASH AT ISSUE", "827.30", "OUTSTANDING WITHHOLDING AT ISSUE", "17.70", "OUTSTANDING TOTAL AT ISSUE", "845.00",
	} {
		if !strings.Contains(text, expected) {
			t.Errorf("receipt PDF missing %q:\n%s", expected, text)
		}
	}

	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming", "approver-token", "receipt-pdf-payment-after-issue", incomingPaymentFixture(invoiceID, "300.00", "0.00"))
	if response.Code != http.StatusCreated {
		t.Fatalf("post-issue payment = %d %s", response.Code, response.Body.String())
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/payments/incoming/"+firstPayment["id"].(string)+"/reverse", "approver-token", "receipt-pdf-reverse", `{"reason":"Reverse selected payment after receipt issue"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("post-issue reversal = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/invoices/"+invoiceID+"/balance", "approver-token", "", "")
	if response.Code != http.StatusOK {
		t.Fatalf("current invoice balance = %d %s", response.Code, response.Body.String())
	}
	balance := body["balance"].(map[string]any)
	if balance["outstanding_cash"] != "627.30" || balance["outstanding_withholding"] != "27.70" {
		t.Fatalf("mutable balance after later history = %d %+v", response.Code, balance)
	}
	stableResponse := rawPurchasePDFRequest(t, handler, http.MethodGet, "/api/v1/sales/"+id+"/pdf", "demo-unknown", nil)
	if stableResponse.Code != http.StatusOK || !bytes.Equal(stableResponse.Body.Bytes(), pdfResponse.Body.Bytes()) {
		t.Fatal("issued receipt PDF changed after subsequent payment and reversal")
	}
}

func TestSalesPDFErrorsMethodsAndTemplateControls(t *testing.T) {
	handler := testServer(t)
	draft := createSalesActionFixture(t, handler, "sales-pdf-errors", "invoice")
	id := draft["id"].(string)
	for _, test := range []struct {
		name, path, token string
		code              int
		field             string
	}{{"authentication", "/api/v1/sales/" + id + "/pdf", "", http.StatusUnauthorized, ""}, {"isolation", "/api/v1/sales/" + id + "/pdf", "other-token", http.StatusNotFound, ""}, {"missing", "/api/v1/sales/missing/pdf", "preparer-token", http.StatusNotFound, ""}, {"invalid copy", "/api/v1/sales/" + id + "/pdf?copy=perhaps", "preparer-token", http.StatusBadRequest, "copy"}, {"empty copy", "/api/v1/sales/" + id + "/pdf?copy=", "preparer-token", http.StatusBadRequest, "copy"}, {"repeated copy", "/api/v1/sales/" + id + "/pdf?copy=true&copy=false", "preparer-token", http.StatusBadRequest, "copy"}} {
		t.Run(test.name, func(t *testing.T) {
			response, body := apiRequest(t, handler, http.MethodGet, test.path, test.token, "", "")
			if response.Code != test.code {
				t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
			}
			if test.field != "" && errorFrom(t, body)["field"] != test.field {
				t.Fatalf("error = %+v", body)
			}
		})
	}
	response, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/sales/"+id+"/pdf", "preparer-token", "", "")
	if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("API method = %d %+v", response.Code, response.Header())
	}
	viewer := rawPurchasePDFRequest(t, handler, http.MethodGet, "/api/v1/sales/"+id+"/pdf", "demo-unknown", nil)
	if viewer.Code != http.StatusOK {
		t.Fatalf("authenticated read-only role = %d %s", viewer.Code, viewer.Body.String())
	}

	cookie := loginWeb(t, handler, "demo-preparer")
	editor := webRequest(t, handler, http.MethodGet, "/sales/"+id+"/edit", cookie, nil)
	assertBodyContains(t, editor, `id="editor-sales-pdf-preview" href="/sales/`+id+`/pdf"`)
	newEditor := webRequest(t, handler, http.MethodGet, "/sales/new", cookie, nil)
	if strings.Contains(newEditor.Body.String(), "editor-sales-pdf-preview") {
		t.Fatal("unsaved editor exposes a PDF preview")
	}
	webMethod := webRequest(t, handler, http.MethodPut, "/sales/"+id+"/pdf", cookie, nil)
	if webMethod.Code != http.StatusMethodNotAllowed || webMethod.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("web method = %d %+v", webMethod.Code, webMethod.Header())
	}
	anonymous := webRequest(t, handler, http.MethodGet, "/sales/"+id+"/pdf", nil, nil)
	if anonymous.Code != http.StatusSeeOther || !strings.HasPrefix(anonymous.Header().Get("Location"), "/login?next=") {
		t.Fatalf("anonymous web = %d %+v", anonymous.Code, anonymous.Header())
	}
}

func salesHTTPPDFText(t *testing.T, data []byte) string {
	t.Helper()
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		t.Fatalf("not a PDF: %q", data[:min(len(data), 100)])
	}
	tool, err := exec.LookPath("pdftotext")
	if err != nil {
		t.Skip("pdftotext unavailable")
	}
	path := filepath.Join(t.TempDir(), "sales.pdf")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command(tool, "-layout", path, "-").CombinedOutput()
	if err != nil {
		t.Fatalf("pdftotext: %v\n%s", err, output)
	}
	return string(output)
}
