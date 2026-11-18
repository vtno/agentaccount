package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/purchase"
	"agentaccount/tax"
)

const purchaseInput = `{
  "supplier":{"supplier_id":"sup-001","legal_name":"บริษัท จำลอง จำกัด","tax_id":"0105559999999","branch":"สำนักงานใหญ่","address":"1 Fictional Road, Bangkok"},
  "buyer":"ฝ่ายจัดซื้อ","document_date":"2026-11-14","due_date":"2026-11-20","credit_days":6,
  "project":"Office","reference":"PO-REF-042","remarks":"Fictional purchase","internal_notes":"Internal only","warehouse":"Bangkok","withholding_rate":"3",
  "lines":[
    {"number":1,"description":"เวิร์กช็อปวางแผน","category_code":"SERVICES","category_name":"Services","quantity":"2","unit":"day","unit_price":"500.00","discount":"0.00","vat_treatment":"excluded","vat_rate":"7"},
    {"number":2,"description":"คู่มือพิมพ์","category_code":"SUPPLIES","category_name":"Supplies","quantity":"1","unit":"book","unit_price":"100.00","discount":"10.00","vat_treatment":"none","vat_rate":"0"}
  ]
}`

func purchaseFrom(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	value, ok := body["purchase_order"].(map[string]any)
	if !ok {
		t.Fatalf("missing purchase_order: %+v", body)
	}
	return value
}

func purchaseUpdateInput(input string, version int) string {
	return strings.Replace(input, `"lines":`, fmt.Sprintf(`"expected_version":%d,"lines":`, version), 1)
}

func TestHTTPPurchaseDraftLifecycleReplayAndStableJSON(t *testing.T) {
	handler := testServer(t)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders", "preparer-token", "purchase-create-1", purchaseInput)
	if response.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", response.Code, response.Body.String())
	}
	created := purchaseFrom(t, body)
	if created["id"] != "exp-test-001" || created["company_id"] != "company-test" || created["number"] != "" ||
		created["version"] != float64(1) || created["status"] != "draft" || created["web_url"] != "/purchases/exp-test-001" ||
		created["document_date"] != "2026-11-14" || created["due_date"] != "2026-11-20" || created["created_at"] != "2026-11-15T10:30:00Z" ||
		created["rounding_policy"] != tax.RoundingPolicyTHBHalfUpV1 {
		t.Fatalf("purchase identity and metadata = %+v", created)
	}
	supplier := created["supplier"].(map[string]any)
	if supplier["legal_name"] != "บริษัท จำลอง จำกัด" || supplier["address"] != "1 Fictional Road, Bangkok" || created["buyer"] != "ฝ่ายจัดซื้อ" {
		t.Fatalf("Thai supplier snapshot = %+v", created)
	}
	lines := created["lines"].([]any)
	firstLine := lines[0].(map[string]any)
	if len(lines) != 2 || firstLine["description"] != "เวิร์กช็อปวางแผน" || firstLine["quantity"] != "2" ||
		firstLine["unit_price"] != "500.00" || firstLine["subtotal"] != "1000.00" || firstLine["vat"] != "70.00" || firstLine["gross"] != "1070.00" {
		t.Fatalf("purchase line snapshots = %+v", lines)
	}
	totals := created["totals"].(map[string]any)
	if totals["subtotal"] != "1100.00" || totals["discount"] != "10.00" || totals["taxable_base"] != "1090.00" ||
		totals["vat"] != "70.00" || totals["gross"] != "1160.00" || totals["withholding"] != "32.70" ||
		totals["net"] != "1127.30" || totals["currency"] != "THB" {
		t.Fatalf("purchase totals = %+v", totals)
	}
	if len(created["receipts"].([]any)) != 0 {
		t.Fatalf("new draft has receipts: %+v", created["receipts"])
	}
	actions := created["next_actions"].([]any)
	if len(actions) != 2 {
		t.Fatalf("draft actions = %+v", actions)
	}
	action := actions[0].(map[string]any)
	if action["action"] != "update" || action["method"] != http.MethodPatch || action["href"] != "/api/v1/purchase-orders/exp-test-001" || action["expected_version"] != float64(1) {
		t.Fatalf("draft update action = %+v", action)
	}
	action = actions[1].(map[string]any)
	if action["action"] != "issue" || action["method"] != http.MethodPost || action["href"] != "/api/v1/purchase-orders/exp-test-001/issue" || action["expected_version"] != float64(1) {
		t.Fatalf("draft issue action = %+v", action)
	}

	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders", "preparer-token", "purchase-create-1", purchaseInput)
	if response.Code != http.StatusCreated || !reflect.DeepEqual(purchaseFrom(t, body), created) {
		t.Fatalf("original create replay = %d %s", response.Code, response.Body.String())
	}
	conflicting := strings.Replace(purchaseInput, `"reference":"PO-REF-042"`, `"reference":"PO-REF-CHANGED"`, 1)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders", "preparer-token", "purchase-create-1", conflicting)
	if response.Code != http.StatusConflict || errorFrom(t, body)["code"] != "conflict" {
		t.Fatalf("create idempotency conflict = %d %s", response.Code, response.Body.String())
	}

	updateInput := purchaseUpdateInput(purchaseInput, 1)
	updateInput = strings.Replace(updateInput, `"reference":"PO-REF-042"`, `"reference":"PO-REF-UPDATED"`, 1)
	updateInput = strings.Replace(updateInput, `"quantity":"2"`, `"quantity":"1.5"`, 1)
	response, body = apiRequest(t, handler, http.MethodPatch, "/api/v1/purchase-orders/exp-test-001", "preparer-token", "purchase-update-1", updateInput)
	updated := purchaseFrom(t, body)
	if response.Code != http.StatusOK || updated["version"] != float64(2) || updated["reference"] != "PO-REF-UPDATED" {
		t.Fatalf("update = %d %s", response.Code, response.Body.String())
	}
	updatedTotals := updated["totals"].(map[string]any)
	if updated["lines"].([]any)[0].(map[string]any)["quantity"] != "1.5" || updatedTotals["gross"] != "892.50" ||
		updatedTotals["withholding"] != "25.20" || updatedTotals["net"] != "867.30" {
		t.Fatalf("updated decimal totals = %+v", updated)
	}
	response, body = apiRequest(t, handler, http.MethodPatch, "/api/v1/purchase-orders/exp-test-001", "preparer-token", "purchase-update-1", updateInput)
	if response.Code != http.StatusOK || !reflect.DeepEqual(purchaseFrom(t, body), updated) {
		t.Fatalf("original update replay = %d %s", response.Code, response.Body.String())
	}
	conflictingUpdate := strings.Replace(updateInput, `"remarks":"Fictional purchase"`, `"remarks":"Changed update replay"`, 1)
	response, body = apiRequest(t, handler, http.MethodPatch, "/api/v1/purchase-orders/exp-test-001", "preparer-token", "purchase-update-1", conflictingUpdate)
	if response.Code != http.StatusConflict || errorFrom(t, body)["code"] != "conflict" {
		t.Fatalf("update idempotency conflict = %d %s", response.Code, response.Body.String())
	}

	response, body = apiRequest(t, handler, http.MethodPatch, "/api/v1/purchase-orders/exp-test-001", "preparer-token", "purchase-stale-1", purchaseUpdateInput(purchaseInput, 1))
	detail := errorFrom(t, body)
	if response.Code != http.StatusConflict || detail["code"] != "conflict" || detail["current_status"] != "draft" || detail["current_version"] != float64(2) {
		t.Fatalf("stale update = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/exp-test-001", "approver-token", "", "")
	fetched := purchaseFrom(t, body)
	if response.Code != http.StatusOK || fetched["version"] != float64(2) || fetched["reference"] != "PO-REF-UPDATED" || len(fetched["next_actions"].([]any)) != 0 {
		t.Fatalf("approver get = %d %s", response.Code, response.Body.String())
	}
}

func TestHTTPPurchaseListFiltersTotalsAndPagination(t *testing.T) {
	handler := testServer(t)
	second := strings.NewReplacer(
		`"supplier_id":"sup-001"`, `"supplier_id":"sup-002"`,
		`"legal_name":"บริษัท จำลอง จำกัด"`, `"legal_name":"Fictional Secondary Supplier"`,
		`"document_date":"2026-11-14"`, `"document_date":"2026-11-13"`,
		`"due_date":"2026-11-20"`, `"due_date":"2026-11-19"`,
		`"project":"Office"`, `"project":"Warehouse"`,
		`"reference":"PO-REF-042"`, `"reference":"PO-REF-100"`,
		`"quantity":"2"`, `"quantity":"1"`,
	).Replace(purchaseInput)
	third := strings.NewReplacer(
		`"document_date":"2026-11-14"`, `"document_date":"2026-11-12"`,
		`"due_date":"2026-11-20"`, `"due_date":"2026-11-18"`,
		`"reference":"PO-REF-042"`, `"reference":"PO-REF-200"`,
		`"unit_price":"500.00"`, `"unit_price":"1000.00"`,
	).Replace(purchaseInput)
	ids := make([]string, 0, 3)
	for i, input := range []string{purchaseInput, second, third} {
		response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders", "preparer-token", fmt.Sprintf("purchase-list-%d", i), input)
		if response.Code != http.StatusCreated {
			t.Fatalf("create list fixture %d = %d %s", i, response.Code, response.Body.String())
		}
		ids = append(ids, purchaseFrom(t, body)["id"].(string))
	}

	filter := "status=draft&q=PO-REF&party=sup-001&project=Office&from=2026-11-12&to=2026-11-14&sort=document_date_asc&page_size=1"
	response, body := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders?"+filter+"&page=1", "preparer-token", "", "")
	orders := body["purchase_orders"].([]any)
	if response.Code != http.StatusOK || body["count"] != float64(1) || body["total"] != float64(2) || body["page"] != float64(1) ||
		body["page_size"] != float64(1) || body["total_pages"] != float64(2) || body["sort"] != "document_date_asc" ||
		len(orders) != 1 || orders[0].(map[string]any)["id"] != ids[2] {
		t.Fatalf("first filtered page = %d %s", response.Code, response.Body.String())
	}
	totals := body["totals"].(map[string]any)
	if totals["count"] != float64(2) || totals["subtotal"] != "3200.00" || totals["discount"] != "20.00" ||
		totals["taxable_base"] != "3180.00" || totals["vat"] != "210.00" || totals["gross"] != "3390.00" ||
		totals["withholding"] != "95.40" || totals["net"] != "3294.60" || totals["currency"] != "THB" {
		t.Fatalf("filtered purchase totals = %+v", totals)
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders?"+filter+"&page=2", "preparer-token", "", "")
	orders = body["purchase_orders"].([]any)
	if response.Code != http.StatusOK || body["total"] != float64(2) || body["page"] != float64(2) || len(orders) != 1 ||
		orders[0].(map[string]any)["id"] != ids[0] || !reflect.DeepEqual(body["totals"], totals) {
		t.Fatalf("second filtered page or totals = %d %s", response.Code, response.Body.String())
	}
	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders", "other-token", "", "")
	if response.Code != http.StatusOK || body["total"] != float64(0) || len(body["purchase_orders"].([]any)) != 0 || body["totals"].(map[string]any)["count"] != float64(0) {
		t.Fatalf("cross-company list = %d %s", response.Code, response.Body.String())
	}

	for _, test := range []struct {
		query, field string
	}{
		{"status=unknown", "status"},
		{"sort=unknown", "sort"},
		{"page=0", "page"},
		{"page_size=101", "page_size"},
		{"from=14-11-2026", "from"},
		{"to=2026-11-01&from=2026-11-14", "from"},
	} {
		response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders?"+test.query, "preparer-token", "", "")
		if response.Code != http.StatusBadRequest || errorFrom(t, body)["code"] != "validation_failed" || errorFrom(t, body)["field"] != test.field {
			t.Fatalf("filter %s = %d %s", test.query, response.Code, response.Body.String())
		}
	}
}

func TestHTTPPurchaseValidationAuthorizationAndRouting(t *testing.T) {
	handler := testServer(t)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders", "preparer-token", "purchase-auth-original", purchaseInput)
	created := purchaseFrom(t, body)
	id := created["id"].(string)

	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders", "other-token", "purchase-auth-original", purchaseInput)
	other := purchaseFrom(t, body)
	if response.Code != http.StatusCreated || other["company_id"] != "company-other" || other["id"] == id {
		t.Fatalf("company-scoped idempotency = %d %s", response.Code, response.Body.String())
	}
	for _, test := range []struct {
		method, path, token, body string
		status                    int
		code                      string
	}{
		{http.MethodGet, "/api/v1/purchase-orders", "", "", http.StatusUnauthorized, "authentication_required"},
		{http.MethodPost, "/api/v1/purchase-orders", "approver-token", purchaseInput, http.StatusForbidden, "permission_denied"},
		{http.MethodPatch, "/api/v1/purchase-orders/" + id, "approver-token", purchaseUpdateInput(purchaseInput, 1), http.StatusForbidden, "permission_denied"},
		{http.MethodGet, "/api/v1/purchase-orders/" + id, "other-token", "", http.StatusNotFound, "not_found"},
		{http.MethodPatch, "/api/v1/purchase-orders/" + id, "other-token", purchaseUpdateInput(purchaseInput, 1), http.StatusNotFound, "not_found"},
		{http.MethodGet, "/api/v1/purchase-orders/missing", "preparer-token", "", http.StatusNotFound, "not_found"},
		{http.MethodPut, "/api/v1/purchase-orders", "preparer-token", "", http.StatusMethodNotAllowed, "method_not_allowed"},
		{http.MethodPost, "/api/v1/purchase-orders/" + id, "preparer-token", "", http.StatusMethodNotAllowed, "method_not_allowed"},
		{http.MethodPost, "/api/v1/purchase-orders/" + id + "/ship", "preparer-token", `{}`, http.StatusNotFound, "not_found"},
		{http.MethodPost, "/api/v1/purchase-orders/" + id + "/receive", "preparer-token", `{}`, http.StatusNotFound, "not_found"},
	} {
		response, body = apiRequest(t, handler, test.method, test.path, test.token, "", test.body)
		if response.Code != test.status || errorFrom(t, body)["code"] != test.code {
			t.Fatalf("%s %s = %d %s", test.method, test.path, response.Code, response.Body.String())
		}
	}
	response, _ = apiRequest(t, handler, http.MethodPut, "/api/v1/purchase-orders", "preparer-token", "", "")
	if response.Header().Get("Allow") != "GET, POST" {
		t.Fatalf("collection Allow = %q", response.Header().Get("Allow"))
	}
	response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id, "preparer-token", "", "")
	if response.Header().Get("Allow") != "GET, PATCH" {
		t.Fatalf("item Allow = %q", response.Header().Get("Allow"))
	}

	malicious := strings.TrimSuffix(purchaseInput, "}") + `,"actor":{"role":"owner","company_id":"company-other"}}`
	numericMoney := strings.Replace(purchaseInput, `"unit_price":"500.00"`, `"unit_price":500.00`, 1)
	negativeQuantity := strings.Replace(purchaseInput, `"quantity":"2"`, `"quantity":"-1"`, 1)
	invalidDate := strings.Replace(purchaseInput, `"document_date":"2026-11-14"`, `"document_date":"14/11/2026"`, 1)
	for _, test := range []struct {
		name, input, code, field string
		lineIndex                any
	}{
		{"caller actor is not accepted", malicious, "invalid_json", "", nil},
		{"money must be a string", numericMoney, "validation_failed", "unit_price", float64(0)},
		{"line validation", negativeQuantity, "validation_failed", "quantity", float64(0)},
		{"date validation", invalidDate, "validation_failed", "document_date", nil},
	} {
		response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders", "preparer-token", "", test.input)
		detail := errorFrom(t, body)
		if response.Code != http.StatusBadRequest || detail["code"] != test.code ||
			(test.field != "" && detail["field"] != test.field) || (test.lineIndex != nil && detail["line_index"] != test.lineIndex) {
			t.Fatalf("%s = %d %s", test.name, response.Code, response.Body.String())
		}
	}
}

func TestHTTPPurchaseJSONTypeErrorMetadataForCreateAndUpdate(t *testing.T) {
	handler := testServer(t)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders", "preparer-token", "purchase-json-update-fixture", purchaseInput)
	if response.Code != http.StatusCreated {
		t.Fatalf("create update fixture = %d %s", response.Code, response.Body.String())
	}
	id := purchaseFrom(t, body)["id"].(string)
	for _, test := range []struct {
		name, input, field string
		lineIndex          int
	}{
		{"numeric quantity", strings.Replace(purchaseInput, `"quantity":"2"`, `"quantity":2`, 1), "quantity", 0},
		{"numeric unit price", strings.Replace(purchaseInput, `"unit_price":"500.00"`, `"unit_price":500.00`, 1), "unit_price", 0},
		{"numeric discount on second line", strings.Replace(purchaseInput, `"discount":"10.00"`, `"discount":10.00`, 1), "discount", 1},
		{"numeric VAT rate", strings.Replace(purchaseInput, `"vat_rate":"7"`, `"vat_rate":7`, 1), "vat_rate", 0},
		{"numeric withholding rate", strings.Replace(purchaseInput, `"withholding_rate":"3"`, `"withholding_rate":3`, 1), "withholding_rate", -1},
		{"numeric supplier name", strings.Replace(purchaseInput, `"legal_name":"บริษัท จำลอง จำกัด"`, `"legal_name":42`, 1), "supplier.legal_name", -1},
		{"numeric line description", strings.Replace(purchaseInput, `"description":"เวิร์กช็อปวางแผน"`, `"description":42`, 1), "description", 0},
		{"numeric buyer", strings.Replace(purchaseInput, `"buyer":"ฝ่ายจัดซื้อ"`, `"buyer":42`, 1), "buyer", -1},
	} {
		for _, operation := range []string{"create", "update"} {
			t.Run(test.name+"/"+operation, func(t *testing.T) {
				method, path, input := http.MethodPost, "/api/v1/purchase-orders", test.input
				if operation == "update" {
					method, path, input = http.MethodPatch, "/api/v1/purchase-orders/"+id, purchaseUpdateInput(test.input, 1)
				}
				response, body := apiRequest(t, handler, method, path, "preparer-token", "", input)
				detail := errorFrom(t, body)
				if response.Code != http.StatusBadRequest || detail["code"] != "validation_failed" || detail["field"] != test.field {
					t.Fatalf("type error = %d %s", response.Code, response.Body.String())
				}
				lineIndex, hasLineIndex := detail["line_index"]
				if test.lineIndex >= 0 && (!hasLineIndex || lineIndex != float64(test.lineIndex)) {
					t.Fatalf("line index = %+v, want %d: %+v", lineIndex, test.lineIndex, detail)
				}
				if test.lineIndex < 0 && hasLineIndex {
					t.Fatalf("top-level error has line index: %+v", detail)
				}
				wantMessage := test.field + ": invalid purchase order: must be a string"
				if test.lineIndex >= 0 {
					wantMessage = fmt.Sprintf("lines[%d].%s: invalid purchase order: must be a string", test.lineIndex, test.field)
				}
				if detail["message"] != wantMessage {
					t.Fatalf("message = %q, want %q", detail["message"], wantMessage)
				}
			})
		}
	}

	for _, test := range []struct {
		input, message string
	}{
		{`{"lines":[`, "invalid request JSON: unexpected EOF"},
		{purchaseInput + "\n{}", "request must contain exactly one JSON object"},
	} {
		for _, operation := range []string{"create", "update"} {
			method, path := http.MethodPost, "/api/v1/purchase-orders"
			if operation == "update" {
				method, path = http.MethodPatch, "/api/v1/purchase-orders/"+id
			}
			response, body = apiRequest(t, handler, method, path, "preparer-token", "", test.input)
			detail := errorFrom(t, body)
			_, hasField := detail["field"]
			_, hasLineIndex := detail["line_index"]
			if response.Code != http.StatusBadRequest || detail["code"] != "invalid_json" || hasField || hasLineIndex || detail["message"] != test.message {
				t.Fatalf("malformed %s = %d %s", operation, response.Code, response.Body.String())
			}
		}
	}
	unknownLineField := strings.Replace(purchaseInput, `"number":1,`, `"number":1,"unexpected":true,`, 1)
	response, body = apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders", "preparer-token", "", unknownLineField)
	if response.Code != http.StatusBadRequest || errorFrom(t, body)["code"] != "invalid_json" || !strings.Contains(errorFrom(t, body)["message"].(string), `unknown field "unexpected"`) {
		t.Fatalf("nested unknown field = %d %s", response.Code, response.Body.String())
	}
}

func TestHTTPPurchaseGetIncludesIssuedSnapshotsAndReceiptHistory(t *testing.T) {
	handler, purchases := testServerWithPurchases(t)
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders", "preparer-token", "purchase-receipt-create", purchaseInput)
	created := purchaseFrom(t, body)
	id := created["id"].(string)
	actor := party.Actor{UserID: "user-preparer", CompanyID: "company-test", Role: party.RolePreparer, AgentID: "agent-fixture"}
	issued, err := purchases.Issue(context.Background(), actor, id, 1, "PO-HTTP-001", "", "purchase-receipt-issue")
	if err != nil {
		t.Fatal(err)
	}
	quantity, err := money.ParseDecimal("0.75")
	if err != nil {
		t.Fatal(err)
	}
	_, err = purchases.Receive(context.Background(), actor, id, issued.Version, purchase.ReceiptInput{
		ID: "gr-http-001", ReceiptDate: time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC), Warehouse: "Bangkok", Note: "รับสินค้าบางส่วน",
		Lines: []purchase.GoodsReceiptLine{{LineNumber: 1, Quantity: quantity, Warehouse: "A-01"}},
	}, "purchase-receipt-receive")
	if err != nil {
		t.Fatal(err)
	}

	response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id, "approver-token", "", "")
	record := purchaseFrom(t, body)
	if response.Code != http.StatusOK || record["status"] != "issued" || record["version"] != float64(3) || record["number"] != "PO-HTTP-001" ||
		record["issued_by"] != "user-preparer" || record["issued_at"] != "2026-11-15T10:30:00Z" {
		t.Fatalf("issued purchase get = %d %s", response.Code, response.Body.String())
	}
	actions := record["next_actions"].([]any)
	if len(actions) != 2 || actions[0].(map[string]any)["action"] != "close" || actions[1].(map[string]any)["action"] != "void" ||
		actions[0].(map[string]any)["expected_version"] != float64(3) || actions[1].(map[string]any)["expected_version"] != float64(3) {
		t.Fatalf("approver issued actions = %+v", actions)
	}
	issuer := record["issuer"].(map[string]any)
	if issuer["legal_name"] != "Fictional Buyer Co." || issuer["output_language"] != "th" || issuer["include_signature"] != true || issuer["include_stamp"] != true {
		t.Fatalf("issuer snapshot = %+v", issuer)
	}
	if record["supplier"].(map[string]any)["address"] != "1 Fictional Road, Bangkok" || record["totals"].(map[string]any)["gross"] != "1160.00" ||
		record["lines"].([]any)[0].(map[string]any)["gross"] != "1070.00" {
		t.Fatalf("issued supplier/line/total snapshots = %+v", record)
	}
	receipts := record["receipts"].([]any)
	if len(receipts) != 1 {
		t.Fatalf("receipt history = %+v", receipts)
	}
	receipt := receipts[0].(map[string]any)
	receiptLines := receipt["lines"].([]any)
	if receipt["id"] != "gr-http-001" || receipt["purchase_order_id"] != id || receipt["company_id"] != "company-test" ||
		receipt["version"] != float64(1) || receipt["status"] != "received" || receipt["receipt_date"] != "2026-11-15" ||
		receipt["note"] != "รับสินค้าบางส่วน" || receipt["created_at"] != "2026-11-15T10:30:00Z" ||
		receipt["supplier"].(map[string]any)["legal_name"] != "บริษัท จำลอง จำกัด" || len(receiptLines) != 1 {
		t.Fatalf("goods receipt snapshot = %+v", receipt)
	}
	line := receiptLines[0].(map[string]any)
	if line["line_number"] != float64(1) || line["quantity"] != "0.75" || line["warehouse"] != "A-01" {
		t.Fatalf("goods receipt line = %+v", line)
	}
}
