package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"agentaccount/masterdata"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/tax"
)

func TestMasterDataRoundTripOrderingAndCompanyIsolation(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	preparer := party.Actor{UserID: "preparer", CompanyID: "company-a", Role: party.RolePreparer}
	otherPreparer := party.Actor{UserID: "other", CompanyID: "company-b", Role: party.RoleOwner}

	item, err := masterdata.NewItem("item-a", preparer, masterdata.Item{
		Description: "Advisory Service", Unit: "hour", DefaultSellPrice: money.THB(125055),
		DefaultPurchasePrice: money.THB(90001), DefaultVATTreatment: tax.VATIncluded, StockTracked: true,
	}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateItem(ctx, item, masterdata.CreateIdempotency{}); err != nil {
		t.Fatal(err)
	}
	items, err := store.ListItems(ctx, "company-a")
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %+v, %v", items, err)
	}
	if items[0].DefaultSellPrice.Satang() != 125055 || items[0].DefaultPurchasePrice.Satang() != 90001 ||
		items[0].DefaultVATTreatment != tax.VATIncluded || !items[0].StockTracked || items[0].Unit != "hour" {
		t.Fatalf("item round trip = %+v", items[0])
	}

	for _, input := range []masterdata.Project{{Name: "Zulu Project", Code: "Z", Active: false}, {Name: "Alpha Project", Code: "A", Active: true}} {
		project, err := masterdata.NewProject("project-"+input.Code, preparer, input, testTime)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.CreateProject(ctx, project, masterdata.CreateIdempotency{}); err != nil {
			t.Fatal(err)
		}
	}
	projects, err := store.ListProjects(ctx, "company-a")
	if err != nil || len(projects) != 2 || projects[0].Code != "A" || projects[1].Code != "Z" || !projects[0].Active || projects[1].Active {
		t.Fatalf("ordered projects = %+v, %v", projects, err)
	}

	validFrom := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	validTo := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	category, err := masterdata.NewCategory("category-a", preparer, masterdata.Category{
		Name: "Software", Code: "SW", AccountMapping: "5200", Active: true,
		MappingValidFrom: validFrom, MappingValidTo: validTo,
	}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateCategory(ctx, category, masterdata.CreateIdempotency{}); err != nil {
		t.Fatal(err)
	}
	categories, err := store.ListCategories(ctx, "company-a")
	if err != nil || len(categories) != 1 || categories[0].AccountMapping != "5200" ||
		!categories[0].MappingValidFrom.Equal(validFrom) || !categories[0].MappingValidTo.Equal(validTo) {
		t.Fatalf("category round trip = %+v, %v", categories, err)
	}

	account, err := masterdata.NewPaymentAccount("account-a", preparer, masterdata.PaymentAccount{
		DisplayName: "Main Bank", MethodType: masterdata.PaymentMethodBank, BankDetails: "sensitive account number",
	}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreatePaymentAccount(ctx, account, masterdata.CreateIdempotency{}); err != nil {
		t.Fatal(err)
	}
	accounts, err := store.ListPaymentAccounts(ctx, "company-a")
	if err != nil || len(accounts) != 1 || accounts[0].MethodType != masterdata.PaymentMethodBank || accounts[0].BankDetails != "" {
		t.Fatalf("redacted accounts = %+v, %v", accounts, err)
	}
	var bankDetails string
	if err := store.db.QueryRow(`SELECT bank_details FROM payment_accounts WHERE company_id = 'company-a' AND id = 'account-a'`).Scan(&bankDetails); err != nil || bankDetails != account.BankDetails {
		t.Fatalf("stored bank details = %q, %v", bankDetails, err)
	}

	for _, check := range []func() (int, error){
		func() (int, error) { got, err := store.ListItems(ctx, otherPreparer.CompanyID); return len(got), err },
		func() (int, error) {
			got, err := store.ListProjects(ctx, otherPreparer.CompanyID)
			return len(got), err
		},
		func() (int, error) {
			got, err := store.ListCategories(ctx, otherPreparer.CompanyID)
			return len(got), err
		},
		func() (int, error) {
			got, err := store.ListPaymentAccounts(ctx, otherPreparer.CompanyID)
			return len(got), err
		},
	} {
		if count, err := check(); err != nil || count != 0 {
			t.Fatalf("cross-company records = %d, %v", count, err)
		}
	}
}

func TestMasterDataPersistenceRejectsInvalidAndDuplicateRecords(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	item, err := masterdata.NewItem("item-a", testPreparer, masterdata.Item{Description: "Service", DefaultVATTreatment: tax.VATNone}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateItem(ctx, item, masterdata.CreateIdempotency{}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateItem(ctx, item, masterdata.CreateIdempotency{}); !errors.Is(err, party.ErrConflict) {
		t.Fatalf("duplicate item = %v", err)
	}
	invalid := item
	invalid.ID, invalid.DefaultVATTreatment = "item-invalid", "unknown"
	if _, err := store.CreateItem(ctx, invalid, masterdata.CreateIdempotency{}); !errors.Is(err, party.ErrInvalid) {
		t.Fatalf("invalid item = %v", err)
	}
	items, err := store.ListItems(ctx, item.CompanyID)
	if err != nil || len(items) != 1 {
		t.Fatalf("items after rejected writes = %+v, %v", items, err)
	}
}
