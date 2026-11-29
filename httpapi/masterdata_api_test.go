package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agentaccount/httpapi"
	"agentaccount/masterdata"
	"agentaccount/party"
	"agentaccount/sqlite"
)

func TestRealHTTPMasterDataListCreateAndIdempotency(t *testing.T) {
	handler := testServer(t)
	tests := []struct {
		resource, key, input, result, list, id string
		check                                  func(*testing.T, map[string]any)
	}{
		{
			resource: "items", key: "item-create", result: "item", list: "items", id: "exp-test-001",
			input: `{"description":"Consulting","unit":"hour","default_sell_price":"1250.55","default_purchase_price":"900.01","default_vat_treatment":"included","stock_tracked":true}`,
			check: func(t *testing.T, record map[string]any) {
				if len(record) != 13 || record["default_sell_price"] != "1250.55" || record["default_purchase_price"] != "900.01" || record["default_vat_treatment"] != "included" || !record["stock_tracked"].(bool) {
					t.Fatalf("item = %+v", record)
				}
			},
		},
		{
			resource: "projects", key: "project-create", result: "project", list: "projects", id: "exp-test-004",
			input: `{"name":"Alpha Project","code":"ALPHA","active":true}`,
			check: func(t *testing.T, record map[string]any) {
				if len(record) != 10 || record["name"] != "Alpha Project" || record["code"] != "ALPHA" || !record["active"].(bool) {
					t.Fatalf("project = %+v", record)
				}
			},
		},
		{
			resource: "categories", key: "category-create", result: "category", list: "categories", id: "exp-test-007",
			input: `{"name":"Software","code":"SW","account_mapping":"5200","active":true,"mapping_valid_from":"2026-01-01","mapping_valid_to":"2026-12-31"}`,
			check: func(t *testing.T, record map[string]any) {
				if len(record) != 13 || record["account_mapping"] != "5200" || record["mapping_valid_from"] != "2026-01-01" || record["mapping_valid_to"] != "2026-12-31" {
					t.Fatalf("category = %+v", record)
				}
			},
		},
		{
			resource: "payment-accounts", key: "account-create", result: "payment_account", list: "payment_accounts", id: "exp-test-010",
			input: `{"display_name":"Main Bank","method_type":"bank","bank_details":"sensitive account 123-456-789"}`,
			check: func(t *testing.T, record map[string]any) {
				if len(record) != 9 || record["display_name"] != "Main Bank" || record["method_type"] != "bank" {
					t.Fatalf("payment account = %+v", record)
				}
				if _, present := record["bank_details"]; present || strings.Contains(fmt.Sprint(record), "123-456-789") {
					t.Fatalf("bank details exposed: %+v", record)
				}
			},
		},
	}
	for _, test := range tests {
		t.Run(test.resource, func(t *testing.T) {
			response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/"+test.resource, "preparer-token", test.key, test.input)
			if response.Code != http.StatusCreated {
				t.Fatalf("create = %d %s", response.Code, response.Body.String())
			}
			record := body[test.result].(map[string]any)
			if record["id"] != test.id || record["company_id"] != "company-test" || record["version"] != float64(1) {
				t.Fatalf("identity = %+v", record)
			}
			prefix := map[string]string{"items": "item", "projects": "project", "categories": "category", "payment-accounts": "payment-account"}[test.resource]
			if record["web_url"] != "/"+test.resource+"#"+prefix+"-"+test.id || len(record["next_actions"].([]any)) != 0 {
				t.Fatalf("links/actions = %+v", record)
			}
			for _, field := range []string{"created_at", "updated_at"} {
				if _, err := time.Parse(time.RFC3339Nano, record[field].(string)); err != nil {
					t.Fatalf("%s = %q: %v", field, record[field], err)
				}
			}
			test.check(t, record)
			original := response.Body.String()
			response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/"+test.resource, "preparer-token", test.key, test.input)
			if response.Code != http.StatusCreated || response.Body.String() != original {
				t.Fatalf("replay = %d %s", response.Code, response.Body.String())
			}
			changedInput := strings.Replace(test.input, `"active":true`, `"active":false`, 1)
			if test.resource == "items" {
				changedInput = strings.Replace(test.input, "Consulting", "Changed", 1)
			}
			if test.resource == "payment-accounts" {
				changedInput = strings.Replace(test.input, "Main Bank", "Changed Bank", 1)
			}
			response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/"+test.resource, "preparer-token", test.key, changedInput)
			if response.Code != http.StatusConflict {
				t.Fatalf("changed replay = %d %s", response.Code, response.Body.String())
			}
			response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/"+test.resource, "approver-token", "", "")
			if response.Code != http.StatusOK || body["count"] != float64(1) || len(body[test.list].([]any)) != 1 {
				t.Fatalf("list = %d %+v", response.Code, body)
			}
			listed := body[test.list].([]any)[0].(map[string]any)
			test.check(t, listed)
			response, body = apiRequest(t, handler, http.MethodGet, "/api/v1/"+test.resource, "other-token", "", "")
			if response.Code != http.StatusOK || body["count"] != float64(0) || len(body[test.list].([]any)) != 0 {
				t.Fatalf("cross-company list = %d %+v", response.Code, body)
			}
		})
	}
}

func TestRealHTTPMasterDataValidationAuthorizationAndMethods(t *testing.T) {
	handler := testServer(t)
	for _, test := range []struct {
		name, resource, input, field string
	}{
		{name: "item price", resource: "items", input: `{"description":"Service","default_sell_price":"1.001","default_purchase_price":"0","default_vat_treatment":"none"}`, field: "default_sell_price"},
		{name: "item tax", resource: "items", input: `{"description":"Service","default_sell_price":"0","default_purchase_price":"0","default_vat_treatment":"vat"}`, field: "default_vat_treatment"},
		{name: "project name", resource: "projects", input: `{"name":" ","code":"A"}`, field: "name"},
		{name: "category code", resource: "categories", input: `{"name":"Software","code":" "}`, field: "code"},
		{name: "category date", resource: "categories", input: `{"name":"Software","code":"SW","mapping_valid_from":"01/01/2026"}`, field: "mapping_valid_from"},
		{name: "account method", resource: "payment-accounts", input: `{"display_name":"Card","method_type":"card"}`, field: "method_type"},
	} {
		t.Run(test.name, func(t *testing.T) {
			response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/"+test.resource, "preparer-token", "", test.input)
			if response.Code != http.StatusBadRequest || body["error"].(map[string]any)["field"] != test.field {
				t.Fatalf("validation = %d %+v", response.Code, body)
			}
		})
	}
	for _, resource := range []string{"items", "projects", "categories", "payment-accounts"} {
		response, _ := apiRequest(t, handler, http.MethodGet, "/api/v1/"+resource, "", "", "")
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("%s anonymous = %d", resource, response.Code)
		}
		validInput := map[string]string{
			"items":            `{"description":"Service","default_sell_price":"0","default_purchase_price":"0","default_vat_treatment":"none"}`,
			"projects":         `{"name":"Project","code":"P"}`,
			"categories":       `{"name":"Category","code":"C"}`,
			"payment-accounts": `{"display_name":"Cash","method_type":"cash"}`,
		}[resource]
		response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/"+resource, "approver-token", "", validInput)
		if response.Code != http.StatusForbidden {
			t.Fatalf("%s approver create = %d", resource, response.Code)
		}
		response, _ = apiRequest(t, handler, http.MethodPatch, "/api/v1/"+resource, "preparer-token", "", `{}`)
		if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != "GET, POST" {
			t.Fatalf("%s method = %d Allow=%q", resource, response.Code, response.Header().Get("Allow"))
		}
		response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/"+resource, "preparer-token", "", `{"company_id":"company-other"}`)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("%s company override = %d", resource, response.Code)
		}
	}
}

func TestRealHTTPConcurrentMasterDataCreateReplay(t *testing.T) {
	store, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "concurrent.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	actor := party.Actor{UserID: "concurrent-user", CompanyID: "concurrent-company", Role: party.RolePreparer}
	auth := httpapi.NewDemoAuth(map[string]party.Actor{"token": actor})
	ids := &atomicIDs{}
	server, err := httpapi.NewWithServices(httpapi.Services{Items: masterdata.NewItems(store, testClock{}, ids), Auth: auth})
	if err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	const attempts = 8
	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, attempts)
	var wait sync.WaitGroup
	for range attempts {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			request := httptest.NewRequest(http.MethodPost, "/api/v1/items", strings.NewReader(`{"description":"Concurrent Service","unit":"job","default_sell_price":"10.00","default_purchase_price":"5.00","default_vat_treatment":"none"}`))
			request.Header.Set("Authorization", "Bearer token")
			request.Header.Set("Idempotency-Key", "concurrent-item")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			responses <- response
		}()
	}
	close(start)
	wait.Wait()
	close(responses)
	var original string
	for response := range responses {
		if response.Code != http.StatusCreated {
			t.Fatalf("concurrent create = %d %s", response.Code, response.Body.String())
		}
		if original == "" {
			original = response.Body.String()
		}
		if response.Body.String() != original {
			t.Fatalf("concurrent responses differ: %s and %s", original, response.Body.String())
		}
	}
	response, body := apiRequest(t, handler, http.MethodGet, "/api/v1/items", "token", "", "")
	if response.Code != http.StatusOK || body["count"] != float64(1) {
		t.Fatalf("concurrent list = %d %+v", response.Code, body)
	}
}

type atomicIDs struct{ n atomic.Uint64 }

func (g *atomicIDs) NewID() (string, error) {
	return fmt.Sprintf("item-concurrent-%03d", g.n.Add(1)), nil
}
