package party

import (
	"context"
	"errors"
	"testing"
	"time"
)

type contactClock struct{ now time.Time }

func (c contactClock) Now() time.Time { return c.now }

type contactIDs struct {
	id  string
	err error
}

func (g contactIDs) NewID() (string, error) { return g.id, g.err }

type contactStoreFake struct {
	contacts []Contact
	created  Contact
}

func (f *contactStoreFake) ListContacts(_ context.Context, companyID string) ([]Contact, error) {
	var result []Contact
	for _, contact := range f.contacts {
		if contact.CompanyID == companyID {
			result = append(result, contact)
		}
	}
	return result, nil
}

func (f *contactStoreFake) CreateContact(_ context.Context, contact Contact, _ ContactIdempotency) (Contact, error) {
	f.created = contact
	f.contacts = append(f.contacts, contact)
	return contact, nil
}

func validContact() Contact {
	return Contact{
		ID: "contact-a", CompanyID: "company-a", Role: ContactRoleBoth, LegalName: "Fictional Partner Co.",
		DisplayName: "Fictional Partner", TaxID: "0105551111111", Branch: "00000", Address: "1 Fictional Road",
		Email: "partner@example.test", Phone: "02-000-0000", DefaultPaymentTerms: "30 days",
		CreatedAt: testContactTime, UpdatedAt: testContactTime, Version: 1,
	}
}

var testContactTime = time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)

func TestContactValidation(t *testing.T) {
	contact := validContact()
	contact.ID, contact.CompanyID, contact.LegalName, contact.DisplayName = " contact-a ", " company-a ", " Fictional Partner Co. ", " "
	contact = contact.Normalize()
	if contact.ID != "contact-a" || contact.CompanyID != "company-a" || contact.LegalName != "Fictional Partner Co." || contact.DisplayName != "" {
		t.Fatalf("normalized contact = %+v", contact)
	}
	if err := contact.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, field string
		change      func(*Contact)
	}{
		{name: "ID", field: "id", change: func(c *Contact) { c.ID = "" }},
		{name: "company", field: "company_id", change: func(c *Contact) { c.CompanyID = "" }},
		{name: "role", field: "role", change: func(c *Contact) { c.Role = "vendor" }},
		{name: "legal name", field: "legal_name", change: func(c *Contact) { c.LegalName = " " }},
		{name: "version", field: "version", change: func(c *Contact) { c.Version = 0 }},
		{name: "created", field: "created_at", change: func(c *Contact) { c.CreatedAt = time.Time{} }},
		{name: "updated", field: "updated_at", change: func(c *Contact) { c.UpdatedAt = time.Time{} }},
	} {
		t.Run(test.name, func(t *testing.T) {
			invalid := validContact()
			test.change(&invalid)
			err := invalid.Validate()
			var validation *ValidationError
			if !errors.Is(err, ErrInvalid) || !errors.As(err, &validation) || validation.Field != test.field {
				t.Fatalf("validation error = %v", err)
			}
		})
	}
}

func TestContactsListAndCreateAuthorization(t *testing.T) {
	ctx := context.Background()
	store := &contactStoreFake{}
	service := NewContacts(store, contactClock{now: testContactTime}, contactIDs{id: "generated-contact"})
	preparer := Actor{UserID: "preparer", CompanyID: "company-a", Role: RolePreparer}
	input := validContact()
	input.ID, input.CompanyID = "untrusted-id", "company-b"
	input.Version, input.CreatedAt, input.UpdatedAt = 99, testContactTime.Add(-time.Hour), testContactTime.Add(-time.Hour)
	created, err := service.Create(ctx, preparer, input, "")
	if err != nil {
		t.Fatal(err)
	}
	if created.ID != "generated-contact" || created.CompanyID != "company-a" || created.Version != 1 ||
		!created.CreatedAt.Equal(testContactTime) || !created.UpdatedAt.Equal(testContactTime) {
		t.Fatalf("created contact = %+v", created)
	}
	if got, err := service.List(ctx, Actor{UserID: "reader", CompanyID: "company-a", Role: RoleApprover}); err != nil || len(got) != 1 || got[0].ID != created.ID {
		t.Fatalf("member list = %+v, %v", got, err)
	}
	if _, err := service.List(ctx, Actor{}); !errors.Is(err, ErrPermission) {
		t.Fatalf("unauthenticated list = %v", err)
	}
	if _, err := service.Create(ctx, Actor{UserID: "approver", CompanyID: "company-a", Role: RoleApprover}, validContact(), ""); !errors.Is(err, ErrPermission) {
		t.Fatalf("approver create = %v", err)
	}
	if store.created.CompanyID != "company-a" {
		t.Fatalf("stored contact = %+v", store.created)
	}
}

func TestContactsCreateRejectsInvalidInputBeforePersistence(t *testing.T) {
	store := &contactStoreFake{}
	service := NewContacts(store, contactClock{now: testContactTime}, contactIDs{id: "generated-contact"})
	_, err := service.Create(context.Background(), Actor{UserID: "owner", CompanyID: "company-a", Role: RoleOwner}, Contact{Role: ContactRoleCustomer}, "")
	if !errors.Is(err, ErrInvalid) || store.created.ID != "" {
		t.Fatalf("invalid create = %v, stored = %+v", err, store.created)
	}
}
