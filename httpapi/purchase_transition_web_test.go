package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"agentaccount/expense"
	"agentaccount/party"
	"agentaccount/purchase"
)

func TestWebPurchaseTransitionsSuccessReplayConflictAndPreservedHistory(t *testing.T) {
	for _, action := range []string{"close", "void"} {
		t.Run(action, func(t *testing.T) {
			handler, purchases := testServerWithPurchases(t)
			id, _ := createIssuedPurchaseForReceiving(t, handler, purchaseInput, "web-"+action+"-success")
			response, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/receipts", "preparer-token", "web-"+action+"-receipt", `{"expected_version":2,"receipt_date":"2026-11-15","note":"Preserved receipt","warehouse":"Bangkok A","lines":[{"line_number":1,"quantity":"0.5"}]}`)
			if response.Code != http.StatusCreated {
				t.Fatal(response.Body.String())
			}
			_, beforeBody := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id, "approver-token", "", "")
			before := purchaseFrom(t, beforeBody)
			cookie := loginWeb(t, handler, "demo-approver")
			detail := webRequest(t, handler, http.MethodGet, "/purchases/"+id, cookie, nil)
			assertBodyContains(t, detail, `id="close-purchase"`, `id="void-purchase"`)

			confirmation := webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/"+action, cookie, nil)
			assertBodyContains(t, confirmation, "Document type", "Purchase order", "PO-202611-0001", "บริษัท จำลอง จำกัด",
				`id="purchase-`+action+`-total">1160.00 THB`, `id="purchase-`+action+`-version">3`, `name="version" value="3"`,
				"Current status", "issued", `id="reason" name="reason" required`)
			if action == "close" {
				assertBodyContains(t, confirmation, "Closing ends the open purchase order workflow", "does not recognize an expense or record a payment", `class="button button-primary"`)
			} else {
				assertBodyContains(t, confirmation, "retains issued snapshots, receiving history, and audit history; it is not deletion", "does not create or change an expense or payment", `class="button button-danger"`)
			}
			form := purchaseTransitionFormForPage(t, confirmation, action)
			reason := "  Browser " + action + " reason  "
			form.Set("reason", reason)
			completed := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/"+action, cookie, form)
			if completed.Code != http.StatusSeeOther || completed.Header().Get("Location") != "/purchases/"+id {
				t.Fatalf("%s = %d %q: %s", action, completed.Code, completed.Header().Get("Location"), completed.Body.String())
			}
			if replay := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/"+action, cookie, form); replay.Code != http.StatusSeeOther || replay.Header().Get("Location") != "/purchases/"+id {
				t.Fatalf("%s replay = %d %s", action, replay.Code, replay.Body.String())
			}

			changedPayload := clonePurchaseIssueForm(form)
			changedPayload.Set("reason", "Changed payload must not transition")
			conflict := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/"+action, cookie, changedPayload)
			assertTerminalTransitionConflict(t, conflict, action, "version 4")
			changedKey := clonePurchaseIssueForm(form)
			changedKey.Set("idempotency_key", "web-"+action+"-changed-key")
			stale := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/"+action, cookie, changedKey)
			assertTerminalTransitionConflict(t, stale, action, "version 4")
			if replay := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/"+action, cookie, form); replay.Code != http.StatusSeeOther {
				t.Fatalf("original %s replay after conflicts = %d %s", action, replay.Code, replay.Body.String())
			}

			_, afterBody := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id, "approver-token", "", "")
			after := purchaseFrom(t, afterBody)
			wantStatus := purchase.StatusClosed
			if action == "void" {
				wantStatus = purchase.StatusVoid
			}
			actorField := "closed_by"
			if action == "void" {
				actorField = "voided_by"
			}
			if after["status"] != string(wantStatus) || after["version"] != float64(4) || after[action+"_reason"] != strings.TrimSpace(reason) || after[actorField] != "user-approver" {
				t.Fatalf("%s result = %+v", action, after)
			}
			for _, field := range []string{"number", "issuer", "supplier", "totals", "lines", "receipts"} {
				if !reflect.DeepEqual(after[field], before[field]) {
					t.Fatalf("%s changed immutable/receiving field %s: before %+v after %+v", action, field, before[field], after[field])
				}
			}
			events, err := purchases.Audit(context.Background(), party.Actor{UserID: "user-approver", CompanyID: "company-test", Role: party.RoleApprover}, id)
			if err != nil || len(events) != 4 {
				t.Fatalf("%s replay/conflicts audit = %+v, %v", action, events, err)
			}
			event := events[3]
			if event.Action != "purchase."+action || event.RequestID != form.Get("idempotency_key") || event.Reason != strings.TrimSpace(reason) || event.Before.Status != "issued" || event.After.Status != expense.Status(wantStatus) {
				t.Fatalf("%s audit = %+v", action, event)
			}
			updatedDetail := webRequest(t, handler, http.MethodGet, "/purchases/"+id, cookie, nil)
			assertBodyContains(t, updatedDetail, "status-"+string(wantStatus), "purchase."+action, strings.TrimSpace(reason), "Preserved receipt", "Frozen at issue", "Bangkok A")
			if strings.Contains(updatedDetail.Body.String(), `id="close-purchase"`) || strings.Contains(updatedDetail.Body.String(), `id="void-purchase"`) || strings.Contains(updatedDetail.Body.String(), `id="receive-purchase"`) {
				t.Fatalf("terminal %s detail still exposes workflow actions", action)
			}
			assertNoPurchaseFinancialEffects(t, handler)
		})
	}
}

func TestWebPurchaseTransitionsStaleRecoveryPreservesReason(t *testing.T) {
	for _, action := range []string{"close", "void"} {
		t.Run(action, func(t *testing.T) {
			handler := testServer(t)
			id, _ := createIssuedPurchaseForReceiving(t, handler, purchaseInput, "web-"+action+"-stale")
			cookie := loginWeb(t, handler, "demo-approver")
			form := purchaseTransitionFormForPage(t, webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/"+action, cookie, nil), action)
			form.Set("reason", "Preserve this stale reason")
			originalKey := form.Get("idempotency_key")
			response, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/receipts", "preparer-token", "web-"+action+"-concurrent-receipt", `{"expected_version":2,"receipt_date":"2026-11-15","lines":[{"line_number":2,"quantity":"0.25"}]}`)
			if response.Code != http.StatusCreated {
				t.Fatal(response.Body.String())
			}
			stale := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/"+action, cookie, form)
			if stale.Code != http.StatusConflict {
				t.Fatalf("stale %s = %d %s", action, stale.Code, stale.Body.String())
			}
			assertBodyContains(t, stale, "current status is issued at version 3", `name="version" value="3"`, "Preserve this stale reason", `id="purchase-`+action+`-form"`)
			freshKey := purchaseEditorFormValue(t, stale.Body.String(), "idempotency_key")
			if freshKey == "" || freshKey == originalKey {
				t.Fatalf("stale %s key = %q, original %q", action, freshKey, originalKey)
			}
			form.Set("version", "3")
			form.Set("idempotency_key", freshKey)
			if completed := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/"+action, cookie, form); completed.Code != http.StatusSeeOther {
				t.Fatalf("reviewed %s retry = %d %s", action, completed.Code, completed.Body.String())
			}
		})
	}
}

func TestWebPurchaseTransitionsInvalidRequestsAndStates(t *testing.T) {
	for _, action := range []string{"close", "void"} {
		t.Run(action, func(t *testing.T) {
			for _, test := range []struct {
				name      string
				mutate    func(url.Values)
				errorText string
			}{
				{name: "missing reason", mutate: func(form url.Values) { form.Set("reason", "  \n ") }, errorText: "reason is required"},
				{name: "malformed version", mutate: func(form url.Values) { form.Set("version", "old") }, errorText: "a positive expected version is required"},
				{name: "missing key", mutate: func(form url.Values) { form.Del("idempotency_key") }, errorText: "an idempotency key is required"},
			} {
				t.Run(test.name, func(t *testing.T) {
					handler := testServer(t)
					id, _ := createIssuedPurchaseForReceiving(t, handler, purchaseInput, "web-"+action+"-invalid-"+test.name)
					cookie := loginWeb(t, handler, "demo-approver")
					form := purchaseTransitionFormForPage(t, webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/"+action, cookie, nil), action)
					form.Set("reason", "Retain invalid input")
					test.mutate(form)
					response := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/"+action, cookie, form)
					if response.Code != http.StatusBadRequest {
						t.Fatalf("invalid %s = %d %s", action, response.Code, response.Body.String())
					}
					assertBodyContains(t, response, test.errorText, "Current status", "issued", `name="version" value="2"`, `id="purchase-`+action+`-form"`)
					if test.name != "missing reason" {
						assertBodyContains(t, response, "Retain invalid input")
					}
					_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id, "approver-token", "", "")
					record := purchaseFrom(t, body)
					if record["status"] != "issued" || record["version"] != float64(2) {
						t.Fatalf("invalid %s changed purchase: %+v", action, record)
					}
				})
			}

			handler := testServer(t)
			draft := createPurchaseForWeb(t, handler, purchaseInput, "web-"+action+"-draft")
			draftID := draft["id"].(string)
			cookie := loginWeb(t, handler, "demo-approver")
			detail := webRequest(t, handler, http.MethodGet, "/purchases/"+draftID, cookie, nil)
			if strings.Contains(detail.Body.String(), `id="`+action+`-purchase"`) {
				t.Fatalf("draft exposes %s", action)
			}
			form := url.Values{"csrf": {extractCSRF(t, detail.Body.String())}, "version": {"1"}, "idempotency_key": {"web-" + action + "-draft"}, "reason": {"Invalid state"}}
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				response := webRequest(t, handler, method, "/purchases/"+draftID+"/"+action, cookie, form)
				if response.Code != http.StatusConflict || strings.Contains(response.Body.String(), `id="purchase-`+action+`-form"`) {
					t.Fatalf("draft %s %s = %d %s", method, action, response.Code, response.Body.String())
				}
				assertBodyContains(t, response, "current status is draft at version 1", "No "+action+" action available")
				if method == http.MethodGet {
					assertBodyContains(t, response, "only an issued purchase order")
				}
			}
		})
	}
}

func TestWebPurchaseTransitionsRolesCompanyIsolationAndCSRF(t *testing.T) {
	handler := testServer(t)
	id, _ := createIssuedPurchaseForReceiving(t, handler, purchaseInput, "web-transition-permissions")
	for _, action := range []string{"close", "void"} {
		t.Run(action, func(t *testing.T) {
			for _, identity := range []string{"demo-preparer", "demo-unknown"} {
				cookie := loginWeb(t, handler, identity)
				detail := webRequest(t, handler, http.MethodGet, "/purchases/"+id, cookie, nil)
				if strings.Contains(detail.Body.String(), `id="close-purchase"`) || strings.Contains(detail.Body.String(), `id="void-purchase"`) {
					t.Fatalf("%s sees transition actions", identity)
				}
				form := url.Values{"csrf": {extractCSRF(t, detail.Body.String())}, "version": {"2"}, "idempotency_key": {"web-forbidden-" + action}, "reason": {"Forbidden"}}
				for _, method := range []string{http.MethodGet, http.MethodPost} {
					response := webRequest(t, handler, method, "/purchases/"+id+"/"+action, cookie, form)
					if response.Code != http.StatusForbidden || !strings.Contains(response.Body.String(), "approver or owner role") {
						t.Fatalf("%s %s %s = %d %s", identity, method, action, response.Code, response.Body.String())
					}
				}
			}
			other := loginWeb(t, handler, "other-token")
			otherList := webRequest(t, handler, http.MethodGet, "/purchases", other, nil)
			otherForm := url.Values{"csrf": {extractCSRF(t, otherList.Body.String())}, "version": {"2"}, "idempotency_key": {"web-other-" + action}, "reason": {"Cross company"}}
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				response := webRequest(t, handler, method, "/purchases/"+id+"/"+action, other, otherForm)
				if response.Code != http.StatusForbidden {
					t.Fatalf("other-company non-approver %s %s = %d", method, action, response.Code)
				}
			}
			otherApprover := loginWeb(t, handler, "demo-other-approver")
			otherApproverList := webRequest(t, handler, http.MethodGet, "/purchases", otherApprover, nil)
			otherForm.Set("csrf", extractCSRF(t, otherApproverList.Body.String()))
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				response := webRequest(t, handler, method, "/purchases/"+id+"/"+action, otherApprover, otherForm)
				if response.Code != http.StatusNotFound || strings.Contains(response.Body.String(), "บริษัท จำลอง จำกัด") {
					t.Fatalf("other-company approver %s %s = %d %s", method, action, response.Code, response.Body.String())
				}
			}
			approver := loginWeb(t, handler, "demo-approver")
			form := purchaseTransitionFormForPage(t, webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/"+action, approver, nil), action)
			form.Del("csrf")
			form.Set("reason", "Missing CSRF")
			if response := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/"+action, approver, form); response.Code != http.StatusForbidden {
				t.Fatalf("CSRF-free %s = %d", action, response.Code)
			}
		})
	}
	owner := loginWeb(t, handler, "demo-owner")
	ownerDetail := webRequest(t, handler, http.MethodGet, "/purchases/"+id, owner, nil)
	assertBodyContains(t, ownerDetail, `id="close-purchase"`, `id="void-purchase"`)
	_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id, "approver-token", "", "")
	if record := purchaseFrom(t, body); record["status"] != "issued" || record["version"] != float64(2) {
		t.Fatalf("forbidden transition attempts changed purchase: %+v", record)
	}
}

func purchaseTransitionFormForPage(t *testing.T, page *httptest.ResponseRecorder, action string) url.Values {
	t.Helper()
	if page.Code != http.StatusOK {
		t.Fatalf("%s page = %d %s", action, page.Code, page.Body.String())
	}
	return url.Values{
		"csrf":            {extractCSRF(t, page.Body.String())},
		"version":         {purchaseEditorFormValue(t, page.Body.String(), "version")},
		"idempotency_key": {purchaseEditorFormValue(t, page.Body.String(), "idempotency_key")},
		"reason":          {""},
	}
}

func assertTerminalTransitionConflict(t *testing.T, response *httptest.ResponseRecorder, action, version string) {
	t.Helper()
	if response.Code != http.StatusConflict {
		t.Fatalf("terminal %s conflict = %d %s", action, response.Code, response.Body.String())
	}
	assertBodyContains(t, response, version, "no further "+action+" action is available")
	if strings.Contains(response.Body.String(), `id="purchase-`+action+`-form"`) {
		t.Fatalf("terminal %s conflict exposed another form", action)
	}
}

func assertNoPurchaseFinancialEffects(t *testing.T, handler http.Handler) {
	t.Helper()
	_, report := apiRequest(t, handler, http.MethodGet, "/api/v1/reports/approved-expenses", "approver-token", "", "")
	if report["report"].(map[string]any)["count"] != float64(0) {
		t.Fatalf("purchase transition created an approved expense: %+v", report)
	}
	_, payables := apiRequest(t, handler, http.MethodGet, "/api/v1/payables", "approver-token", "", "")
	if payables["total"] != float64(0) {
		t.Fatalf("purchase transition created a payment/payable: %+v", payables)
	}
}

func TestWebPurchaseTransitionMethodNotAllowed(t *testing.T) {
	handler := testServer(t)
	id, _ := createIssuedPurchaseForReceiving(t, handler, purchaseInput, "web-transition-method")
	cookie := loginWeb(t, handler, "demo-approver")
	for _, action := range []string{"close", "void"} {
		request := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/purchases/%s/%s", id, action), nil)
		request.AddCookie(cookie)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusMethodNotAllowed {
			t.Fatalf("PUT %s = %d", action, response.Code)
		}
	}
}
