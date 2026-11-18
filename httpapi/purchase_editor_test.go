package httpapi_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestWebPurchaseEditorCreatePreviewLineChangesUpdateAndReplay(t *testing.T) {
	handler := testServer(t)
	cookie := loginWeb(t, handler, "demo-preparer")
	list := webRequest(t, handler, http.MethodGet, "/purchases", cookie, nil)
	assertBodyContains(t, list, `id="new-purchase" href="/purchases/new">New Purchase</a>`)

	page := webRequest(t, handler, http.MethodGet, "/purchases/new", cookie, nil)
	if page.Code != http.StatusOK || page.Header().Get("Cache-Control") != "no-store, max-age=0" {
		t.Fatalf("new purchase = %d, cache = %q", page.Code, page.Header().Get("Cache-Control"))
	}
	assertBodyContains(t, page, `id="purchase-editor"`, "Draft purchase commitment", "Internal notes (never PDF-visible)",
		`id="supplier_name" name="supplier_name" value=""`, `id="document_date" name="document_date" type="date" value=""`,
		`id="line_0_unit_price" name="line_0_unit_price" inputmode="decimal" value=""`, "HTML totals preview only")
	form := validPurchaseEditorForm(extractCSRF(t, page.Body.String()))
	form.Set("company_id", "company-other")
	form.Set("role", "owner")

	added := webRequest(t, handler, http.MethodPost, "/purchases/lines/add", cookie, form)
	if added.Code != http.StatusOK {
		t.Fatalf("native add line = %d %s", added.Code, added.Body.String())
	}
	assertBodyContains(t, added, `class="nav"`, `id="line_2_description"`, `data-line-number="3"`,
		`name="idempotency_key" value="web-purchase-create"`, `name="reference" value="PO-REF-042"`,
		`name="line_0_description" value="เวิร์กช็อปวางแผน"`, `name="line_1_description" value="คู่มือพิมพ์"`)

	removed := webRequest(t, handler, http.MethodPost, "/purchases/lines/remove?index=1", cookie, form)
	if removed.Code != http.StatusOK {
		t.Fatalf("native remove line = %d %s", removed.Code, removed.Body.String())
	}
	assertBodyContains(t, removed, `class="nav"`, `data-line-number="1"`, `name="line_0_description" value="เวิร์กช็อปวางแผน"`,
		`name="reference" value="PO-REF-042"`, `name="internal_notes"`, `name="idempotency_key" value="web-purchase-create"`)
	if strings.Contains(removed.Body.String(), `id="line_1_description"`) {
		t.Fatal("native remove retained the removed line")
	}

	preview := webRequest(t, handler, http.MethodPost, "/purchases/preview", cookie, form)
	if preview.Code != http.StatusOK {
		t.Fatalf("native preview = %d %s", preview.Code, preview.Body.String())
	}
	assertPurchasePreviewTotals(t, preview, "1100.00", "10.00", "1090.00", "70.00", "1160.00", "32.70", "1127.30")
	assertBodyContains(t, preview, `class="nav"`, `name="reference" value="PO-REF-042"`, `name="buyer" value="ฝ่ายจัดซื้อ"`,
		`name="idempotency_key" value="web-purchase-create"`, `name="line_1_discount" inputmode="decimal" value="10.00"`)
	_, beforeSave := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders", "preparer-token", "", "")
	if beforeSave["total"] != float64(0) {
		t.Fatalf("preview or line changes saved a purchase: %+v", beforeSave)
	}

	boostedPreview := purchaseHTMXRequest(t, handler, "/purchases/preview", cookie, form, "purchase-editor")
	assertBodyContains(t, boostedPreview, `id="purchase-editor"`, `id="purchase-preview-gross">1160.00`,
		`name="idempotency_key" value="web-purchase-create"`)
	if strings.Contains(boostedPreview.Body.String(), `class="nav"`) {
		t.Fatal("targeted htmx preview returned the whole layout")
	}
	boostedAdd := purchaseHTMXRequest(t, handler, "/purchases/lines/add", cookie, form, "purchase-lines")
	assertBodyContains(t, boostedAdd, `id="purchase-lines"`, `id="line_2_description"`, `name="line_0_description" value="เวิร์กช็อปวางแผน"`)
	if strings.Contains(boostedAdd.Body.String(), `class="nav"`) || strings.Contains(boostedAdd.Body.String(), `id="purchase-editor"`) {
		t.Fatal("targeted htmx add returned more than the line fragment")
	}

	created := webRequest(t, handler, http.MethodPost, "/purchases", cookie, form)
	if created.Code != http.StatusSeeOther || created.Header().Get("Location") != "/purchases/exp-test-001" {
		t.Fatalf("create = %d %s", created.Code, created.Body.String())
	}
	replayed := webRequest(t, handler, http.MethodPost, "/purchases", cookie, form)
	if replayed.Code != http.StatusSeeOther || replayed.Header().Get("Location") != created.Header().Get("Location") {
		t.Fatalf("create replay = %d %q", replayed.Code, replayed.Header().Get("Location"))
	}
	_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders", "preparer-token", "", "")
	if body["total"] != float64(1) {
		t.Fatalf("idempotent browser create made duplicates: %+v", body)
	}
	_, body = apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/exp-test-001", "preparer-token", "", "")
	record := purchaseFrom(t, body)
	if record["company_id"] != "company-test" || record["status"] != "draft" || record["internal_notes"] != "Internal only / ภายใน" {
		t.Fatalf("browser actor/company or notes mismatch: %+v", record)
	}

	detail := webRequest(t, handler, http.MethodGet, "/purchases/exp-test-001", cookie, nil)
	assertBodyContains(t, detail, `id="edit-purchase" href="/purchases/exp-test-001/edit">Edit draft</a>`, "1160.00", "status-draft")
	editor := webRequest(t, handler, http.MethodGet, "/purchases/exp-test-001/edit", cookie, nil)
	assertBodyContains(t, editor, `name="version" value="1"`, `name="reference" value="PO-REF-042"`,
		`name="warehouse" value="Bangkok"`, `name="credit_days" inputmode="numeric" value="6"`,
		`value="SERVICES|Services" selected`, `value="SUPPLIES|Supplies" selected`, `name="line_1_vat_rate" inputmode="decimal" value="0.00"`)

	form.Set("version", "1")
	form.Set("idempotency_key", "web-purchase-update")
	form.Set("reference", "PO-REF-UPDATED")
	form.Set("line_0_quantity", "1.5")
	updated := webRequest(t, handler, http.MethodPost, "/purchases/exp-test-001/edit", cookie, form)
	if updated.Code != http.StatusSeeOther || updated.Header().Get("Location") != "/purchases/exp-test-001" {
		t.Fatalf("update = %d %s", updated.Code, updated.Body.String())
	}
	updateReplay := webRequest(t, handler, http.MethodPost, "/purchases/exp-test-001/edit", cookie, form)
	if updateReplay.Code != http.StatusSeeOther || updateReplay.Header().Get("Location") != updated.Header().Get("Location") {
		t.Fatalf("update replay = %d %q", updateReplay.Code, updateReplay.Header().Get("Location"))
	}
	_, body = apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/exp-test-001", "preparer-token", "", "")
	record = purchaseFrom(t, body)
	totals := record["totals"].(map[string]any)
	if record["version"] != float64(2) || record["reference"] != "PO-REF-UPDATED" || totals["gross"] != "892.50" ||
		totals["withholding"] != "25.20" || totals["net"] != "867.30" {
		t.Fatalf("updated browser purchase = %+v", record)
	}
}

func TestWebPurchaseEditorPartialThaiEnglishDraft(t *testing.T) {
	handler := testServer(t)
	cookie := loginWeb(t, handler, "demo-preparer")
	page := webRequest(t, handler, http.MethodGet, "/purchases/new", cookie, nil)
	form := url.Values{
		"csrf": {extractCSRF(t, page.Body.String())}, "idempotency_key": {"web-partial-purchase"},
		"supplier_name": {"บริษัท ตัวอย่าง จำกัด / Fictional Supplier"}, "reference": {"PARTIAL-001"},
		"remarks": {"Draft only"}, "internal_notes": {"รอข้อมูล / Waiting for details"},
		"line_0_present": {"1"}, "line_0_description": {"ค่าบริการรายเดือน / Monthly service"},
	}
	created := webRequest(t, handler, http.MethodPost, "/purchases", cookie, form)
	if created.Code != http.StatusSeeOther {
		t.Fatalf("partial create = %d %s", created.Code, created.Body.String())
	}
	_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/exp-test-001", "preparer-token", "", "")
	record := purchaseFrom(t, body)
	line := record["lines"].([]any)[0].(map[string]any)
	if record["buyer"] != "" || record["document_date"] != "" || record["due_date"] != "" || record["status"] != "draft" ||
		line["description"] != "ค่าบริการรายเดือน / Monthly service" || line["unit_price"] != "" || line["vat_rate"] != "" ||
		record["totals"].(map[string]any)["gross"] != "0.00" {
		t.Fatalf("partial draft round trip = %+v", record)
	}
}

func TestWebPurchaseEditorValidationPreservesValuesKeysAndSafeFieldErrors(t *testing.T) {
	for _, test := range []struct {
		name, field, value, errorID string
	}{
		{"ambiguous document date", "document_date", "14/11/2026", "error-document_date"},
		{"fractional credit days", "credit_days", "6.5", "error-credit_days"},
		{"inconsistent due date", "due_date", "2026-11-13", "error-due_date"},
		{"excess unit price precision", "line_0_unit_price", "10.005", "error-line_0_unit_price"},
		{"negative quantity", "line_0_quantity", "-1", "error-line_0_quantity"},
		{"invalid VAT treatment", "line_0_vat_treatment", "invalid", "error-line_0_vat_treatment"},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := testServer(t)
			cookie := loginWeb(t, handler, "demo-preparer")
			page := webRequest(t, handler, http.MethodGet, "/purchases/new", cookie, nil)
			form := validPurchaseEditorForm(extractCSRF(t, page.Body.String()))
			form.Set("idempotency_key", "web-invalid-"+test.field)
			form.Set(test.field, test.value)
			response := webRequest(t, handler, http.MethodPost, "/purchases", cookie, form)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("invalid create = %d %s", response.Code, response.Body.String())
			}
			assertInlineError(t, response.Body.String(), test.errorID)
			assertBodyContains(t, response, `name="idempotency_key" value="web-invalid-`+test.field+`"`, `name="reference" value="PO-REF-042"`)
			if test.field == "line_0_vat_treatment" {
				assertBodyContains(t, response, `value="invalid" selected`)
			} else {
				assertBodyContains(t, response, `value="`+test.value+`"`)
			}
			_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders", "preparer-token", "", "")
			if body["total"] != float64(0) {
				t.Fatalf("invalid purchase was persisted: %+v", body)
			}
		})
	}
}

func TestWebPurchaseEditorStaleUpdateShowsCurrentVersionWithoutOverwriting(t *testing.T) {
	handler := testServer(t)
	cookie := loginWeb(t, handler, "demo-preparer")
	page := webRequest(t, handler, http.MethodGet, "/purchases/new", cookie, nil)
	form := validPurchaseEditorForm(extractCSRF(t, page.Body.String()))
	created := webRequest(t, handler, http.MethodPost, "/purchases", cookie, form)
	if created.Code != http.StatusSeeOther {
		t.Fatal(created.Body.String())
	}
	currentInput := strings.Replace(purchaseUpdateInput(purchaseInput, 1), `"reference":"PO-REF-042"`, `"reference":"CURRENT-REFERENCE"`, 1)
	response, _ := apiRequest(t, handler, http.MethodPatch, "/api/v1/purchase-orders/exp-test-001", "preparer-token", "current-concurrent-update", currentInput)
	if response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}

	form.Set("version", "1")
	form.Set("idempotency_key", "stale-browser-update")
	form.Set("reference", "STALE-REFERENCE")
	stale := webRequest(t, handler, http.MethodPost, "/purchases/exp-test-001/edit", cookie, form)
	if stale.Code != http.StatusConflict {
		t.Fatalf("stale update = %d %s", stale.Code, stale.Body.String())
	}
	assertBodyContains(t, stale, "current draft version 2", `name="version" value="2"`, `name="reference" value="CURRENT-REFERENCE"`,
		`name="idempotency_key" value="stale-browser-update"`)
	if strings.Contains(stale.Body.String(), `value="STALE-REFERENCE"`) {
		t.Fatal("stale values replaced the current draft in the recovery editor")
	}
	_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/exp-test-001", "preparer-token", "", "")
	record := purchaseFrom(t, body)
	if record["version"] != float64(2) || record["reference"] != "CURRENT-REFERENCE" {
		t.Fatalf("stale browser update overwrote current state: %+v", record)
	}

	form.Set("version", "2")
	form.Set("idempotency_key", "reviewed-current-update")
	form.Set("reference", "REVIEWED-REFERENCE")
	updated := webRequest(t, handler, http.MethodPost, "/purchases/exp-test-001/edit", cookie, form)
	if updated.Code != http.StatusSeeOther {
		t.Fatalf("reviewed current update = %d %s", updated.Code, updated.Body.String())
	}
}

func TestWebPurchaseEditorPermissionsCompanyIsolationCSRFAndControls(t *testing.T) {
	handler := testServer(t)
	created := createPurchaseForWeb(t, handler, purchaseInput, "permission-purchase")
	id := created["id"].(string)
	approver := loginWeb(t, handler, "demo-approver")
	approverList := webRequest(t, handler, http.MethodGet, "/purchases", approver, nil)
	if strings.Contains(approverList.Body.String(), `id="new-purchase"`) {
		t.Fatal("approver saw New Purchase")
	}
	if response := webRequest(t, handler, http.MethodGet, "/purchases/new", approver, nil); response.Code != http.StatusForbidden {
		t.Fatalf("approver new = %d", response.Code)
	}
	approverForm := validPurchaseEditorForm(extractCSRF(t, approverList.Body.String()))
	if response := webRequest(t, handler, http.MethodPost, "/purchases", approver, approverForm); response.Code != http.StatusForbidden {
		t.Fatalf("approver create = %d", response.Code)
	}
	if response := webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/edit", approver, nil); response.Code != http.StatusForbidden {
		t.Fatalf("approver edit = %d", response.Code)
	}
	if response := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/edit", approver, approverForm); response.Code != http.StatusForbidden {
		t.Fatalf("approver update = %d", response.Code)
	}
	approverPreview := webRequest(t, handler, http.MethodPost, "/purchases/preview", approver, approverForm)
	if approverPreview.Code != http.StatusOK {
		t.Fatalf("member preview = %d %s", approverPreview.Code, approverPreview.Body.String())
	}
	assertBodyContains(t, approverPreview, `id="purchase-preview-gross">1160.00`)
	if strings.Contains(approverPreview.Body.String(), `id="save-purchase"`) {
		t.Fatal("approver preview exposed a save control")
	}
	detail := webRequest(t, handler, http.MethodGet, "/purchases/"+id, approver, nil)
	if strings.Contains(detail.Body.String(), `id="edit-purchase"`) {
		t.Fatal("approver saw draft Edit")
	}

	other := loginWeb(t, handler, "other-token")
	otherList := webRequest(t, handler, http.MethodGet, "/purchases", other, nil)
	otherForm := validPurchaseEditorForm(extractCSRF(t, otherList.Body.String()))
	otherForm.Set("version", "1")
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		response := webRequest(t, handler, method, "/purchases/"+id+"/edit", other, otherForm)
		if response.Code != http.StatusNotFound {
			t.Fatalf("other-company %s edit = %d %s", method, response.Code, response.Body.String())
		}
		if strings.Contains(response.Body.String(), "บริษัท จำลอง จำกัด") {
			t.Fatal("other-company edit leaked supplier data")
		}
	}

	preparer := loginWeb(t, handler, "demo-preparer")
	withoutCSRF := validPurchaseEditorForm("")
	withoutCSRF.Del("csrf")
	if response := webRequest(t, handler, http.MethodPost, "/purchases", preparer, withoutCSRF); response.Code != http.StatusForbidden {
		t.Fatalf("CSRF-free create = %d", response.Code)
	}
	response, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/issue", "preparer-token", "permission-issue", `{"expected_version":1,"number":"PO-EDIT-001"}`)
	if response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}
	issuedDetail := webRequest(t, handler, http.MethodGet, "/purchases/"+id, preparer, nil)
	if strings.Contains(issuedDetail.Body.String(), `id="edit-purchase"`) {
		t.Fatal("issued purchase exposed Edit draft")
	}
	if response := webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/edit", preparer, nil); response.Code != http.StatusConflict {
		t.Fatalf("issued edit = %d", response.Code)
	}
}

func validPurchaseEditorForm(csrf string) url.Values {
	return url.Values{
		"csrf": {csrf}, "idempotency_key": {"web-purchase-create"},
		"supplier_id": {"sup-001"}, "supplier_name": {"บริษัท จำลอง จำกัด"}, "supplier_tax_id": {"0105559999999"},
		"supplier_branch": {"สำนักงานใหญ่"}, "supplier_address": {"1 Fictional Road, Bangkok"},
		"buyer": {"ฝ่ายจัดซื้อ"}, "document_date": {"2026-11-14"}, "due_date": {"2026-11-20"}, "credit_days": {"6"},
		"project": {"Office"}, "reference": {"PO-REF-042"}, "remarks": {"Fictional purchase"}, "internal_notes": {"Internal only / ภายใน"},
		"warehouse": {"Bangkok"}, "withholding_rate": {"3"},
		"line_0_present": {"1"}, "line_0_description": {"เวิร์กช็อปวางแผน"}, "line_0_category": {"SERVICES|Services"},
		"line_0_quantity": {"2"}, "line_0_unit": {"day"}, "line_0_unit_price": {"500.00"}, "line_0_discount": {"0.00"},
		"line_0_vat_treatment": {"excluded"}, "line_0_vat_rate": {"7"},
		"line_1_present": {"1"}, "line_1_description": {"คู่มือพิมพ์"}, "line_1_category": {"SUPPLIES|Supplies"},
		"line_1_quantity": {"1"}, "line_1_unit": {"book"}, "line_1_unit_price": {"100.00"}, "line_1_discount": {"10.00"},
		"line_1_vat_treatment": {"none"}, "line_1_vat_rate": {"0"},
	}
}

func assertPurchasePreviewTotals(t *testing.T, response *httptest.ResponseRecorder, subtotal, discount, base, vat, gross, withholding, net string) {
	t.Helper()
	assertBodyContains(t, response,
		`id="purchase-preview-subtotal">`+subtotal, `id="purchase-preview-discount">−`+discount,
		`id="purchase-preview-taxable-base">`+base, `id="purchase-preview-vat">`+vat,
		`id="purchase-preview-gross">`+gross, `id="purchase-preview-withholding">−`+withholding, `id="purchase-preview-net">`+net)
}

func purchaseHTMXRequest(t *testing.T, handler http.Handler, path string, cookie *http.Cookie, form url.Values, target string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	request.AddCookie(cookie)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("HX-Request", "true")
	request.Header.Set("HX-Target", target)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("htmx %s = %d %s", path, response.Code, response.Body.String())
	}
	return response
}

func TestWebPurchaseEditorChangedIdempotencyReplayConflictsWithoutSaving(t *testing.T) {
	handler := testServer(t)
	cookie := loginWeb(t, handler, "demo-preparer")
	page := webRequest(t, handler, http.MethodGet, "/purchases/new", cookie, nil)
	form := validPurchaseEditorForm(extractCSRF(t, page.Body.String()))
	created := webRequest(t, handler, http.MethodPost, "/purchases", cookie, form)
	if created.Code != http.StatusSeeOther {
		t.Fatal(created.Body.String())
	}
	form.Set("reference", "CHANGED-REPLAY")
	conflict := webRequest(t, handler, http.MethodPost, "/purchases", cookie, form)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("changed create replay = %d %s", conflict.Code, conflict.Body.String())
	}
	assertBodyContains(t, conflict, `name="reference" value="CHANGED-REPLAY"`, `name="idempotency_key" value="web-purchase-create"`)
	_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders", "preparer-token", "", "")
	if body["total"] != float64(1) {
		t.Fatalf("changed replay created another purchase: %+v", body)
	}
}

func TestWebPurchaseEditorRejectsMalformedExpectedVersion(t *testing.T) {
	handler := testServer(t)
	created := createPurchaseForWeb(t, handler, purchaseInput, "version-fixture")
	cookie := loginWeb(t, handler, "demo-preparer")
	page := webRequest(t, handler, http.MethodGet, "/purchases/new", cookie, nil)
	form := validPurchaseEditorForm(extractCSRF(t, page.Body.String()))
	form.Set("version", "not-a-version")
	response := webRequest(t, handler, http.MethodPost, fmt.Sprintf("/purchases/%s/edit", created["id"]), cookie, form)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("malformed version = %d %s", response.Code, response.Body.String())
	}
	assertBodyContains(t, response, "a positive expected version is required", `name="reference" value="PO-REF-042"`)
}
