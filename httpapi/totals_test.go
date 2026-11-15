package httpapi_test

import (
	"encoding/json"
	"net/http"
	"regexp"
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
		if fixture.approve {
			id := expenseFrom(t, body)["id"].(string)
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
	if metric := firstSummaryMetric(page.Body.String()); metric != "0.00" {
		t.Fatalf("draft-filtered web approved gross = %s", metric)
	}
	page = webRequest(t, handler, http.MethodGet, "/expenses?party=sup-001&project=Project+X", cookie, nil)
	if metric := firstSummaryMetric(page.Body.String()); metric != "1160.00" {
		t.Fatalf("party/project-filtered web approved gross = %s", metric)
	}
}

func firstSummaryMetric(html string) string {
	match := regexp.MustCompile(`<div class="metric">([^<]+)</div>`).FindStringSubmatch(html)
	if len(match) != 2 {
		return ""
	}
	return match[1]
}
