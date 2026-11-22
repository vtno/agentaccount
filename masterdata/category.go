package masterdata

import (
	"context"
	"fmt"
	"strings"
	"time"

	"agentaccount/party"
)

type Category struct {
	ID               string
	CompanyID        string
	Name             string
	Code             string
	AccountMapping   string
	Active           bool
	MappingValidFrom time.Time
	MappingValidTo   time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
	Version          uint64
}

func (c Category) Normalize() Category {
	c.ID = strings.TrimSpace(c.ID)
	c.CompanyID = strings.TrimSpace(c.CompanyID)
	c.Name = strings.TrimSpace(c.Name)
	c.Code = strings.TrimSpace(c.Code)
	c.AccountMapping = strings.TrimSpace(c.AccountMapping)
	return c
}

func (c Category) Validate() error {
	c = c.Normalize()
	if err := validateIdentity(c.ID, c.CompanyID, c.Version, c.CreatedAt, c.UpdatedAt); err != nil {
		return err
	}
	if c.Name == "" {
		return invalid("name", "name is required")
	}
	if c.Code == "" {
		return invalid("code", "code is required")
	}
	if c.AccountMapping == "" && (!c.MappingValidFrom.IsZero() || !c.MappingValidTo.IsZero()) {
		return invalid("account_mapping", "account_mapping is required when effective dates are set")
	}
	if !c.MappingValidFrom.IsZero() && !c.MappingValidTo.IsZero() && c.MappingValidFrom.After(c.MappingValidTo) {
		return invalid("mapping_valid_to", "mapping_valid_to cannot be before mapping_valid_from")
	}
	return nil
}

func NewCategory(id string, actor party.Actor, input Category, now time.Time) (Category, error) {
	if !actor.CanPrepare() {
		return Category{}, party.ErrPermission
	}
	category := input.Normalize()
	category.ID = strings.TrimSpace(id)
	category.CompanyID = actor.CompanyID
	category.CreatedAt = now.UTC()
	category.UpdatedAt = category.CreatedAt
	category.Version = 1
	if err := category.Validate(); err != nil {
		return Category{}, err
	}
	return category, nil
}

type CategoryStore interface {
	ListCategories(ctx context.Context, companyID string) ([]Category, error)
	CreateCategory(ctx context.Context, category Category, key CreateIdempotency) (Category, error)
}

type Categories struct {
	store CategoryStore
	clock Clock
	ids   IDGenerator
}

func NewCategories(store CategoryStore, clock Clock, ids IDGenerator) *Categories {
	return &Categories{store: store, clock: clock, ids: ids}
}

func (s *Categories) List(ctx context.Context, actor party.Actor) ([]Category, error) {
	if !actor.Authenticated() {
		return nil, party.ErrPermission
	}
	return s.store.ListCategories(ctx, actor.CompanyID)
}

func (s *Categories) Create(ctx context.Context, actor party.Actor, input Category, idempotencyKey string) (Category, error) {
	if !actor.CanPrepare() {
		return Category{}, party.ErrPermission
	}
	key := createIdempotency(actor.CompanyID, "category.create", input.Normalize(), idempotencyKey)
	id, err := s.ids.NewID()
	if err != nil {
		return Category{}, fmt.Errorf("generate category ID: %w", err)
	}
	category, err := NewCategory(id, actor, input, s.clock.Now())
	if err != nil {
		return Category{}, err
	}
	return s.store.CreateCategory(ctx, category, key)
}
