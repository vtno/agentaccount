package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"agentaccount/party"
	"agentaccount/purchase"
)

func TestWebPurchaseIssueAutomaticReplayAndNoFinancialSideEffects(t *testing.T) {
	handler, purchases := testServerWithPurchases(t)
	created := createPurchaseForWeb(t, handler, purchaseInput, "web-issue-automatic-create")
	id := created["id"].(string)
	cookie := loginWeb(t, handler, "demo-preparer")

	detail := webRequest(t, handler, http.MethodGet, "/purchases/"+id, cookie, nil)
	assertBodyContains(t, detail, `id="issue-purchase" href="/purchases/`+id+`/issue">Issue purchase order</a>`)
	confirmation := webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/issue", cookie, nil)
	if confirmation.Code != http.StatusOK || confirmation.Header().Get("Cache-Control") != "no-store, max-age=0" {
		t.Fatalf("issue confirmation = %d, cache = %q: %s", confirmation.Code, confirmation.Header().Get("Cache-Control"), confirmation.Body.String())
	}
	assertBodyContains(t, confirmation,
		"Document type", "Purchase order", "บริษัท จำลอง จำกัด", `id="purchase-issue-total">1160.00 THB`,
		`id="purchase-issue-version">1`, `id="number" name="number" value=""`, "Leave blank for the next automatic number. Enter a number to use explicit numbering.",
		`name="version" value="1"`, "Issuing freezes the company, supplier, line, tax, and total snapshots.",
		"Issuing creates no expense or payment.", "repeated request returns the original order without another number or audit event")
	if strings.Contains(confirmation.Body.String(), "PDF") {
		t.Fatal("issue confirmation exposed a PDF action before PDF support")
	}
	form := purchaseIssueFormForPage(t, confirmation)
	form.Set("reason", "  Approved for supplier ordering  ")
	issued := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/issue", cookie, form)
	if issued.Code != http.StatusSeeOther || issued.Header().Get("Location") != "/purchases/"+id {
		t.Fatalf("automatic issue = %d %q: %s", issued.Code, issued.Header().Get("Location"), issued.Body.String())
	}
	replayed := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/issue", cookie, form)
	if replayed.Code != http.StatusSeeOther || replayed.Header().Get("Location") != issued.Header().Get("Location") {
		t.Fatalf("automatic issue replay = %d %q: %s", replayed.Code, replayed.Header().Get("Location"), replayed.Body.String())
	}

	_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id, "preparer-token", "", "")
	record := purchaseFrom(t, body)
	if record["status"] != "issued" || record["version"] != float64(2) || record["number"] != "PO-202611-0001" ||
		record["issued_by"] != "user-preparer" || record["issuer"].(map[string]any)["legal_name"] != "Fictional Buyer Co." {
		t.Fatalf("automatic browser issue = %+v", record)
	}
	events, err := purchases.Audit(context.Background(), party.Actor{UserID: "user-preparer", CompanyID: "company-test", Role: party.RolePreparer}, id)
	if err != nil || len(events) != 2 {
		t.Fatalf("automatic issue/replay audit events = %d, %v", len(events), err)
	}
	event := events[1]
	if event.Action != "purchase.issue" || event.RequestID != form.Get("idempotency_key") || event.Reason != "Approved for supplier ordering" ||
		event.Before.Status != "draft" || event.After.Status != "issued" || event.After.DocumentNumber != "PO-202611-0001" {
		t.Fatalf("automatic issue audit = %+v", event)
	}
	_, report := apiRequest(t, handler, http.MethodGet, "/api/v1/reports/approved-expenses", "approver-token", "", "")
	if report["report"].(map[string]any)["count"] != float64(0) {
		t.Fatalf("purchase issue created an approved expense: %+v", report)
	}
	_, payables := apiRequest(t, handler, http.MethodGet, "/api/v1/payables", "approver-token", "", "")
	if payables["total"] != float64(0) {
		t.Fatalf("purchase issue created a payable/payment: %+v", payables)
	}
	issuedDetail := webRequest(t, handler, http.MethodGet, "/purchases/"+id, cookie, nil)
	assertBodyContains(t, issuedDetail, "PO-202611-0001", "status-issued", "purchase.issue", "Approved for supplier ordering", "Frozen at issue", `id="download-purchase-pdf"`)
	for _, forbidden := range []string{`id="issue-purchase"`, `id="edit-purchase"`} {
		if strings.Contains(issuedDetail.Body.String(), forbidden) {
			t.Fatalf("issued detail contains forbidden action %q", forbidden)
		}
	}
}

func TestWebPurchaseIssueExplicitNumberAndChangedConfirmationConflicts(t *testing.T) {
	handler, purchases := testServerWithPurchases(t)
	created := createPurchaseForWeb(t, handler, purchaseInput, "web-issue-explicit-create")
	id := created["id"].(string)
	cookie := loginWeb(t, handler, "demo-preparer")
	confirmation := webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/issue", cookie, nil)
	form := purchaseIssueFormForPage(t, confirmation)
	form.Set("number", "PO-WEB-EXPLICIT-0042")
	form.Set("reason", "Original browser reason")

	issued := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/issue", cookie, form)
	if issued.Code != http.StatusSeeOther {
		t.Fatalf("explicit issue = %d %s", issued.Code, issued.Body.String())
	}
	changedPayload := clonePurchaseIssueForm(form)
	changedPayload.Set("reason", "Changed payload must not issue again")
	conflict := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/issue", cookie, changedPayload)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("changed issue payload = %d %s", conflict.Code, conflict.Body.String())
	}
	assertBodyContains(t, conflict, "current status is issued at version 2", "no further issue action is available", "PO-WEB-EXPLICIT-0042")
	if strings.Contains(conflict.Body.String(), `id="purchase-issue-form"`) {
		t.Fatal("issued idempotency conflict exposed another issue form")
	}
	changedKey := clonePurchaseIssueForm(form)
	changedKey.Set("idempotency_key", "web-issue-explicit-changed-key")
	stale := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/issue", cookie, changedKey)
	if stale.Code != http.StatusConflict || !strings.Contains(stale.Body.String(), "current status is issued at version 2") {
		t.Fatalf("changed-key issue = %d %s", stale.Code, stale.Body.String())
	}
	originalReplay := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/issue", cookie, form)
	if originalReplay.Code != http.StatusSeeOther || originalReplay.Header().Get("Location") != "/purchases/"+id {
		t.Fatalf("original issue replay after conflicts = %d %s", originalReplay.Code, originalReplay.Body.String())
	}

	_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id, "preparer-token", "", "")
	record := purchaseFrom(t, body)
	if record["number"] != "PO-WEB-EXPLICIT-0042" || record["version"] != float64(2) || record["status"] != "issued" {
		t.Fatalf("explicit issue changed after conflicts: %+v", record)
	}
	events, err := purchases.Audit(context.Background(), party.Actor{UserID: "user-preparer", CompanyID: "company-test", Role: party.RolePreparer}, id)
	if err != nil || len(events) != 2 || events[1].Reason != "Original browser reason" {
		t.Fatalf("explicit issue conflicts duplicated audit: %+v, %v", events, err)
	}
}

func TestWebPurchaseIssueStaleDraftPreservesInputAndDoesNotOverwrite(t *testing.T) {
	handler := testServer(t)
	created := createPurchaseForWeb(t, handler, purchaseInput, "web-issue-stale-create")
	id := created["id"].(string)
	cookie := loginWeb(t, handler, "demo-preparer")
	confirmation := webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/issue", cookie, nil)
	form := purchaseIssueFormForPage(t, confirmation)
	form.Set("number", "PO-WEB-AFTER-REVIEW")
	form.Set("reason", "Keep this issue reason")
	originalKey := form.Get("idempotency_key")
	currentInput := strings.Replace(purchaseUpdateInput(purchaseInput, 1), `"reference":"PO-REF-042"`, `"reference":"CURRENT-REFERENCE"`, 1)
	updated, _ := apiRequest(t, handler, http.MethodPatch, "/api/v1/purchase-orders/"+id, "preparer-token", "web-issue-concurrent-update", currentInput)
	if updated.Code != http.StatusOK {
		t.Fatal(updated.Body.String())
	}

	stale := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/issue", cookie, form)
	if stale.Code != http.StatusConflict {
		t.Fatalf("stale issue = %d %s", stale.Code, stale.Body.String())
	}
	assertBodyContains(t, stale,
		"current status is draft at version 2", `name="version" value="2"`, `name="number" value="PO-WEB-AFTER-REVIEW"`,
		"Keep this issue reason", `id="confirm-issue-purchase"`)
	freshKey := purchaseEditorFormValue(t, stale.Body.String(), "idempotency_key")
	if freshKey == "" || freshKey == originalKey {
		t.Fatalf("stale issue key = %q, original %q", freshKey, originalKey)
	}
	form.Set("version", "2")
	form.Set("idempotency_key", freshKey)
	issued := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/issue", cookie, form)
	if issued.Code != http.StatusSeeOther {
		t.Fatalf("reviewed current-version issue = %d %s", issued.Code, issued.Body.String())
	}
	_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id, "preparer-token", "", "")
	record := purchaseFrom(t, body)
	if record["reference"] != "CURRENT-REFERENCE" || record["number"] != "PO-WEB-AFTER-REVIEW" || record["version"] != float64(3) {
		t.Fatalf("stale issue overwrote current draft or failed review: %+v", record)
	}
}

func TestWebPurchaseIssueNumberConflictPreservesCurrentDraftAndInput(t *testing.T) {
	handler := testServer(t)
	first := createPurchaseForWeb(t, handler, purchaseInput, "web-issue-number-conflict-first")
	firstID := first["id"].(string)
	response, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+firstID+"/issue", "preparer-token", "web-issue-number-conflict-original", `{"expected_version":1,"number":"PO-WEB-DUPLICATE"}`)
	if response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}
	second := createPurchaseForWeb(t, handler, purchaseInput, "web-issue-number-conflict-second")
	secondID := second["id"].(string)
	cookie := loginWeb(t, handler, "demo-preparer")
	confirmation := webRequest(t, handler, http.MethodGet, "/purchases/"+secondID+"/issue", cookie, nil)
	form := purchaseIssueFormForPage(t, confirmation)
	form.Set("number", "PO-WEB-DUPLICATE")
	form.Set("reason", "Resolve duplicate before retry")
	originalKey := form.Get("idempotency_key")

	conflict := webRequest(t, handler, http.MethodPost, "/purchases/"+secondID+"/issue", cookie, form)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("duplicate number issue = %d %s", conflict.Code, conflict.Body.String())
	}
	assertBodyContains(t, conflict, "current status is draft at version 1", `name="version" value="1"`,
		`name="number" value="PO-WEB-DUPLICATE"`, "Resolve duplicate before retry", `id="confirm-issue-purchase"`)
	freshKey := purchaseEditorFormValue(t, conflict.Body.String(), "idempotency_key")
	if freshKey == "" || freshKey == originalKey {
		t.Fatalf("number conflict recovery key = %q", freshKey)
	}
	form.Set("number", "PO-WEB-UNIQUE-AFTER-CONFLICT")
	form.Set("idempotency_key", freshKey)
	issued := webRequest(t, handler, http.MethodPost, "/purchases/"+secondID+"/issue", cookie, form)
	if issued.Code != http.StatusSeeOther {
		t.Fatalf("corrected number issue = %d %s", issued.Code, issued.Body.String())
	}
	_, firstBody := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+firstID, "preparer-token", "", "")
	if record := purchaseFrom(t, firstBody); record["number"] != "PO-WEB-DUPLICATE" || record["version"] != float64(2) {
		t.Fatalf("number conflict overwrote original order: %+v", record)
	}
}

func TestWebPurchaseIssueInvalidConfirmationsPreserveInputWithoutIssuing(t *testing.T) {
	for _, test := range []struct {
		name      string
		mutate    func(url.Values)
		errorText string
	}{
		{name: "malformed expected version", mutate: func(form url.Values) { form.Set("version", "not-a-version") }, errorText: "a positive expected version is required"},
		{name: "idempotency key missing", mutate: func(form url.Values) { form.Del("idempotency_key") }, errorText: "an idempotency key is required"},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := testServer(t)
			created := createPurchaseForWeb(t, handler, purchaseInput, "web-issue-invalid-"+test.name)
			id := created["id"].(string)
			cookie := loginWeb(t, handler, "demo-preparer")
			confirmation := webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/issue", cookie, nil)
			form := purchaseIssueFormForPage(t, confirmation)
			form.Set("number", "PO-WEB-PRESERVED")
			form.Set("reason", "Preserve this invalid confirmation")
			test.mutate(form)
			response := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/issue", cookie, form)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("invalid issue = %d %s", response.Code, response.Body.String())
			}
			assertBodyContains(t, response, test.errorText, "Current status", "draft", `name="version" value="1"`,
				`name="number" value="PO-WEB-PRESERVED"`, "Preserve this invalid confirmation", `id="purchase-issue-form"`)
			_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id, "preparer-token", "", "")
			record := purchaseFrom(t, body)
			if record["status"] != "draft" || record["version"] != float64(1) || record["number"] != "" {
				t.Fatalf("invalid confirmation issued or changed draft: %+v", record)
			}
		})
	}
}

func TestWebPurchaseIssueIncompleteDraftHasNoActionableForm(t *testing.T) {
	handler := testServer(t)
	created := createPurchaseForWeb(t, handler, `{}`, "web-issue-incomplete-create")
	id := created["id"].(string)
	cookie := loginWeb(t, handler, "demo-preparer")
	detail := webRequest(t, handler, http.MethodGet, "/purchases/"+id, cookie, nil)
	if strings.Contains(detail.Body.String(), `id="issue-purchase"`) {
		t.Fatal("incomplete draft exposed an Issue action")
	}
	confirmation := webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/issue", cookie, nil)
	if confirmation.Code != http.StatusConflict {
		t.Fatalf("incomplete issue confirmation = %d %s", confirmation.Code, confirmation.Body.String())
	}
	assertBodyContains(t, confirmation, "only a complete draft purchase order can be issued", "current status is draft at version 1", "No issue action available")
	form := url.Values{"csrf": {extractCSRF(t, detail.Body.String())}, "version": {"1"}, "idempotency_key": {"web-issue-incomplete"}, "reason": {"Must remain draft"}}
	response := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/issue", cookie, form)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("incomplete direct issue = %d %s", response.Code, response.Body.String())
	}
	for _, unwanted := range []string{`id="purchase-issue-form"`, `id="confirm-issue-purchase"`} {
		if strings.Contains(response.Body.String(), unwanted) || strings.Contains(confirmation.Body.String(), unwanted) {
			t.Fatalf("incomplete draft exposed actionable control %q", unwanted)
		}
	}
	_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id, "preparer-token", "", "")
	record := purchaseFrom(t, body)
	if record["status"] != "draft" || record["version"] != float64(1) || record["number"] != "" {
		t.Fatalf("incomplete direct issue changed draft: %+v", record)
	}
}

func TestWebPurchaseIssueRolesCompanyIsolationAndCSRF(t *testing.T) {
	handler := testServer(t)
	created := createPurchaseForWeb(t, handler, purchaseInput, "web-issue-permission-create")
	id := created["id"].(string)
	approver := loginWeb(t, handler, "demo-approver")
	detail := webRequest(t, handler, http.MethodGet, "/purchases/"+id, approver, nil)
	if strings.Contains(detail.Body.String(), `id="issue-purchase"`) {
		t.Fatal("approver saw an Issue action")
	}
	form := url.Values{"csrf": {extractCSRF(t, detail.Body.String())}, "version": {"1"}, "idempotency_key": {"web-issue-approver"}}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		response := webRequest(t, handler, method, "/purchases/"+id+"/issue", approver, form)
		if response.Code != http.StatusForbidden || !strings.Contains(response.Body.String(), "preparer or owner role") {
			t.Fatalf("approver %s issue = %d %s", method, response.Code, response.Body.String())
		}
	}
	owner := loginWeb(t, handler, "demo-owner")
	ownerDetail := webRequest(t, handler, http.MethodGet, "/purchases/"+id, owner, nil)
	assertBodyContains(t, ownerDetail, `id="issue-purchase"`)
	ownerConfirmation := webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/issue", owner, nil)
	if ownerConfirmation.Code != http.StatusOK {
		t.Fatalf("owner issue confirmation = %d %s", ownerConfirmation.Code, ownerConfirmation.Body.String())
	}

	other := loginWeb(t, handler, "other-token")
	otherList := webRequest(t, handler, http.MethodGet, "/purchases", other, nil)
	otherForm := url.Values{"csrf": {extractCSRF(t, otherList.Body.String())}, "version": {"1"}, "idempotency_key": {"web-issue-other"}}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		response := webRequest(t, handler, method, "/purchases/"+id+"/issue", other, otherForm)
		if response.Code != http.StatusNotFound || strings.Contains(response.Body.String(), "บริษัท จำลอง จำกัด") {
			t.Fatalf("other-company %s issue = %d %s", method, response.Code, response.Body.String())
		}
	}
	preparer := loginWeb(t, handler, "demo-preparer")
	withoutCSRF := url.Values{"version": {"1"}, "idempotency_key": {"web-issue-no-csrf"}}
	if response := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/issue", preparer, withoutCSRF); response.Code != http.StatusForbidden {
		t.Fatalf("CSRF-free issue = %d", response.Code)
	}
	_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id, "preparer-token", "", "")
	if record := purchaseFrom(t, body); record["status"] != "draft" || record["version"] != float64(1) {
		t.Fatalf("forbidden issue attempts changed purchase: %+v", record)
	}
}

func TestWebPurchaseIssueTerminalStatesCannotIssueAgain(t *testing.T) {
	for _, status := range []purchase.Status{purchase.StatusIssued, purchase.StatusClosed, purchase.StatusVoid} {
		t.Run(string(status), func(t *testing.T) {
			handler, purchases := testServerWithPurchases(t)
			created := createPurchaseForWeb(t, handler, purchaseInput, "web-issue-terminal-create")
			id := created["id"].(string)
			preparerActor := party.Actor{UserID: "user-preparer", CompanyID: "company-test", Role: party.RolePreparer}
			issued, err := purchases.Issue(context.Background(), preparerActor, id, 1, "PO-WEB-TERMINAL", "", "web-issue-terminal-first")
			if err != nil {
				t.Fatal(err)
			}
			currentVersion := issued.Version
			if status != purchase.StatusIssued {
				approverActor := party.Actor{UserID: "user-approver", CompanyID: "company-test", Role: party.RoleApprover}
				if status == purchase.StatusClosed {
					_, err = purchases.Close(context.Background(), approverActor, id, currentVersion, "Complete", "web-issue-terminal-close")
				} else {
					_, err = purchases.Void(context.Background(), approverActor, id, currentVersion, "Cancelled", "web-issue-terminal-void")
				}
				if err != nil {
					t.Fatal(err)
				}
				currentVersion++
			}
			cookie := loginWeb(t, handler, "demo-preparer")
			detail := webRequest(t, handler, http.MethodGet, "/purchases/"+id, cookie, nil)
			if strings.Contains(detail.Body.String(), `id="issue-purchase"`) {
				t.Fatalf("%s purchase exposed Issue action", status)
			}
			confirmation := webRequest(t, handler, http.MethodGet, "/purchases/"+id+"/issue", cookie, nil)
			if confirmation.Code != http.StatusConflict || strings.Contains(confirmation.Body.String(), `id="purchase-issue-form"`) {
				t.Fatalf("%s issue GET = %d %s", status, confirmation.Code, confirmation.Body.String())
			}
			form := url.Values{"csrf": {extractCSRF(t, detail.Body.String())}, "version": {fmt.Sprint(currentVersion)}, "idempotency_key": {"web-issue-terminal-again-" + string(status)}}
			response := webRequest(t, handler, http.MethodPost, "/purchases/"+id+"/issue", cookie, form)
			if response.Code != http.StatusConflict || strings.Contains(response.Body.String(), `id="purchase-issue-form"`) {
				t.Fatalf("%s issue POST = %d %s", status, response.Code, response.Body.String())
			}
			assertBodyContains(t, response, fmt.Sprintf("current status is %s at version %d", status, currentVersion), "no further issue action is available")
		})
	}
}

func purchaseIssueFormForPage(t *testing.T, page *httptest.ResponseRecorder) url.Values {
	t.Helper()
	if page.Code != http.StatusOK {
		t.Fatalf("issue page = %d %s", page.Code, page.Body.String())
	}
	return url.Values{
		"csrf":            {extractCSRF(t, page.Body.String())},
		"version":         {purchaseEditorFormValue(t, page.Body.String(), "version")},
		"idempotency_key": {purchaseEditorFormValue(t, page.Body.String(), "idempotency_key")},
		"number":          {""},
		"reason":          {""},
	}
}

func clonePurchaseIssueForm(form url.Values) url.Values {
	clone := url.Values{}
	for name, values := range form {
		clone[name] = append([]string(nil), values...)
	}
	return clone
}
