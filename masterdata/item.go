package masterdata

import (
	"context"
	"fmt"
	"strings"
	"time"

	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/tax"
)

type Item struct {
	ID                   string
	CompanyID            string
	Description          string
	Unit                 string
	DefaultSellPrice     money.Money
	DefaultPurchasePrice money.Money
	DefaultVATTreatment  tax.VATTreatment
	StockTracked         bool
	CreatedAt            time.Time
	UpdatedAt            time.Time
	Version              uint64
}

func (i Item) Normalize() Item {
	i.ID = strings.TrimSpace(i.ID)
	i.CompanyID = strings.TrimSpace(i.CompanyID)
	i.Description = strings.TrimSpace(i.Description)
	i.Unit = strings.TrimSpace(i.Unit)
	i.DefaultVATTreatment = tax.VATTreatment(strings.TrimSpace(string(i.DefaultVATTreatment)))
	return i
}

func (i Item) Validate() error {
	i = i.Normalize()
	if err := validateIdentity(i.ID, i.CompanyID, i.Version, i.CreatedAt, i.UpdatedAt); err != nil {
		return err
	}
	if i.Description == "" {
		return invalid("description", "description is required")
	}
	if i.DefaultSellPrice < 0 {
		return invalid("default_sell_price", "default_sell_price cannot be negative")
	}
	if i.DefaultPurchasePrice < 0 {
		return invalid("default_purchase_price", "default_purchase_price cannot be negative")
	}
	if !i.DefaultVATTreatment.Valid() {
		return invalid("default_vat_treatment", "default_vat_treatment must be none, excluded, or included")
	}
	return nil
}

func NewItem(id string, actor party.Actor, input Item, now time.Time) (Item, error) {
	if !actor.CanPrepare() {
		return Item{}, party.ErrPermission
	}
	item := input.Normalize()
	item.ID = strings.TrimSpace(id)
	item.CompanyID = actor.CompanyID
	item.CreatedAt = now.UTC()
	item.UpdatedAt = item.CreatedAt
	item.Version = 1
	if err := item.Validate(); err != nil {
		return Item{}, err
	}
	return item, nil
}

type ItemStore interface {
	ListItems(ctx context.Context, companyID string) ([]Item, error)
	CreateItem(ctx context.Context, item Item, key CreateIdempotency) (Item, error)
}

type Items struct {
	store ItemStore
	clock Clock
	ids   IDGenerator
}

func NewItems(store ItemStore, clock Clock, ids IDGenerator) *Items {
	return &Items{store: store, clock: clock, ids: ids}
}

func (s *Items) List(ctx context.Context, actor party.Actor) ([]Item, error) {
	if !actor.Authenticated() {
		return nil, party.ErrPermission
	}
	return s.store.ListItems(ctx, actor.CompanyID)
}

func (s *Items) Create(ctx context.Context, actor party.Actor, input Item, idempotencyKey string) (Item, error) {
	if !actor.CanPrepare() {
		return Item{}, party.ErrPermission
	}
	key := createIdempotency(actor.CompanyID, "item.create", input.Normalize(), idempotencyKey)
	id, err := s.ids.NewID()
	if err != nil {
		return Item{}, fmt.Errorf("generate item ID: %w", err)
	}
	item, err := NewItem(id, actor, input, s.clock.Now())
	if err != nil {
		return Item{}, err
	}
	return s.store.CreateItem(ctx, item, key)
}
