package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/purchase"
	"agentaccount/tax"
)

type singlePurchaseStore struct {
	accounting.PurchaseStore
	record purchase.Order
}

func (s *singlePurchaseStore) Purchase(context.Context, string, string) (purchase.Order, error) {
	return s.record, nil
}

func TestPurchaseResponseNextActionsRejectAggregateOverflow(t *testing.T) {
	quantity, err := money.ParseDecimal("1")
	if err != nil {
		t.Fatal(err)
	}
	maximum := money.THB(9223372036854775807)
	overflow := purchase.Order{
		ID: "po-overflow", CompanyID: "company-test", Version: 1, Status: purchase.StatusDraft,
		Supplier: party.SupplierSnapshot{SupplierID: "sup-overflow", LegalName: "บริษัท จำลอง จำกัด"},
		Buyer:    "ฝ่ายจัดซื้อ", DocumentDate: time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC),
		Lines: []purchase.Line{
			{Number: 1, Description: "Maximum valid line A", Quantity: quantity, Unit: "job", UnitPrice: maximum, UnitPriceSet: true, VATTreatment: tax.VATNone, VATRateSet: true},
			{Number: 2, Description: "Maximum valid line B", Quantity: quantity, Unit: "job", UnitPrice: maximum, UnitPriceSet: true, VATTreatment: tax.VATNone, VATRateSet: true},
		},
	}
	store := &singlePurchaseStore{record: overflow}
	server := &Server{
		purchases: accounting.NewPurchases(store, nil, nil),
		auth: NewDemoAuth(map[string]party.Actor{
			"preparer-token": {UserID: "user-preparer", CompanyID: "company-test", Role: party.RolePreparer},
		}),
	}
	handler := server.Handler()
	get := func(id string) purchaseOrderJSON {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, "/api/v1/purchase-orders/"+id, nil)
		request.Header.Set("Authorization", "Bearer preparer-token")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("GET purchase order status = %d, body = %s", response.Code, response.Body.String())
		}
		var body struct {
			PurchaseOrder purchaseOrderJSON `json:"purchase_order"`
		}
		if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		return body.PurchaseOrder
	}

	actions := get(overflow.ID).NextActions
	if len(actions) != 1 || actions[0].Action != "update" {
		t.Fatalf("overflowing draft actions = %+v, want update only", actions)
	}

	normal := overflow
	normal.ID = "po-normal"
	normal.Lines = []purchase.Line{normal.Lines[0]}
	normal.Lines[0].UnitPrice = money.THB(10000)
	store.record = normal
	actions = get(normal.ID).NextActions
	if len(actions) != 2 || actions[0].Action != "update" || actions[1].Action != "issue" ||
		actions[1].Method != http.MethodPost || actions[1].Href != "/api/v1/purchase-orders/po-normal/issue" || actions[1].ExpectedVersion != 1 {
		t.Fatalf("normal issueable draft actions = %+v", actions)
	}
}
