package httpapi_test

import (
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func adjustmentWebValues(t *testing.T, page, sourceID, documentType, key string) url.Values {
	t.Helper()
	values := url.Values{
		"csrf": {extractCSRF(t, page)}, "idempotency_key": {key}, "source_document_id": {sourceID},
		"document_date": {"2026-11-17"}, "tax_date": {"2026-11-17"}, "reference": {"ADJ-WEB-REF"},
		"remarks": {"Fictional browser adjustment"}, "internal_notes": {"Browser review only"}, "reason": {"Browser source correction"},
		"line_0_present": {"1"}, "line_0_number": {"1"}, "line_0_source_line_number": {"1"},
		"line_0_description": {"Browser planning difference / งานเพิ่มเติม"}, "line_0_category": {"SERVICES|Services"},
		"line_0_unit": {"day"}, "line_0_unit_price": {"500.00"}, "line_0_discount": {"0.00"},
		"line_0_vat_treatment": {"excluded"}, "line_0_vat_rate": {"7"},
	}
	if documentType == "debit_note" {
		values.Set("line_0_quantity", "0.25")
		values["line_1_present"] = []string{"1"}
		values["line_1_number"] = []string{"2"}
		values["line_1_source_line_number"] = []string{"0"}
		values["line_1_description"] = []string{"Extra browser manual"}
		values["line_1_category"] = []string{"SUPPLIES|Supplies"}
		values["line_1_quantity"] = []string{"1"}
		values["line_1_unit"] = []string{"book"}
		values["line_1_unit_price"] = []string{"40.00"}
		values["line_1_discount"] = []string{"0.00"}
		values["line_1_vat_treatment"] = []string{"none"}
		values["line_1_vat_rate"] = []string{"0"}
	} else {
		values.Set("line_0_quantity", "0.5")
	}
	return values
}

func assertWebAdjustmentImpact(t *testing.T, page string, documentType string) {
	t.Helper()
	difference, revised, signed, signedNet := "267.50", "892.50", "-267.50", "-260.00"
	if documentType == "debit_note" {
		difference, revised, signed, signedNet = "173.75", "1333.75", "173.75", "168.80"
	}
	for _, expected := range []string{
		`id="adjustment-original-gross">1160.00`, `id="adjustment-revised-gross">` + revised,
		`id="adjustment-difference-gross">` + difference, `id="adjustment-signed-gross"><strong>` + signed + `</strong>`,
		`id="adjustment-signed-net">` + signedNet,
	} {
		if !strings.Contains(page, expected) {
			t.Fatalf("adjustment impact missing %q: %s", expected, page)
		}
	}
}

func assertWebSourceVoidBlocked(t *testing.T, handler http.Handler, owner *http.Cookie, source map[string]any, key string) {
	t.Helper()
	path := "/sales/" + source["id"].(string) + "/void"
	page := webRequest(t, handler, http.MethodGet, path, owner, nil)
	if page.Code != http.StatusOK {
		t.Fatalf("source void form = %d %s", page.Code, page.Body.String())
	}
	version := strconv.Itoa(int(source["version"].(float64)))
	response := webRequest(t, handler, http.MethodPost, path, owner, url.Values{
		"csrf": {extractCSRF(t, page.Body.String())}, "version": {version}, "idempotency_key": {key}, "reason": {"Attempt source void before adjustment"},
	})
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "current status is issued at version "+version) {
		t.Fatalf("source void blocking = %d %s", response.Code, response.Body.String())
	}
}

func TestWebSalesAdjustmentWorkflowsAcrossSourceTypes(t *testing.T) {
	for _, test := range []struct {
		name, documentType, sourceType, collection, number string
	}{
		{name: "credit invoice", documentType: "credit_note", sourceType: "invoice", collection: "/credit-notes", number: "CN-WEB-INVOICE"},
		{name: "credit tax invoice", documentType: "credit_note", sourceType: "tax_invoice", collection: "/credit-notes", number: "CN-WEB-TAX"},
		{name: "debit invoice", documentType: "debit_note", sourceType: "invoice", collection: "/debit-notes", number: "DN-WEB-INVOICE"},
		{name: "debit tax invoice", documentType: "debit_note", sourceType: "tax_invoice", collection: "/debit-notes", number: "DN-WEB-TAX"},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := testServer(t)
			source := adjustmentSourceFixture(t, handler, test.sourceType)
			sourceID := source["id"].(string)
			var balanceBefore, historyBefore map[string]any
			if test.documentType == "credit_note" && test.sourceType == "invoice" {
				fiscalPaymentFixture(t, handler, sourceID, "adjustment-web-payment", "100.00")
				response, body := apiRequest(t, handler, http.MethodGet, "/api/v1/invoices/"+sourceID+"/balance", "preparer-token", "", "")
				if response.Code != http.StatusOK {
					t.Fatalf("balance fixture = %d %s", response.Code, response.Body.String())
				}
				balanceBefore = body
				response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/invoices/"+sourceID+"/payments", "preparer-token", "", "")
				if response.Code != http.StatusOK {
					t.Fatalf("history fixture = %d %s", response.Code, response.Body.String())
				}
				historyBefore = body
			}
			owner := loginWeb(t, handler, "demo-owner")
			sourceDetail := webRequest(t, handler, http.MethodGet, "/sales/"+sourceID, owner, nil)
			assertBodyContains(t, sourceDetail, `id="new-credit-note-link"`, `id="new-debit-note-link"`)

			form := webRequest(t, handler, http.MethodGet, test.collection+"/new?source_id="+sourceID, owner, nil)
			if form.Code != http.StatusOK {
				t.Fatalf("adjustment form = %d %s", form.Code, form.Body.String())
			}
			assertBodyContains(t, form, `id="adjustment-editor"`, `id="adjustment-source-lines"`, source["number"].(string), `data-source-line-number="1"`)
			values := adjustmentWebValues(t, form.Body.String(), sourceID, test.documentType, "adjustment-web-create-"+test.name)
			preview := webRequest(t, handler, http.MethodPost, test.collection+"/preview", owner, values)
			if preview.Code != http.StatusOK {
				t.Fatalf("adjustment preview = %d %s", preview.Code, preview.Body.String())
			}
			assertWebAdjustmentImpact(t, preview.Body.String(), test.documentType)

			created := webRequest(t, handler, http.MethodPost, test.collection, owner, values)
			if created.Code != http.StatusSeeOther || !strings.HasPrefix(created.Header().Get("Location"), "/sales/") {
				t.Fatalf("browser adjustment create = %d %s", created.Code, created.Body.String())
			}
			adjustmentPath := created.Header().Get("Location")
			adjustmentID := strings.TrimPrefix(adjustmentPath, "/sales/")
			detail := webRequest(t, handler, http.MethodGet, adjustmentPath, owner, nil)
			assertBodyContains(t, detail, `id="adjustment-source-snapshot"`, `id="adjustment-line-review"`, `data-related-sales-id="`+sourceID+`"`,
				"Browser source correction", "sales.create_adjustment", "source snapshots, balances, allocations, and settlement history")
			assertWebAdjustmentImpact(t, detail.Body.String(), test.documentType)
			if test.documentType == "debit_note" {
				assertBodyContains(t, detail, "New debit line", "Extra browser manual", `data-source-line-number="0"`)
			}
			response, body := apiRequest(t, handler, http.MethodGet, "/api/v1/sales/"+adjustmentID, "preparer-token", "", "")
			if response.Code != http.StatusOK {
				t.Fatalf("browser-created adjustment API get = %d %s", response.Code, response.Body.String())
			}
			assertAdjustmentSchema(t, salesFrom(t, body), source, test.documentType)

			list := webRequest(t, handler, http.MethodGet, "/sales?type="+test.documentType+"&status=draft", owner, nil)
			assertBodyContains(t, list, "1 matching sales documents", `data-sales-id="`+adjustmentID+`"`, "Signed adjustment impact THB")

			issuePage := webRequest(t, handler, http.MethodGet, adjustmentPath+"/issue", owner, nil)
			assertBodyContains(t, issuePage, "Signed issued-sales impact", "recognizes the signed issued-sales impact", "does not edit the source or root invoice")
			signed := "-267.50"
			if test.documentType == "debit_note" {
				signed = "173.75"
			}
			assertBodyContains(t, issuePage, `id="sales-issue-total">`+signed+` THB`)
			issued := webRequest(t, handler, http.MethodPost, adjustmentPath+"/issue", owner, url.Values{
				"csrf": {extractCSRF(t, issuePage.Body.String())}, "version": {"1"}, "idempotency_key": {"adjustment-web-issue-" + test.name}, "number": {test.number},
			})
			if issued.Code != http.StatusSeeOther {
				t.Fatalf("browser adjustment issue = %d %s", issued.Code, issued.Body.String())
			}
			if invalid := webRequest(t, handler, http.MethodGet, adjustmentPath+"/issue", owner, nil); invalid.Code != http.StatusConflict {
				t.Fatalf("issued adjustment issue transition = %d %s", invalid.Code, invalid.Body.String())
			}
			assertWebSourceVoidBlocked(t, handler, owner, source, "adjustment-web-source-void-"+test.name)
			if test.sourceType == "tax_invoice" {
				response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/sales/"+source["source_invoice_id"].(string), "preparer-token", "", "")
				if response.Code != http.StatusOK {
					t.Fatalf("root invoice get = %d %s", response.Code, response.Body.String())
				}
				assertWebSourceVoidBlocked(t, handler, owner, salesFrom(t, body), "adjustment-web-root-void-"+test.name)
			}

			voidPage := webRequest(t, handler, http.MethodGet, adjustmentPath+"/void", owner, nil)
			assertBodyContains(t, voidPage, `id="sales-void-total">`+signed+` THB`, "removes this adjustment from issued-sales recognition")
			voided := webRequest(t, handler, http.MethodPost, adjustmentPath+"/void", owner, url.Values{
				"csrf": {extractCSRF(t, voidPage.Body.String())}, "version": {"2"}, "idempotency_key": {"adjustment-web-void-" + test.name}, "reason": {"Browser adjustment reversal"},
			})
			if voided.Code != http.StatusSeeOther {
				t.Fatalf("browser adjustment void = %d %s", voided.Code, voided.Body.String())
			}
			if invalid := webRequest(t, handler, http.MethodGet, adjustmentPath+"/void", owner, nil); invalid.Code != http.StatusConflict {
				t.Fatalf("void adjustment void transition = %d %s", invalid.Code, invalid.Body.String())
			}
			detail = webRequest(t, handler, http.MethodGet, adjustmentPath, owner, nil)
			assertBodyContains(t, detail, test.number, "Browser adjustment reversal", "sales.create_adjustment", "sales.issue", "sales.void")
			response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/sales/"+adjustmentID+"/audit", "preparer-token", "", "")
			if response.Code != http.StatusOK || len(body["audit_events"].([]any)) != 3 {
				t.Fatalf("browser adjustment audit = %d %s", response.Code, response.Body.String())
			}
			response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/sales/"+sourceID, "preparer-token", "", "")
			currentSource := salesFrom(t, body)
			for _, field := range []string{"version", "status", "number", "customer", "lines", "totals"} {
				if !reflect.DeepEqual(currentSource[field], source[field]) {
					t.Fatalf("source %s changed: before=%+v after=%+v", field, source[field], currentSource[field])
				}
			}
			if balanceBefore != nil {
				response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/invoices/"+sourceID+"/balance", "preparer-token", "", "")
				if response.Code != http.StatusOK || !reflect.DeepEqual(body, balanceBefore) {
					t.Fatalf("adjustment changed invoice balance: before=%+v after=%+v", balanceBefore, body)
				}
				response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/invoices/"+sourceID+"/payments", "preparer-token", "", "")
				if response.Code != http.StatusOK || !reflect.DeepEqual(body, historyBefore) {
					t.Fatalf("adjustment changed settlement history: before=%+v after=%+v", historyBefore, body)
				}
			}
		})
	}
}

func TestWebSalesAdjustmentPermissionsValidationAndReplay(t *testing.T) {
	handler := testServer(t)
	source := adjustmentSourceFixture(t, handler, "invoice")
	sourceID := source["id"].(string)
	owner := loginWeb(t, handler, "demo-owner")
	form := webRequest(t, handler, http.MethodGet, "/credit-notes/new?source_id="+sourceID, owner, nil)
	values := adjustmentWebValues(t, form.Body.String(), sourceID, "credit_note", "adjustment-web-replay")
	created := webRequest(t, handler, http.MethodPost, "/credit-notes", owner, values)
	replayed := webRequest(t, handler, http.MethodPost, "/credit-notes", owner, values)
	if created.Code != http.StatusSeeOther || replayed.Code != http.StatusSeeOther || created.Header().Get("Location") != replayed.Header().Get("Location") {
		t.Fatalf("browser adjustment replay = create %d replay %d locations %q %q", created.Code, replayed.Code, created.Header().Get("Location"), replayed.Header().Get("Location"))
	}
	adjustmentPath := created.Header().Get("Location")
	response, body := apiRequest(t, handler, http.MethodGet, "/api/v1/sales/"+strings.TrimPrefix(adjustmentPath, "/sales/")+"/audit", "preparer-token", "", "")
	if response.Code != http.StatusOK || len(body["audit_events"].([]any)) != 1 {
		t.Fatalf("browser replay created extra audit = %d %s", response.Code, response.Body.String())
	}
	values.Set("reference", "CONFLICTING-ADJUSTMENT")
	conflict := webRequest(t, handler, http.MethodPost, "/credit-notes", owner, values)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("browser adjustment replay conflict = %d %s", conflict.Code, conflict.Body.String())
	}
	assertBodyContains(t, conflict, "CONFLICTING-ADJUSTMENT", "new idempotency key")
	if key := purchaseEditorFormValue(t, conflict.Body.String(), "idempotency_key"); key == "" || key == "adjustment-web-replay" {
		t.Fatalf("adjustment conflict retained key %q", key)
	}

	approver := loginWeb(t, handler, "demo-approver")
	if response := webRequest(t, handler, http.MethodGet, "/credit-notes/new?source_id="+sourceID, approver, nil); response.Code != http.StatusForbidden {
		t.Fatalf("approver adjustment form = %d", response.Code)
	}
	approverSales := webRequest(t, handler, http.MethodGet, "/sales", approver, nil)
	approverValues := adjustmentWebValues(t, approverSales.Body.String(), sourceID, "credit_note", "adjustment-web-approver-create")
	if response := webRequest(t, handler, http.MethodPost, "/credit-notes", approver, approverValues); response.Code != http.StatusForbidden {
		t.Fatalf("approver adjustment create = %d", response.Code)
	}
	preparer := loginWeb(t, handler, "demo-preparer")
	if response := webRequest(t, handler, http.MethodGet, adjustmentPath+"/void", preparer, nil); response.Code != http.StatusForbidden {
		t.Fatalf("preparer adjustment void = %d", response.Code)
	}
	if response := webRequest(t, handler, http.MethodGet, adjustmentPath+"/issue", approver, nil); response.Code != http.StatusForbidden {
		t.Fatalf("approver adjustment issue = %d", response.Code)
	}
	viewer := loginWeb(t, handler, "demo-unknown")
	if response := webRequest(t, handler, http.MethodGet, "/debit-notes/new", viewer, nil); response.Code != http.StatusForbidden {
		t.Fatalf("viewer adjustment form = %d", response.Code)
	}
	withoutCSRF := adjustmentWebValues(t, form.Body.String(), sourceID, "credit_note", "adjustment-web-no-csrf")
	withoutCSRF.Del("csrf")
	if response := webRequest(t, handler, http.MethodPost, "/credit-notes", owner, withoutCSRF); response.Code != http.StatusForbidden {
		t.Fatalf("adjustment create without CSRF = %d", response.Code)
	}
	if response := webRequest(t, handler, http.MethodGet, adjustmentPath+"/edit", owner, nil); response.Code != http.StatusConflict {
		t.Fatalf("ordinary adjustment editor = %d %s", response.Code, response.Body.String())
	}

	draftSource := createSalesActionFixture(t, handler, "adjustment-web-draft-source", "invoice")
	invalidSource := adjustmentWebValues(t, form.Body.String(), draftSource["id"].(string), "credit_note", "adjustment-web-invalid-draft-source")
	invalid := webRequest(t, handler, http.MethodPost, "/credit-notes", owner, invalidSource)
	if invalid.Code != http.StatusBadRequest || !strings.Contains(invalid.Body.String(), "source must be a same-company issued invoice or tax invoice") {
		t.Fatalf("draft source browser create = %d %s", invalid.Code, invalid.Body.String())
	}
	addedCredit := adjustmentWebValues(t, form.Body.String(), sourceID, "credit_note", "adjustment-web-added-credit")
	addedCredit.Set("line_0_source_line_number", "0")
	invalid = webRequest(t, handler, http.MethodPost, "/credit-notes", owner, addedCredit)
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("added credit browser line = %d %s", invalid.Code, invalid.Body.String())
	}
	assertBodyContains(t, invalid, "credit note lines must adjust an existing source line", `id="error-line_0_source_line_number"`)
}

func TestWebSalesAdjustmentSourceLoader(t *testing.T) {
	handler := testServer(t)
	source := adjustmentSourceFixture(t, handler, "invoice")
	owner := loginWeb(t, handler, "demo-owner")
	page := webRequest(t, handler, http.MethodGet, "/debit-notes/new", owner, nil)
	assertBodyContains(t, page, `id="load-adjustment-source"`, `id="source_document_id"`)
	loaded := webRequest(t, handler, http.MethodPost, "/debit-notes/source", owner, url.Values{
		"csrf": {extractCSRF(t, page.Body.String())}, "idempotency_key": {"adjustment-web-load-source"}, "source_document_id": {source["id"].(string)},
	})
	if loaded.Code != http.StatusOK {
		t.Fatalf("load browser adjustment source = %d %s", loaded.Code, loaded.Body.String())
	}
	assertBodyContains(t, loaded, source["number"].(string), `id="adjustment-source-lines"`, `name="line_0_source_line_number"`, `id="save-adjustment"`)
	for _, expected := range []string{fmt.Sprintf("Source line %d", 1), "New line (not on source)"} {
		if !strings.Contains(loaded.Body.String(), expected) {
			t.Fatalf("source options missing %q: %s", expected, loaded.Body.String())
		}
	}
}
