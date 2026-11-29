package masterdata

import (
	"context"
	"fmt"
	"strings"
	"time"

	"agentaccount/party"
)

type PaymentMethodType string

const (
	PaymentMethodCash  PaymentMethodType = "cash"
	PaymentMethodBank  PaymentMethodType = "bank"
	PaymentMethodOther PaymentMethodType = "other"
)

type PaymentAccount struct {
	ID          string
	CompanyID   string
	DisplayName string
	MethodType  PaymentMethodType
	BankDetails string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Version     uint64
}

func (p PaymentAccount) Normalize() PaymentAccount {
	p.ID = strings.TrimSpace(p.ID)
	p.CompanyID = strings.TrimSpace(p.CompanyID)
	p.DisplayName = strings.TrimSpace(p.DisplayName)
	p.MethodType = PaymentMethodType(strings.TrimSpace(string(p.MethodType)))
	p.BankDetails = strings.TrimSpace(p.BankDetails)
	return p
}

func (p PaymentAccount) Validate() error {
	p = p.Normalize()
	if err := validateIdentity(p.ID, p.CompanyID, p.Version, p.CreatedAt, p.UpdatedAt); err != nil {
		return err
	}
	if p.DisplayName == "" {
		return invalid("display_name", "display_name is required")
	}
	if p.MethodType != PaymentMethodCash && p.MethodType != PaymentMethodBank && p.MethodType != PaymentMethodOther {
		return invalid("method_type", "method_type must be cash, bank, or other")
	}
	return nil
}

func NewPaymentAccount(id string, actor party.Actor, input PaymentAccount, now time.Time) (PaymentAccount, error) {
	if !actor.CanPrepare() {
		return PaymentAccount{}, party.ErrPermission
	}
	account := input.Normalize()
	account.ID = strings.TrimSpace(id)
	account.CompanyID = actor.CompanyID
	account.CreatedAt = now.UTC()
	account.UpdatedAt = account.CreatedAt
	account.Version = 1
	if err := account.Validate(); err != nil {
		return PaymentAccount{}, err
	}
	return account, nil
}

type PaymentAccountStore interface {
	ListPaymentAccounts(ctx context.Context, companyID string) ([]PaymentAccount, error)
	CreatePaymentAccount(ctx context.Context, account PaymentAccount, key CreateIdempotency) (PaymentAccount, error)
}

type PaymentAccounts struct {
	store PaymentAccountStore
	clock Clock
	ids   IDGenerator
}

func NewPaymentAccounts(store PaymentAccountStore, clock Clock, ids IDGenerator) *PaymentAccounts {
	return &PaymentAccounts{store: store, clock: clock, ids: ids}
}

func (s *PaymentAccounts) List(ctx context.Context, actor party.Actor) ([]PaymentAccount, error) {
	if !actor.Authenticated() {
		return nil, party.ErrPermission
	}
	accounts, err := s.store.ListPaymentAccounts(ctx, actor.CompanyID)
	if err != nil {
		return nil, err
	}
	for i := range accounts {
		accounts[i].BankDetails = ""
	}
	return accounts, nil
}

func (s *PaymentAccounts) Create(ctx context.Context, actor party.Actor, input PaymentAccount, idempotencyKey string) (PaymentAccount, error) {
	if !actor.CanPrepare() {
		return PaymentAccount{}, party.ErrPermission
	}
	key := createIdempotency(actor.CompanyID, "payment_account.create", input.Normalize(), idempotencyKey)
	id, err := s.ids.NewID()
	if err != nil {
		return PaymentAccount{}, fmt.Errorf("generate payment account ID: %w", err)
	}
	account, err := NewPaymentAccount(id, actor, input, s.clock.Now())
	if err != nil {
		return PaymentAccount{}, err
	}
	return s.store.CreatePaymentAccount(ctx, account, key)
}
