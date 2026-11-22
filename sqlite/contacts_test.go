package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"agentaccount/party"
)

type contactTestClock struct{}

func (contactTestClock) Now() time.Time { return testTime }

type contactTestIDs struct{ next int }

func (g *contactTestIDs) NewID() (string, error) {
	g.next++
	return fmt.Sprintf("contact-%03d", g.next), nil
}

func TestContactLifecycleOrderingAndCompanyIsolation(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	if err := store.CreateCompanyProfile(ctx, companyProfileFixture("company-b")); err != nil {
		t.Fatal(err)
	}
	service := party.NewContacts(store, contactTestClock{}, &contactTestIDs{})
	preparer := party.Actor{UserID: "preparer", CompanyID: "company-a", Role: party.RolePreparer}
	second, err := service.Create(ctx, preparer, party.Contact{
		Role: party.ContactRoleSupplier, LegalName: "บริษัท สมมุติ จำกัด", DisplayName: "Zulu Supplier",
		TaxID: "0105551111111", Branch: "00000", Address: "1 Fictional Road", Email: "supplier@example.test",
		Phone: "02-000-0000", DefaultPaymentTerms: "30 days",
	}, "contact-first")
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.Create(ctx, preparer, party.Contact{Role: party.ContactRoleCustomer, LegalName: "Alpha Customer Co.", DisplayName: "Alpha Customer"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == second.ID || first.CompanyID != "company-a" || first.Version != 1 || !first.CreatedAt.Equal(testTime) || !first.UpdatedAt.Equal(testTime) {
		t.Fatalf("created contacts = %+v, %+v", first, second)
	}
	contacts, err := service.List(ctx, party.Actor{UserID: "reader", CompanyID: "company-a", Role: party.RoleApprover})
	if err != nil || len(contacts) != 2 || contacts[0].ID != first.ID || contacts[1].ID != second.ID {
		t.Fatalf("ordered contacts = %+v, %v", contacts, err)
	}
	got := contacts[1]
	if got.Role != party.ContactRoleSupplier || got.LegalName != second.LegalName || got.TaxID != second.TaxID ||
		got.Branch != second.Branch || got.Address != second.Address || got.Email != second.Email || got.Phone != second.Phone ||
		got.DefaultPaymentTerms != second.DefaultPaymentTerms {
		t.Fatalf("round trip = %+v", got)
	}
	other, err := service.List(ctx, party.Actor{UserID: "other", CompanyID: "company-b", Role: party.RoleOwner})
	if err != nil || len(other) != 0 {
		t.Fatalf("cross-company contacts = %+v, %v", other, err)
	}
}

func TestContactConcurrentIdenticalCreateReplaysStoredResult(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "contacts.db")+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(8)
	store := &Store{db: db}
	if err := store.migrate(ctx); err != nil {
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	key := party.ContactIdempotency{Key: "concurrent-contact", Fingerprint: "same-contact-input"}
	const attempts = 8
	start := make(chan struct{})
	results := make(chan party.Contact, attempts)
	errs := make(chan error, attempts)
	var wait sync.WaitGroup
	for i := range attempts {
		contact, err := party.NewContact(fmt.Sprintf("contact-concurrent-%d", i), testPreparer, party.Contact{
			Role: party.ContactRoleBoth, LegalName: "Concurrent Fictional Partner",
		}, testTime)
		if err != nil {
			t.Fatal(err)
		}
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			created, err := store.CreateContact(ctx, contact, key)
			results <- created
			errs <- err
		}()
	}
	close(start)
	wait.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent identical create = %v", err)
		}
	}
	var originalID string
	for contact := range results {
		if originalID == "" {
			originalID = contact.ID
		}
		if contact.ID != originalID {
			t.Fatalf("concurrent replay IDs differ: %s and %s", originalID, contact.ID)
		}
	}
	var count int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM contacts`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("stored contacts = %d, %v", count, err)
	}
	changed := party.ContactIdempotency{Key: key.Key, Fingerprint: "changed-contact-input"}
	contact, err := party.NewContact("contact-changed", testPreparer, party.Contact{Role: party.ContactRoleBoth, LegalName: "Changed Partner"}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateContact(ctx, contact, changed); !errors.Is(err, party.ErrConflict) {
		t.Fatalf("changed payload replay = %v", err)
	}
}

func TestContactPersistenceRejectsDuplicateAndInvalidRecords(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	contact, err := party.NewContact("contact-duplicate", testPreparer, party.Contact{Role: party.ContactRoleBoth, LegalName: "Fictional Partner"}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateContact(ctx, contact, party.ContactIdempotency{}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateContact(ctx, contact, party.ContactIdempotency{}); !errors.Is(err, party.ErrConflict) {
		t.Fatalf("duplicate contact = %v", err)
	}
	invalid := contact
	invalid.ID = "contact-invalid"
	invalid.Role = "vendor"
	if _, err := store.CreateContact(ctx, invalid, party.ContactIdempotency{}); !errors.Is(err, party.ErrInvalid) {
		t.Fatalf("invalid contact = %v", err)
	}
	contacts, err := store.ListContacts(ctx, contact.CompanyID)
	if err != nil || len(contacts) != 1 {
		t.Fatalf("contacts after rejected writes = %+v, %v", contacts, err)
	}
}
