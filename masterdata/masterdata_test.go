package masterdata

import (
	"context"
	"errors"
	"testing"
	"time"

	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/tax"
)

var testMasterDataTime = time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC)

type testClock struct{}

func (testClock) Now() time.Time { return testMasterDataTime }

type testIDs struct{ id string }

func (g testIDs) NewID() (string, error) { return g.id, nil }

type storeFake struct {
	items      []Item
	projects   []Project
	categories []Category
	accounts   []PaymentAccount
}

func (f *storeFake) ListItems(_ context.Context, companyID string) ([]Item, error) {
	return filter(f.items, companyID, func(item Item) string { return item.CompanyID }), nil
}
func (f *storeFake) CreateItem(_ context.Context, item Item, _ CreateIdempotency) (Item, error) {
	f.items = append(f.items, item)
	return item, nil
}
func (f *storeFake) ListProjects(_ context.Context, companyID string) ([]Project, error) {
	return filter(f.projects, companyID, func(project Project) string { return project.CompanyID }), nil
}
func (f *storeFake) CreateProject(_ context.Context, project Project, _ CreateIdempotency) (Project, error) {
	f.projects = append(f.projects, project)
	return project, nil
}
func (f *storeFake) ListCategories(_ context.Context, companyID string) ([]Category, error) {
	return filter(f.categories, companyID, func(category Category) string { return category.CompanyID }), nil
}
func (f *storeFake) CreateCategory(_ context.Context, category Category, _ CreateIdempotency) (Category, error) {
	f.categories = append(f.categories, category)
	return category, nil
}
func (f *storeFake) ListPaymentAccounts(_ context.Context, companyID string) ([]PaymentAccount, error) {
	return filter(f.accounts, companyID, func(account PaymentAccount) string { return account.CompanyID }), nil
}
func (f *storeFake) CreatePaymentAccount(_ context.Context, account PaymentAccount, _ CreateIdempotency) (PaymentAccount, error) {
	f.accounts = append(f.accounts, account)
	return account, nil
}

func filter[T any](records []T, companyID string, company func(T) string) []T {
	var result []T
	for _, record := range records {
		if company(record) == companyID {
			result = append(result, record)
		}
	}
	return result
}

func TestItemValidation(t *testing.T) {
	item := Item{
		ID: " item-a ", CompanyID: " company-a ", Description: " Consulting ", Unit: " hour ",
		DefaultSellPrice: money.THB(125055), DefaultPurchasePrice: money.THB(90001),
		DefaultVATTreatment: tax.VATExcluded, StockTracked: true,
		CreatedAt: testMasterDataTime, UpdatedAt: testMasterDataTime, Version: 1,
	}
	item = item.Normalize()
	if item.ID != "item-a" || item.CompanyID != "company-a" || item.Description != "Consulting" || item.Unit != "hour" {
		t.Fatalf("normalized item = %+v", item)
	}
	if err := item.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, field string
		change      func(*Item)
	}{
		{name: "description", field: "description", change: func(i *Item) { i.Description = " " }},
		{name: "sell price", field: "default_sell_price", change: func(i *Item) { i.DefaultSellPrice = -1 }},
		{name: "purchase price", field: "default_purchase_price", change: func(i *Item) { i.DefaultPurchasePrice = -1 }},
		{name: "tax", field: "default_vat_treatment", change: func(i *Item) { i.DefaultVATTreatment = "vat" }},
		{name: "version", field: "version", change: func(i *Item) { i.Version = 0 }},
	} {
		t.Run(test.name, func(t *testing.T) {
			invalidItem := item
			test.change(&invalidItem)
			assertValidationField(t, invalidItem.Validate(), test.field)
		})
	}
}

func TestProjectCategoryAndPaymentAccountValidation(t *testing.T) {
	project := Project{ID: "project-a", CompanyID: "company-a", Name: "Alpha", Code: "A", Active: true, CreatedAt: testMasterDataTime, UpdatedAt: testMasterDataTime, Version: 1}
	assertValidationField(t, Project{ID: "project-a", CompanyID: "company-a", Code: "A", CreatedAt: testMasterDataTime, UpdatedAt: testMasterDataTime, Version: 1}.Validate(), "name")
	if err := project.Validate(); err != nil {
		t.Fatal(err)
	}
	category := Category{ID: "category-a", CompanyID: "company-a", Name: "Software", Code: "SW", Active: true, CreatedAt: testMasterDataTime, UpdatedAt: testMasterDataTime, Version: 1}
	assertValidationField(t, Category{ID: "category-a", CompanyID: "company-a", Name: "Software", CreatedAt: testMasterDataTime, UpdatedAt: testMasterDataTime, Version: 1}.Validate(), "code")
	category.MappingValidFrom = testMasterDataTime
	assertValidationField(t, category.Validate(), "account_mapping")
	category.AccountMapping = "5200"
	category.MappingValidTo = category.MappingValidFrom.AddDate(0, 0, -1)
	assertValidationField(t, category.Validate(), "mapping_valid_to")
	account := PaymentAccount{ID: "account-a", CompanyID: "company-a", DisplayName: "Main", MethodType: PaymentMethodBank, CreatedAt: testMasterDataTime, UpdatedAt: testMasterDataTime, Version: 1}
	if err := account.Validate(); err != nil {
		t.Fatal(err)
	}
	account.MethodType = "card"
	assertValidationField(t, account.Validate(), "method_type")
}

func TestUseCasesAuthorizeAndSetRecordIdentity(t *testing.T) {
	ctx := context.Background()
	store := &storeFake{}
	preparer := party.Actor{UserID: "preparer", CompanyID: "company-a", Role: party.RolePreparer}
	reader := party.Actor{UserID: "reader", CompanyID: "company-a", Role: party.RoleApprover}
	items := NewItems(store, testClock{}, testIDs{id: "generated-item"})
	created, err := items.Create(ctx, preparer, Item{ID: "untrusted", CompanyID: "company-b", Description: "Service", DefaultVATTreatment: tax.VATNone, Version: 99}, "")
	if err != nil {
		t.Fatal(err)
	}
	if created.ID != "generated-item" || created.CompanyID != "company-a" || created.Version != 1 || !created.CreatedAt.Equal(testMasterDataTime) || !created.UpdatedAt.Equal(testMasterDataTime) {
		t.Fatalf("created item = %+v", created)
	}
	if got, err := items.List(ctx, reader); err != nil || len(got) != 1 || got[0].ID != created.ID {
		t.Fatalf("member items = %+v, %v", got, err)
	}
	if _, err := items.List(ctx, party.Actor{}); !errors.Is(err, party.ErrPermission) {
		t.Fatalf("unauthenticated list = %v", err)
	}
	if _, err := items.Create(ctx, reader, Item{}, ""); !errors.Is(err, party.ErrPermission) {
		t.Fatalf("approver create = %v", err)
	}
}

func TestPaymentAccountListRedactsBankDetails(t *testing.T) {
	ctx := context.Background()
	store := &storeFake{}
	accounts := NewPaymentAccounts(store, testClock{}, testIDs{id: "account-a"})
	preparer := party.Actor{UserID: "preparer", CompanyID: "company-a", Role: party.RolePreparer}
	created, err := accounts.Create(ctx, preparer, PaymentAccount{DisplayName: "Main Bank", MethodType: PaymentMethodBank, BankDetails: "sensitive account number"}, "")
	if err != nil || created.BankDetails == "" {
		t.Fatalf("created account = %+v, %v", created, err)
	}
	listed, err := accounts.List(ctx, party.Actor{UserID: "reader", CompanyID: "company-a", Role: party.RoleApprover})
	if err != nil || len(listed) != 1 || listed[0].BankDetails != "" {
		t.Fatalf("listed account = %+v, %v", listed, err)
	}
	if store.accounts[0].BankDetails != created.BankDetails {
		t.Fatal("list redaction mutated stored account")
	}
}

func assertValidationField(t *testing.T, err error, field string) {
	t.Helper()
	var validation *party.ValidationError
	if !errors.Is(err, party.ErrInvalid) || !errors.As(err, &validation) || validation.Field != field {
		t.Fatalf("validation error = %v, want field %s", err, field)
	}
}
