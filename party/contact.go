package party

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"time"
)

type ContactRole string

const (
	ContactRoleCustomer ContactRole = "customer"
	ContactRoleSupplier ContactRole = "supplier"
	ContactRoleBoth     ContactRole = "both"
)

type Contact struct {
	ID                  string
	CompanyID           string
	Role                ContactRole
	LegalName           string
	DisplayName         string
	TaxID               string
	Branch              string
	Address             string
	Email               string
	Phone               string
	DefaultPaymentTerms string
	CreatedAt           time.Time
	UpdatedAt           time.Time
	Version             uint64
}

func (c Contact) Normalize() Contact {
	c.ID = strings.TrimSpace(c.ID)
	c.CompanyID = strings.TrimSpace(c.CompanyID)
	c.Role = ContactRole(strings.TrimSpace(string(c.Role)))
	c.LegalName = strings.TrimSpace(c.LegalName)
	c.DisplayName = strings.TrimSpace(c.DisplayName)
	c.TaxID = strings.TrimSpace(c.TaxID)
	c.Branch = strings.TrimSpace(c.Branch)
	c.Address = strings.TrimSpace(c.Address)
	c.Email = strings.TrimSpace(c.Email)
	c.Phone = strings.TrimSpace(c.Phone)
	c.DefaultPaymentTerms = strings.TrimSpace(c.DefaultPaymentTerms)
	return c
}

func (c Contact) Validate() error {
	c = c.Normalize()
	invalid := func(field, format string, args ...any) error {
		return NewValidationError(field, fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...)))
	}
	if c.ID == "" {
		return invalid("id", "id is required")
	}
	if c.CompanyID == "" {
		return invalid("company_id", "company_id is required")
	}
	if c.Role != ContactRoleCustomer && c.Role != ContactRoleSupplier && c.Role != ContactRoleBoth {
		return invalid("role", "role must be customer, supplier, or both")
	}
	if c.LegalName == "" {
		return invalid("legal_name", "legal_name is required")
	}
	if c.Version == 0 {
		return invalid("version", "version must be positive")
	}
	if c.CreatedAt.IsZero() {
		return invalid("created_at", "created_at is required")
	}
	if c.UpdatedAt.IsZero() {
		return invalid("updated_at", "updated_at is required")
	}
	return nil
}

func NewContact(id string, actor Actor, input Contact, now time.Time) (Contact, error) {
	if !actor.CanPrepare() {
		return Contact{}, ErrPermission
	}
	contact := input.Normalize()
	contact.ID = strings.TrimSpace(id)
	contact.CompanyID = actor.CompanyID
	contact.CreatedAt = now.UTC()
	contact.UpdatedAt = contact.CreatedAt
	contact.Version = 1
	if err := contact.Validate(); err != nil {
		return Contact{}, err
	}
	return contact, nil
}

type ContactIdempotency struct {
	Key         string
	Fingerprint string
}

type ContactStore interface {
	ListContacts(ctx context.Context, companyID string) ([]Contact, error)
	CreateContact(ctx context.Context, contact Contact, key ContactIdempotency) (Contact, error)
}

type ContactClock interface {
	Now() time.Time
}

type ContactIDGenerator interface {
	NewID() (string, error)
}

type Contacts struct {
	store ContactStore
	clock ContactClock
	ids   ContactIDGenerator
}

func NewContacts(store ContactStore, clock ContactClock, ids ContactIDGenerator) *Contacts {
	return &Contacts{store: store, clock: clock, ids: ids}
}

func (s *Contacts) List(ctx context.Context, actor Actor) ([]Contact, error) {
	if !actor.Authenticated() {
		return nil, ErrPermission
	}
	return s.store.ListContacts(ctx, actor.CompanyID)
}

func (s *Contacts) Create(ctx context.Context, actor Actor, input Contact, idempotencyKey string) (Contact, error) {
	if !actor.CanPrepare() {
		return Contact{}, ErrPermission
	}
	key := ContactIdempotency{Key: strings.TrimSpace(idempotencyKey)}
	if key.Key != "" {
		digest := sha256.Sum256(fmt.Appendf(nil, "%s|contact.create|%#v", actor.CompanyID, input.Normalize()))
		key.Fingerprint = fmt.Sprintf("%x", digest)
	}
	id, err := s.ids.NewID()
	if err != nil {
		return Contact{}, fmt.Errorf("generate contact ID: %w", err)
	}
	contact, err := NewContact(id, actor, input, s.clock.Now())
	if err != nil {
		return Contact{}, err
	}
	return s.store.CreateContact(ctx, contact, key)
}
