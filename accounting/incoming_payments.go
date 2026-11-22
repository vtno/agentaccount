package accounting

import (
	"context"
	"fmt"
	"strings"
	"time"

	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/payment"
)

type IncomingPaymentAllocationInput struct {
	InvoiceID            string
	Cash                 money.Money
	ConfirmedWithholding money.Money
	WithholdingReference string
}

type RecordIncomingPaymentInput struct {
	PaymentDate      time.Time
	Method           string
	PaymentAccountID string
	Reference        string
	Cash             money.Money
	Allocations      []IncomingPaymentAllocationInput
}

type IncomingPaymentStore interface {
	IncomingPaymentTarget(ctx context.Context, companyID, invoiceID string) (payment.Target, error)
	IncomingPaymentSettlementTarget(ctx context.Context, companyID, invoiceID string) (payment.Target, error)
	Payment(ctx context.Context, companyID, id string) (payment.Payment, error)
	IncomingPaymentHistory(ctx context.Context, companyID, invoiceID string) ([]payment.Payment, error)
	FindIdempotentPayment(ctx context.Context, companyID string, key Idempotency) (payment.Payment, bool, error)
	RecordPayment(ctx context.Context, record payment.Payment, targets []payment.Target, entry RegistryEntry, event PaymentAuditEvent, key Idempotency) (payment.Payment, error)
	ReversePayment(ctx context.Context, record payment.Payment, targets []payment.Target, entry RegistryEntry, event PaymentAuditEvent, key Idempotency) (payment.Payment, error)
}

type IncomingPayments struct {
	store IncomingPaymentStore
	clock Clock
	ids   IDGenerator
}

func NewIncomingPayments(store IncomingPaymentStore, clock Clock, ids IDGenerator) *IncomingPayments {
	return &IncomingPayments{store: store, clock: clock, ids: ids}
}

func (s *IncomingPayments) Record(ctx context.Context, actor party.Actor, input RecordIncomingPaymentInput, idempotencyKey string) (payment.Payment, error) {
	if !actor.CanPay() {
		return payment.Payment{}, ErrPaymentPermission
	}
	key := makeIdempotency(actor.CompanyID, idempotencyKey, "payment.record_incoming", input)
	if replay, ok, err := s.store.FindIdempotentPayment(ctx, actor.CompanyID, key); err != nil || ok {
		return replay, err
	}
	now := s.clock.Now()
	id, err := s.ids.NewID()
	if err != nil {
		return payment.Payment{}, fmt.Errorf("generate payment ID: %w", err)
	}
	domainInput := payment.Input{
		CompanyID: actor.CompanyID, PaymentDate: input.PaymentDate, Method: input.Method,
		PaymentAccountID: input.PaymentAccountID, Reference: input.Reference, Cash: input.Cash,
		IdempotencyKey: idempotencyKey, Allocations: make([]payment.AllocationInput, len(input.Allocations)),
	}
	targets := make([]payment.Target, len(input.Allocations))
	for i, allocation := range input.Allocations {
		target, err := s.store.IncomingPaymentTarget(ctx, actor.CompanyID, allocation.InvoiceID)
		if err != nil {
			return payment.Payment{}, err
		}
		allocationID, err := s.ids.NewID()
		if err != nil {
			return payment.Payment{}, fmt.Errorf("generate allocation ID: %w", err)
		}
		targets[i] = target
		domainInput.Allocations[i] = payment.AllocationInput{
			ID: allocationID, AllocatedAt: now, Target: target, Cash: allocation.Cash,
			ConfirmedWithholding: allocation.ConfirmedWithholding, WithholdingReference: allocation.WithholdingReference,
		}
	}
	if replay, ok, err := s.store.FindIdempotentPayment(ctx, actor.CompanyID, key); err != nil || ok {
		return replay, err
	}
	record, err := payment.NewIncoming(id, domainInput, actor.UserID, now)
	if err != nil {
		return payment.Payment{}, err
	}
	event, err := s.audit(actor, record, "payment.record_incoming", PaymentMaterial{}, PaymentMaterialFor(record), "", key.Key, now)
	if err != nil {
		return payment.Payment{}, err
	}
	return s.store.RecordPayment(ctx, record, targets, RegistryForPayment(record), event, key)
}

func (s *IncomingPayments) PreviewAllocation(ctx context.Context, actor party.Actor, input IncomingPaymentAllocationInput) (payment.Balance, error) {
	if !actor.CanPay() {
		return payment.Balance{}, ErrPaymentPermission
	}
	target, err := s.store.IncomingPaymentSettlementTarget(ctx, actor.CompanyID, input.InvoiceID)
	if err != nil {
		return payment.Balance{}, err
	}
	return payment.Settlement(target, payment.Allocation{
		Document: target.Document, Cash: input.Cash, ConfirmedWithholding: input.ConfirmedWithholding,
		WithholdingReference: input.WithholdingReference,
	})
}

func (s *IncomingPayments) InvoiceBalance(ctx context.Context, actor party.Actor, invoiceID string) (payment.Balance, error) {
	if !actor.Authenticated() {
		return payment.Balance{}, ErrPaymentPermission
	}
	target, err := s.store.IncomingPaymentSettlementTarget(ctx, actor.CompanyID, invoiceID)
	if err != nil {
		return payment.Balance{}, err
	}
	return payment.Settlement(target)
}

func (s *IncomingPayments) Reverse(ctx context.Context, actor party.Actor, paymentID, reason, idempotencyKey string) (payment.Payment, error) {
	if !actor.CanPay() {
		return payment.Payment{}, ErrPaymentPermission
	}
	key := makeIdempotency(actor.CompanyID, idempotencyKey, "payment.reverse_incoming", struct {
		ID     string
		Reason string
	}{paymentID, strings.TrimSpace(reason)})
	if replay, ok, err := s.store.FindIdempotentPayment(ctx, actor.CompanyID, key); err != nil || ok {
		return replay, err
	}
	before, err := s.store.Payment(ctx, actor.CompanyID, paymentID)
	if err != nil {
		return payment.Payment{}, err
	}
	if before.Direction != payment.DirectionIncoming {
		return payment.Payment{}, fmt.Errorf("%w: payment must be incoming", payment.ErrInvalid)
	}
	targets := make([]payment.Target, len(before.Allocations))
	for i, allocation := range before.Allocations {
		target, err := s.store.IncomingPaymentSettlementTarget(ctx, actor.CompanyID, allocation.Document.ID)
		if err != nil {
			return payment.Payment{}, err
		}
		targets[i] = target
	}
	if replay, ok, err := s.store.FindIdempotentPayment(ctx, actor.CompanyID, key); err != nil || ok {
		return replay, err
	}
	now := s.clock.Now()
	reversalID, err := s.ids.NewID()
	if err != nil {
		return payment.Payment{}, fmt.Errorf("generate reversal ID: %w", err)
	}
	record := clonePayment(before)
	if _, err := record.Reverse(reversalID, actor.UserID, reason, now); err != nil {
		return payment.Payment{}, err
	}
	event, err := s.audit(actor, record, "payment.reverse_incoming", PaymentMaterialFor(before), PaymentMaterialFor(record), reason, key.Key, now)
	if err != nil {
		return payment.Payment{}, err
	}
	return s.store.ReversePayment(ctx, record, targets, RegistryForPayment(record), event, key)
}

func (s *IncomingPayments) Get(ctx context.Context, actor party.Actor, id string) (payment.Payment, error) {
	if !actor.Authenticated() {
		return payment.Payment{}, ErrPaymentPermission
	}
	record, err := s.store.Payment(ctx, actor.CompanyID, id)
	if err != nil {
		return payment.Payment{}, err
	}
	if record.Direction != payment.DirectionIncoming {
		return payment.Payment{}, ErrNotFound
	}
	return record, nil
}

func (s *IncomingPayments) History(ctx context.Context, actor party.Actor, invoiceID string) ([]payment.Payment, error) {
	if !actor.Authenticated() {
		return nil, ErrPaymentPermission
	}
	return s.store.IncomingPaymentHistory(ctx, actor.CompanyID, invoiceID)
}

func (s *IncomingPayments) audit(actor party.Actor, record payment.Payment, action string, before, after PaymentMaterial, reason, requestID string, occurredAt time.Time) (PaymentAuditEvent, error) {
	id, err := s.ids.NewID()
	if err != nil {
		return PaymentAuditEvent{}, fmt.Errorf("generate audit ID: %w", err)
	}
	userID, agentID := ActorContext(actor)
	return PaymentAuditEvent{
		ID: id, CompanyID: actor.CompanyID, AggregateID: record.ID, Action: action,
		ActorUserID: userID, AgentID: agentID, RequestID: requestID, Reason: reason,
		Before: before, After: after, OccurredAt: occurredAt,
	}, nil
}
