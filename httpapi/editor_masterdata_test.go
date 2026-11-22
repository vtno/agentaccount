package httpapi_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func createEditorCategory(t *testing.T, handler http.Handler, name, code string, active bool) string {
	t.Helper()
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/categories", "preparer-token", "editor-category-"+code,
		fmt.Sprintf(`{"name":%q,"code":%q,"active":%t}`, name, code, active))
	if response.Code != http.StatusCreated {
		t.Fatalf("create editor category = %d %s", response.Code, response.Body.String())
	}
	return body["category"].(map[string]any)["id"].(string)
}

func createEditorProject(t *testing.T, handler http.Handler, name, code string, active bool) {
	t.Helper()
	response, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/projects", "preparer-token", "editor-project-"+code,
		fmt.Sprintf(`{"name":%q,"code":%q,"active":%t}`, name, code, active))
	if response.Code != http.StatusCreated {
		t.Fatalf("create editor project = %d %s", response.Code, response.Body.String())
	}
}

func createEditorSupplier(t *testing.T, handler http.Handler) string {
	t.Helper()
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/contacts", "preparer-token", "editor-supplier", `{
		"role":"supplier","legal_name":"Persisted Supplier Co.","tax_id":"0105557777777","branch":"00000","address":"77 Persisted Road"
	}`)
	if response.Code != http.StatusCreated {
		t.Fatalf("create editor supplier = %d %s", response.Code, response.Body.String())
	}
	return body["contact"].(map[string]any)["id"].(string)
}

func TestEditorMasterDataSelectionsPersistAndManualSupplierRemains(t *testing.T) {
	handler := testServer(t)
	categoryID := createEditorCategory(t, handler, "Travel", "TRAVEL", true)
	createEditorCategory(t, handler, "Archived", "ARCHIVED", false)
	createEditorProject(t, handler, "Launch", "LAUNCH", true)
	createEditorProject(t, handler, "Old Project", "OLD", false)
	contactID := createEditorSupplier(t, handler)
	cookie := loginWeb(t, handler, "demo-preparer")

	page := webRequest(t, handler, http.MethodGet, "/expenses/new", cookie, nil)
	body := page.Body.String()
	for _, expected := range []string{`value="` + categoryID + `"`, `value="Launch"`, `value="` + contactID + `"`, `id="select-supplier"`} {
		if !strings.Contains(body, expected) {
			t.Fatalf("expense editor missing %q: %s", expected, body)
		}
	}
	for _, unwanted := range []string{"ARCHIVED|Archived", `value="Old Project"`, `value="SOFTWARE|Software"`} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("expense editor rendered inactive or hardcoded option %q: %s", unwanted, body)
		}
	}
	form := url.Values{
		"csrf": {extractCSRF(t, body)}, "idempotency_key": {"editor-master-expense"}, "contact_id": {contactID},
		"document_date": {"2026-11-14"}, "supplier_document_number": {"MASTER-001"}, "project": {"Launch"}, "reference": {"KEEP-MANUAL"},
		"line_0_present": {"1"}, "line_0_number": {"1"}, "line_0_description": {"Train ticket"}, "line_0_category": {categoryID},
		"line_0_quantity": {"1"}, "line_0_unit": {"trip"}, "line_0_unit_price": {"100.00"}, "line_0_discount": {"0"},
		"line_0_vat_treatment": {"none"}, "line_0_vat_rate": {"0"}, "withholding_rate": {"0"},
	}
	selected := webRequest(t, handler, http.MethodPost, "/expenses/supplier/select", cookie, form)
	assertBodyContains(t, selected, `name="supplier_id" value="`+contactID+`"`, `name="supplier_name" value="Persisted Supplier Co."`,
		`name="supplier_tax_id" value="0105557777777"`, `name="supplier_address">77 Persisted Road</textarea>`, `name="reference" value="KEEP-MANUAL"`)
	form.Del("contact_id")
	form.Set("supplier_name", "Manual Supplier")
	form.Set("supplier_id", "manual-supplier")
	form.Set("supplier_tax_id", "0105558888888")
	manual := webRequest(t, handler, http.MethodPost, "/expenses/supplier/select", cookie, form)
	assertBodyContains(t, manual, "choose a saved supplier, or continue entering supplier details manually", `name="supplier_name" value="Manual Supplier"`)
	created := webRequest(t, handler, http.MethodPost, "/expenses", cookie, form)
	if created.Code != http.StatusSeeOther {
		t.Fatalf("manual/category/project expense create = %d %s", created.Code, created.Body.String())
	}
	_, saved := apiRequest(t, handler, http.MethodGet, "/api/v1/expenses/"+strings.TrimPrefix(created.Header().Get("Location"), "/expenses/"), "preparer-token", "", "")
	record := expenseFrom(t, saved)
	if record["project"] != "Launch" || record["supplier"].(map[string]any)["legal_name"] != "Manual Supplier" ||
		record["lines"].([]any)[0].(map[string]any)["category_code"] != "TRAVEL" {
		t.Fatalf("persisted expense master data = %+v", record)
	}
}

func TestPurchaseEditorMasterDataAndIssuedSnapshotIsolation(t *testing.T) {
	handler := testServer(t)
	servicesID := createEditorCategory(t, handler, "Services", "SERVICES", true)
	suppliesID := createEditorCategory(t, handler, "Supplies", "SUPPLIES", true)
	createEditorProject(t, handler, "Office", "OFFICE", true)
	contactID := createEditorSupplier(t, handler)
	cookie := loginWeb(t, handler, "demo-preparer")
	page := webRequest(t, handler, http.MethodGet, "/purchases/new", cookie, nil)
	form := validPurchaseEditorForm(extractCSRF(t, page.Body.String()))
	form.Set("line_0_category", servicesID)
	form.Set("line_1_category", suppliesID)
	form.Set("contact_id", contactID)
	selected := webRequest(t, handler, http.MethodPost, "/purchases/supplier/select", cookie, form)
	assertBodyContains(t, selected, `name="supplier_name" value="Persisted Supplier Co."`, `name="reference" value="PO-REF-042"`,
		`value="Office" selected`)
	created := webRequest(t, handler, http.MethodPost, "/purchases", cookie, form)
	if created.Code != http.StatusSeeOther {
		t.Fatalf("purchase create = %d %s", created.Code, created.Body.String())
	}
	id := strings.TrimPrefix(created.Header().Get("Location"), "/purchases/")
	response, body := apiRequest(t, handler, http.MethodPost, "/api/v1/purchase-orders/"+id+"/issue", "preparer-token", "editor-master-issue", `{"expected_version":1,"number":"PO-MASTER-001"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("issue = %d %s", response.Code, response.Body.String())
	}
	issued := purchaseFrom(t, body)
	form.Set("id", id)
	form.Set("version", "2")
	form.Set("supplier_name", "Unsaved Manual Change")
	applied := webRequest(t, handler, http.MethodPost, "/purchases/supplier/select", cookie, form)
	assertBodyContains(t, applied, "Current record: issued · version 2", `name="supplier_name" value="Persisted Supplier Co."`)
	_, current := apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+id, "preparer-token", "", "")
	record := purchaseFrom(t, current)
	if record["version"] != issued["version"] || record["supplier"].(map[string]any)["legal_name"] != issued["supplier"].(map[string]any)["legal_name"] ||
		record["number"] != "PO-MASTER-001" {
		t.Fatalf("supplier preview mutated issued snapshot: before=%+v after=%+v", issued, record)
	}
}

func TestEditorsRetainSavedLegacyMasterDataValues(t *testing.T) {
	handler := testServer(t)
	response, _ := apiRequest(t, handler, http.MethodPost, "/api/v1/expenses", "preparer-token", "legacy-editor", expenseInput)
	if response.Code != http.StatusCreated {
		t.Fatal(response.Body.String())
	}
	cookie := loginWeb(t, handler, "demo-preparer")
	editor := webRequest(t, handler, http.MethodGet, "/expenses/exp-test-001/edit", cookie, nil)
	assertBodyContains(t, editor, `value="legacy:U09GVFdBUkU:U29mdHdhcmU" selected>Software (SOFTWARE) (saved)</option>`, `value="Office" selected>Office (saved)</option>`)
}

func TestEditorCategoryIDsPreservePipesInCodesAndNames(t *testing.T) {
	handler := testServer(t)
	categoryID := createEditorCategory(t, handler, "Travel | International", "TRAVEL|AIR", true)
	cookie := loginWeb(t, handler, "demo-preparer")

	expensePage := webRequest(t, handler, http.MethodGet, "/expenses/new", cookie, nil)
	expenseForm := url.Values{
		"csrf": {extractCSRF(t, expensePage.Body.String())}, "idempotency_key": {"pipe-category-expense"},
		"line_0_present": {"1"}, "line_0_number": {"1"}, "line_0_description": {"Flight"}, "line_0_category": {categoryID},
		"line_0_quantity": {"1"}, "line_0_unit": {"trip"}, "line_0_unit_price": {"100"}, "line_0_discount": {"0"},
		"line_0_vat_treatment": {"none"}, "line_0_vat_rate": {"0"},
	}
	createdExpense := webRequest(t, handler, http.MethodPost, "/expenses", cookie, expenseForm)
	if createdExpense.Code != http.StatusSeeOther {
		t.Fatalf("pipe category expense create = %d %s", createdExpense.Code, createdExpense.Body.String())
	}
	expenseID := strings.TrimPrefix(createdExpense.Header().Get("Location"), "/expenses/")
	_, body := apiRequest(t, handler, http.MethodGet, "/api/v1/expenses/"+expenseID, "preparer-token", "", "")
	line := expenseFrom(t, body)["lines"].([]any)[0].(map[string]any)
	if line["category_code"] != "TRAVEL|AIR" || line["category_name"] != "Travel | International" {
		t.Fatalf("expense pipe category = %+v", line)
	}
	expenseEditor := webRequest(t, handler, http.MethodGet, "/expenses/"+expenseID+"/edit", cookie, nil)
	assertBodyContains(t, expenseEditor, `value="`+categoryID+`" selected>Travel | International (TRAVEL|AIR)</option>`)

	purchasePage := webRequest(t, handler, http.MethodGet, "/purchases/new", cookie, nil)
	purchaseForm := validPurchaseEditorForm(extractCSRF(t, purchasePage.Body.String()))
	purchaseForm.Set("line_0_category", categoryID)
	purchaseForm.Set("line_1_category", categoryID)
	createdPurchase := webRequest(t, handler, http.MethodPost, "/purchases", cookie, purchaseForm)
	if createdPurchase.Code != http.StatusSeeOther {
		t.Fatalf("pipe category purchase create = %d %s", createdPurchase.Code, createdPurchase.Body.String())
	}
	purchaseID := strings.TrimPrefix(createdPurchase.Header().Get("Location"), "/purchases/")
	_, body = apiRequest(t, handler, http.MethodGet, "/api/v1/purchase-orders/"+purchaseID, "preparer-token", "", "")
	for _, value := range purchaseFrom(t, body)["lines"].([]any) {
		line = value.(map[string]any)
		if line["category_code"] != "TRAVEL|AIR" || line["category_name"] != "Travel | International" {
			t.Fatalf("purchase pipe category = %+v", line)
		}
	}
	purchaseEditor := webRequest(t, handler, http.MethodGet, "/purchases/"+purchaseID+"/edit", cookie, nil)
	assertBodyContains(t, purchaseEditor, `value="`+categoryID+`" selected>Travel | International (TRAVEL|AIR)</option>`)
}
