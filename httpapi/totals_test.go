package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestApprovedTotalsUseEveryActiveListFilter(t *testing.T) {
	handler := testServer(t)
	fixtures := []struct {
		number, party, project string
		approve                bool
	}{
		{"FILTER-A", "sup-001", "Project X", true},
		{"FILTER-B", "sup-001", "Project X", false},
		{"FILTER-C", "sup-other", "Project Y", true},
	}
	ids := map[string]string{}
	for _, fixture := range fixtures {
		var input map[string]any
		if err := json.Unmarshal([]byte(expenseInput), &input); err != nil {
			t.Fatal(err)
		}
		input["supplier_document_number"] = fixture.number
		input["project"] = fixture.project
		input["supplier"].(map[string]any)["supplier_id"] = fixture.party
		encoded, _ := json.Marshal(input)
		response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "", string(encoded))
		if response.Code != http.StatusCreated {
			t.Fatal(response.Body.String())
		}
		id := expenseFrom(t, body)["id"].(string)
		ids[fixture.number] = id
		if fixture.approve {
			_, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/"+id+"/submit", "preparer-token", "", `{"expected_version":1}`)
			response, _ = apiRequest(t, handler, http.MethodPost, "/api/v1/expenses/"+id+"/approve", "approver-token", "", `{"expected_version":2}`)
			if response.Code != 200 {
				t.Fatal(response.Body.String())
			}
		}
	}
	for _, test := range []struct {
		query string
		count float64
	}{
		{"q=FILTER-C", 1},
		{"q=FILTER-B", 0},
		{"party=sup-001&project=Project+X", 1},
		{"party=sup-other&project=Project+Y", 1},
		{"party=sup-001&project=Project+X&status=draft", 0},
	} {
		_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/reports/approved-expenses?"+test.query, "preparer-token", "", "")
		if got := body["report"].(map[string]any)["count"]; got != test.count {
			t.Errorf("approved total for %s = %v, want %v", test.query, got, test.count)
		}
	}
	cookie := loginWeb(t, handler, "demo-preparer")
	page := webRequest(t, handler, http.MethodGet, "/expenses?party=sup-001&project=Project+X&status=draft", cookie, nil)
	if !strings.Contains(page.Body.String(), ids["FILTER-B"]) || strings.Contains(page.Body.String(), ids["FILTER-A"]) {
		t.Fatal("draft-filtered web list did not show the matching draft")
	}
	page = webRequest(t, handler, http.MethodGet, "/expenses?party=sup-001&project=Project+X", cookie, nil)
	if !strings.Contains(page.Body.String(), ids["FILTER-A"]) || strings.Contains(page.Body.String(), ids["FILTER-C"]) {
		t.Fatal("party/project-filtered web list did not show only the matching approved expense")
	}
	if strings.Contains(page.Body.String(), `class="summary"`) || strings.Contains(page.Body.String(), `class="metric"`) {
		t.Fatal("expense list still contains overview metric cards")
	}
}
