package httpapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"agentaccount/party"
)

func TestWebPurchaseReceivingPartialSelectedStableLinesReplayAndNoFinancialEffects(t *testing.T) {
	handler, purchases := testServerWithPurchases(t)
	input := strings.NewReplacer(`"number":1`, `"number":10`, `"number":2`, `"number":20`).Replace(purchaseInput)
	id, cookie := createIssuedPurchaseForReceiving(t, handler, input, "web-receive-stable")
	form := purchaseReceivingFormForPage(t, webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/receive", cookie, nil))
	page := webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/receive", cookie, nil)
	assertBodyContains(t, page,
		`id="receive-quantity-10" name="quantity_10"`, `id="receive-quantity-20" name="quantity_20"`,
		`data-line-number="10"`, `data-line-number="20"`, "เวิร์กช็อปวางแผน", "คู่มือพิมพ์",
		`data-previously-received="10">0`, `data-previously-received="20">0`, `data-remaining="10">2`, `data-remaining="20">1`)
	form.Set("receipt_date", "2026-11-15")
	form.Set("warehouse", "  Bangkok A  ")
	form.Set("note", "First selected row")
	form.Set("quantity_20", "0.25")
	created := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/receive", cookie, form)
	if created.Code != http.StatusSeeOther || created.Header().Get("Location") != "/purchases/"+id {
		t.Fatalf("first receipt = %d %q: %s", created.Code, created.Header().Get("Location"), created.Body.String())
	}
	replayed := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/receive", cookie, form)
	if replayed.Code != http.StatusSeeOther || replayed.Header().Get("Location") != created.Header().Get("Location") {
		t.Fatalf("receipt replay = %d %q: %s", replayed.Code, replayed.Header().Get("Location"), replayed.Body.String())
	}

	secondPage := webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/receive", cookie, nil)
	assertBodyContains(t, secondPage, `name="version" value="3"`, `data-previously-received="20">0.25`, `data-remaining="20">0.75`, `data-remaining="10">2`)
	second := purchaseReceivingFormForPage(t, secondPage)
	second.Set("receipt_date", "2026-11-16")
	second.Set("note", "Second selected rows")
	second.Set("quantity_10", "0.25")
	second.Set("quantity_20", "0.25")
	if response := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/receive", cookie, second); response.Code != http.StatusSeeOther {
		t.Fatalf("second receipt = %d %s", response.Code, response.Body.String())
	}

	_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id, "preparer-token", "", "")
	record := purchaseFrom(t, body)
	receipts := record["receipts"].([]any)
	if len(receipts) != 2 || record["version"] != float64(4) {
		t.Fatalf("receipts/version after replay and second receipt = %+v", record)
	}
	first := receipts[0].(map[string]any)
	firstLines := first["lines"].([]any)
	if first["id"] == "" || first["warehouse"] != "Bangkok A" || len(firstLines) != 1 || firstLines[0].(map[string]any)["line_number"] != float64(20) || firstLines[0].(map[string]any)["quantity"] != "0.25" {
		t.Fatalf("first selected stable receipt = %+v", first)
	}
	secondReceipt := receipts[1].(map[string]any)
	if secondReceipt["id"] == first["id"] || len(secondReceipt["lines"].([]any)) != 2 {
		t.Fatalf("second receipt = %+v", secondReceipt)
	}
	events, err := purchases.Audit(context.Background(), party.Actor{UserID: "user-preparer", CompanyID: "company-test", Role: party.RolePreparer}, id)
	if err != nil || len(events) != 4 || events[2].RequestID != form.Get("idempotency_key") {
		t.Fatalf("receipt replay duplicated audit: %+v, %v", events, err)
	}
	detail := webRequest(t, handler, http.MethodGet, "/purchases/"+id, cookie, nil)
	assertBodyContains(t, detail, "First selected row", "Second selected rows", `data-remaining="10">1.75 day`, `data-remaining="20">0.5 book`)
	if strings.Count(detail.Body.String(), `class="line-card goods-receipt"`) != 2 || strings.Count(detail.Body.String(), "purchase.receive") != 2 {
		t.Fatalf("receipt history/audit duplicated: %s", detail.Body.String())
	}
	_, report := apiRequest(t, handler, http.MethodGet, "/api/v1/reports/approved-expenses", "approver-token", "", "")
	if report["report"].(map[string]any)["count"] != float64(0) {
		t.Fatalf("receiving created an expense: %+v", report)
	}
	_, payables := apiRequest(t, handler, http.MethodGet, "/api/v1/payables", "approver-token", "", "")
	if payables["total"] != float64(0) {
		t.Fatalf("receiving created a payment/payable: %+v", payables)
	}
}

func TestWebPurchaseReceivingValidationPreservesAllInputAndStableLineErrors(t *testing.T) {
	for _, test := range []struct {
		name      string
		quantity  string
		errorText string
	}{
		{name: "zero", quantity: "0", errorText: "received quantity must be greater than zero"},
		{name: "negative", quantity: "-0.1", errorText: "received quantity must be greater than zero"},
		{name: "over remaining", quantity: "1.01", errorText: "received quantity exceeds remaining quantity 1"},
		{name: "malformed", quantity: "many", errorText: "invalid decimal"},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := testServer(t)
			id, cookie := createIssuedPurchaseForReceiving(t, handler, purchaseInput, "web-receive-invalid-"+test.name)
			form := purchaseReceivingFormForPage(t, webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/receive", cookie, nil))
			form.Set("receipt_date", "2026-11-15")
			form.Set("warehouse", "Retain warehouse")
			form.Set("note", "Retain note")
			form.Set("quantity_1", "0.125")
			form.Set("quantity_2", test.quantity)
			response := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/receive", cookie, form)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("invalid receipt = %d %s", response.Code, response.Body.String())
			}
			assertBodyContains(t, response, test.errorText, `name="receipt_date" value="2026-11-15"`, `value="Retain warehouse"`, "Retain note",
				`name="quantity_1" form="purchase-receiving-form" value="0.125"`, `name="quantity_2" form="purchase-receiving-form" value="`+test.quantity+`"`, `aria-invalid="true" aria-describedby="error-receive-quantity-2"`, `name="version" value="2"`)
			assertNoReceiptCreated(t, handler, id)
		})
	}

	handler := testServer(t)
	id, cookie := createIssuedPurchaseForReceiving(t, handler, purchaseInput, "web-receive-empty")
	form := purchaseReceivingFormForPage(t, webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/receive", cookie, nil))
	form.Set("receipt_date", "2026-11-15")
	response := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/receive", cookie, form)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("empty receipt = %d %s", response.Code, response.Body.String())
	}
	assertBodyContains(t, response, "at least one received quantity is required", `id="purchase-receiving-form"`)
	assertNoReceiptCreated(t, handler, id)
}

func TestWebPurchaseReceivingStaleRecoveryAndChangedPayloadConflict(t *testing.T) {
	handler, purchases := testServerWithPurchases(t)
	id, cookie := createIssuedPurchaseForReceiving(t, handler, purchaseInput, "web-receive-stale")
	form := purchaseReceivingFormForPage(t, webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/receive", cookie, nil))
	form.Set("receipt_date", "2026-11-15")
	form.Set("warehouse", "Keep warehouse")
	form.Set("note", "Keep stale input")
	form.Set("quantity_2", "0.25")
	originalKey := form.Get("idempotency_key")
	response, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/receipts", "preparer-token", "web-receive-concurrent", `{"expected_version":2,"receipt_date":"2026-11-14","lines":[{"line_number":1,"quantity":"0.5"}]}`)
	if response.Code != http.StatusCreated {
		t.Fatal(response.Body.String())
	}
	stale := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/receive", cookie, form)
	if stale.Code != http.StatusConflict {
		t.Fatalf("stale receipt = %d %s", stale.Code, stale.Body.String())
	}
	assertBodyContains(t, stale, "current status is issued at version 3", `name="version" value="3"`, `name="quantity_2" form="purchase-receiving-form" value="0.25"`, "Keep warehouse", "Keep stale input", `data-remaining="1">1.5`)
	freshKey := purchaseEditorFormValue(t, stale.Body.String(), "idempotency_key")
	if freshKey == "" || freshKey == originalKey {
		t.Fatalf("stale receipt key = %q, original %q", freshKey, originalKey)
	}
	form.Set("version", "3")
	form.Set("idempotency_key", freshKey)
	if created := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/receive", cookie, form); created.Code != http.StatusSeeOther {
		t.Fatalf("stale retry = %d %s", created.Code, created.Body.String())
	}
	changed := clonePurchaseIssueForm(form)
	changed.Set("note", "Changed payload must conflict")
	conflict := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/receive", cookie, changed)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("changed receipt replay = %d %s", conflict.Code, conflict.Body.String())
	}
	assertBodyContains(t, conflict, "current status is issued at version 4", "Changed payload must conflict")
	if replay := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/receive", cookie, form); replay.Code != http.StatusSeeOther {
		t.Fatalf("original receipt replay after conflict = %d %s", replay.Code, replay.Body.String())
	}
	events, err := purchases.Audit(context.Background(), party.Actor{UserID: "user-preparer", CompanyID: "company-test", Role: party.RolePreparer}, id)
	if err != nil || len(events) != 4 {
		t.Fatalf("stale/replay receipt audit = %+v, %v", events, err)
	}
}

func TestWebPurchaseReceivingRolesStatesCompanyCSRFAndFullyReceived(t *testing.T) {
	handler := testServer(t)
	id, cookie := createIssuedPurchaseForReceiving(t, handler, purchaseInput, "web-receive-permission")
	approver := loginWeb(t, handler, "demo-approver")
	detail := webRequest(t, handler, http.MethodGet, "/purchases/"+id, approver, nil)
	if strings.Contains(detail.Body.String(), `id="receive-purchase"`) {
		t.Fatal("approver saw Record receipt")
	}
	form := url.Values{"csrf": {extractCSRF(t, detail.Body.String())}, "version": {"2"}, "idempotency_key": {"web-receive-approver"}, "receipt_date": {"2026-11-15"}, "quantity_1": {"1"}}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		response := webRequest(t, handler, method, "/purchases/"+id+"/receive", approver, form)
		if response.Code != http.StatusForbidden || !strings.Contains(response.Body.String(), "preparer or owner role") {
			t.Fatalf("approver %s receive = %d %s", method, response.Code, response.Body.String())
		}
	}
	other := loginWeb(t, handler, "other-token")
	otherList := webRequest(t, handler, http.MethodGet, "/purchases", other, nil)
	form.Set("csrf", extractCSRF(t, otherList.Body.String()))
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		response := webRequest(t, handler, method, "/purchases/"+id+"/receive", other, form)
		if response.Code != http.StatusNotFound || strings.Contains(response.Body.String(), "บริษัท จำลอง จำกัด") {
			t.Fatalf("other company %s receive = %d %s", method, response.Code, response.Body.String())
		}
	}
	withoutCSRF := clonePurchaseIssueForm(form)
	withoutCSRF.Del("csrf")
	if response := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/receive", cookie, withoutCSRF); response.Code != http.StatusForbidden {
		t.Fatalf("CSRF-free receive = %d", response.Code)
	}

	form = purchaseReceivingFormForPage(t, webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/receive", cookie, nil))
	form.Set("receipt_date", "2026-11-15")
	form.Set("quantity_1", "2")
	form.Set("quantity_2", "1")
	if response := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/receive", cookie, form); response.Code != http.StatusSeeOther {
		t.Fatalf("full receipt = %d %s", response.Code, response.Body.String())
	}
	if replay := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/receive", cookie, form); replay.Code != http.StatusSeeOther {
		t.Fatalf("fully received original replay = %d %s", replay.Code, replay.Body.String())
	}
	detail = webRequest(t, handler, http.MethodGet, "/purchases/"+id, cookie, nil)
	if strings.Contains(detail.Body.String(), `id="receive-purchase"`) {
		t.Fatal("fully received order still exposes Record receipt")
	}
	unavailable := webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/receive", cookie, nil)
	if unavailable.Code != http.StatusConflict || strings.Contains(unavailable.Body.String(), `id="purchase-receiving-form"`) {
		t.Fatalf("fully received direct GET = %d %s", unavailable.Code, unavailable.Body.String())
	}
	assertBodyContains(t, unavailable, "No receiving action available", "current status is issued at version 3")

	draft := createPurchaseForWeb(t, handler, purchaseInput, "web-receive-draft")
	draftID := draft["id"].(string)
	draftDetail := webRequest(t, handler, http.MethodGet, "/purchases/"+draftID, cookie, nil)
	if strings.Contains(draftDetail.Body.String(), `id="receive-purchase"`) {
		t.Fatal("draft exposes Record receipt")
	}
	draftForm := url.Values{"csrf": {extractCSRF(t, draftDetail.Body.String())}, "version": {"1"}, "idempotency_key": {"web-receive-direct-draft"}, "receipt_date": {"2026-11-15"}, "quantity_1": {"1"}}
	if response := webRequest(t, handler, http.MethodPost, "/purchases/"+draftID+"/receive", cookie, draftForm); response.Code != http.StatusConflict || strings.Contains(response.Body.String(), `id="purchase-receiving-form"`) {
		t.Fatalf("direct draft receive = %d %s", response.Code, response.Body.String())
	}
	assertNoReceiptCreated(t, handler, draftID)
}

func createIssuedPurchaseForReceiving(t *testing.T, handler http.Handler, input, key string) (string, *http.Cookie) {
	t.Helper()
	created := createPurchaseForWeb(t, handler, input, key+"-create")
	id := created["id"].(string)
	response, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/issue", "preparer-token", key+"-issue", `{"expected_version":1}`)
	if response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}
	return id, loginWeb(t, handler, "demo-preparer")
}

func purchaseReceivingFormForPage(t *testing.T, page *httptest.ResponseRecorder) url.Values {
	t.Helper()
	if page.Code != http.StatusOK {
		t.Fatalf("receiving page = %d %s", page.Code, page.Body.String())
	}
	return url.Values{
		"csrf":            {extractCSRF(t, page.Body.String())},
		"version":         {purchaseEditorFormValue(t, page.Body.String(), "version")},
		"idempotency_key": {purchaseEditorFormValue(t, page.Body.String(), "idempotency_key")},
		"receipt_date":    {""},
		"warehouse":       {""},
		"note":            {""},
		"quantity_1":      {""},
		"quantity_2":      {""},
		"quantity_10":     {""},
		"quantity_20":     {""},
	}
}

func assertNoReceiptCreated(t *testing.T, handler http.Handler, id string) {
	t.Helper()
	_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id, "preparer-token", "", "")
	record := purchaseFrom(t, body)
	if receipts := record["receipts"].([]any); len(receipts) != 0 {
		t.Fatalf("invalid/forbidden request created receipts: %+v", receipts)
	}
}
