package accounting

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/payment"
)

var ErrPaymentPermission = errors.New("supplier payment permission denied")

type PaymentAllocationInput struct {
	ExpenseID            string
	Cash                 money.Money
	ConfirmedWithholding money.Money
	WithholdingReference string
}

type RecordPaymentInput struct {
	PaymentDate time.Time
	Method      string
	Reference   string
	Cash        money.Money
	Allocations []PaymentAllocationInput
}

type PaymentAuditEvent struct {
	ID          string
	CompanyID   string
	AggregateID string
	Action      string
	ActorUserID string
	AgentID     string
	RequestID   string
	Reason      string
	Before      PaymentMaterial
	After       PaymentMaterial
	OccurredAt  time.Time
}

type PaymentMaterial struct {
	Attachment       *MaterialAttachment         `json:"attachment,omitempty"`
	Status           string                      `json:"status"`
	Revision         uint64                      `json:"revision"`
	Kind             payment.Kind                `json:"kind"`
	Direction        payment.Direction           `json:"direction"`
	PaymentDate      string                      `json:"payment_date"`
	Method           string                      `json:"method"`
	PaymentAccountID string                      `json:"payment_account_id,omitempty"`
	Reference        string                      `json:"reference"`
	Cash             string                      `json:"cash"`
	CreatedBy        string                      `json:"created_by"`
	CreatedAt        string                      `json:"created_at"`
	Allocations      []PaymentMaterialAllocation `json:"allocations"`
	Reversal         *PaymentMaterialReversal    `json:"reversal,omitempty"`
}

type PaymentMaterialAllocation struct {
	ID                   string `json:"id"`
	DocumentID           string `json:"document_id"`
	AllocatedAt          string `json:"allocated_at"`
	Cash                 string `json:"cash"`
	ConfirmedWithholding string `json:"confirmed_withholding"`
	WithholdingReference string `json:"withholding_reference"`
}

type PaymentMaterialReversal struct {
	ID          string                      `json:"id"`
	ActorID     string                      `json:"actor_id"`
	ReversedAt  string                      `json:"reversed_at"`
	Reason      string                      `json:"reason"`
	Allocations []PaymentMaterialAllocation `json:"allocations"`
}

type Payable struct {
	ExpenseID              string
	DocumentNumber         string
	DocumentDate           time.Time
	SupplierID             string
	SupplierName           string
	Gross                  money.Money
	ExpectedWithholding    money.Money
	CashPaid               money.Money
	ConfirmedWithholding   money.Money
	OutstandingCash        money.Money
	OutstandingWithholding money.Money
	OutstandingTotal       money.Money
	Status                 payment.SettlementStatus
}

type PayableFilter struct {
	From            *time.Time
	To              *time.Time
	Party           string
	Status          *payment.SettlementStatus
	OutstandingOnly bool
	Sort            string
	Page            int
	PageSize        int
}

type PayableTotals struct {
	Count                  int
	Gross                  money.Money
	ExpectedWithholding    money.Money
	CashPaid               money.Money
	ConfirmedWithholding   money.Money
	OutstandingCash        money.Money
	OutstandingWithholding money.Money
	OutstandingTotal       money.Money
}

type PayablePage struct {
	Payables   []Payable
	Totals     PayableTotals
	Total      int
	Page       int
	PageSize   int
	TotalPages int
}

type PaymentStore interface {
	PaymentTarget(ctx context.Context, companyID, expenseID string) (payment.Target, error)
	Payment(ctx context.Context, companyID, id string) (payment.Payment, error)
	PaymentHistory(ctx context.Context, companyID, expenseID string) ([]payment.Payment, error)
	FindIdempotentPayment(ctx context.Context, companyID string, key Idempotency) (payment.Payment, bool, error)
	RecordPayment(ctx context.Context, record payment.Payment, targets []payment.Target, entry RegistryEntry, event PaymentAuditEvent, key Idempotency) (payment.Payment, error)
	ReversePayment(ctx context.Context, record payment.Payment, targets []payment.Target, entry RegistryEntry, event PaymentAuditEvent, key Idempotency) (payment.Payment, error)
	ListPayables(ctx context.Context, companyID string, filter PayableFilter) (PayablePage, error)
}

type Payments struct {
	store PaymentStore
	clock Clock
	ids   IDGenerator
}

func NewPayments(store PaymentStore, clock Clock, ids IDGenerator) *Payments {
	return &Payments{store: store, clock: clock, ids: ids}
}

func (s *Payments) RecordCash(ctx context.Context, actor party.Actor, input RecordPaymentInput, idempotencyKey string) (payment.Payment, error) {
	return s.record(ctx, actor, input, idempotencyKey, payment.KindCashPayment)
}

func (s *Payments) RecordWithholding(ctx context.Context, actor party.Actor, input RecordPaymentInput, idempotencyKey string) (payment.Payment, error) {
	return s.record(ctx, actor, input, idempotencyKey, payment.KindWithholdingSettlement)
}

func (s *Payments) record(ctx context.Context, actor party.Actor, input RecordPaymentInput, idempotencyKey string, kind payment.Kind) (payment.Payment, error) {
	if !actor.CanPay() {
		return payment.Payment{}, ErrPaymentPermission
	}
	action := "payment.record_cash"
	if kind == payment.KindWithholdingSettlement {
		action = "payment.record_withholding"
	}
	key := makeIdempotency(actor.CompanyID, idempotencyKey, action, input)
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
		Reference: input.Reference, Cash: input.Cash, IdempotencyKey: idempotencyKey,
		Allocations: make([]payment.AllocationInput, len(input.Allocations)),
	}
	targets := make([]payment.Target, len(input.Allocations))
	for i, allocation := range input.Allocations {
		target, err := s.store.PaymentTarget(ctx, actor.CompanyID, allocation.ExpenseID)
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
	var record payment.Payment
	if kind == payment.KindCashPayment {
		record, err = payment.New(id, domainInput, actor.UserID, now)
	} else {
		record, err = payment.NewWithholdingSettlement(id, domainInput, actor.UserID, now)
	}
	if err != nil {
		return payment.Payment{}, err
	}
	event, err := s.paymentAudit(actor, record, action, PaymentMaterial{}, PaymentMaterialFor(record), "", key.Key, now)
	if err != nil {
		return payment.Payment{}, err
	}
	return s.store.RecordPayment(ctx, record, targets, RegistryForPayment(record), event, key)
}

func (s *Payments) Reverse(ctx context.Context, actor party.Actor, paymentID, reason, idempotencyKey string) (payment.Payment, error) {
	if !actor.CanPay() {
		return payment.Payment{}, ErrPaymentPermission
	}
	key := makeIdempotency(actor.CompanyID, idempotencyKey, "payment.reverse", struct {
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
	if before.Direction == payment.DirectionIncoming {
		return payment.Payment{}, ErrNotFound
	}
	targets := make([]payment.Target, len(before.Allocations))
	for i, allocation := range before.Allocations {
		target, err := s.store.PaymentTarget(ctx, actor.CompanyID, allocation.Document.ID)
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
	event, err := s.paymentAudit(actor, record, "payment.reverse", PaymentMaterialFor(before), PaymentMaterialFor(record), reason, key.Key, now)
	if err != nil {
		return payment.Payment{}, err
	}
	return s.store.ReversePayment(ctx, record, targets, RegistryForPayment(record), event, key)
}

func (s *Payments) Get(ctx context.Context, actor party.Actor, id string) (payment.Payment, error) {
	if !actor.Authenticated() {
		return payment.Payment{}, ErrPaymentPermission
	}
	record, err := s.store.Payment(ctx, actor.CompanyID, id)
	if err != nil {
		return payment.Payment{}, err
	}
	if record.Direction == payment.DirectionIncoming {
		return payment.Payment{}, ErrNotFound
	}
	return record, nil
}

func (s *Payments) History(ctx context.Context, actor party.Actor, expenseID string) ([]payment.Payment, error) {
	if !actor.Authenticated() {
		return nil, ErrPaymentPermission
	}
	return s.store.PaymentHistory(ctx, actor.CompanyID, expenseID)
}

func (s *Payments) Payables(ctx context.Context, actor party.Actor, filter PayableFilter) (PayablePage, error) {
	if !actor.Authenticated() {
		return PayablePage{}, ErrPaymentPermission
	}
	filter.OutstandingOnly = false
	return s.store.ListPayables(ctx, actor.CompanyID, filter)
}

func (s *Payments) Outstanding(ctx context.Context, actor party.Actor, filter PayableFilter) (PayablePage, error) {
	if !actor.Authenticated() {
		return PayablePage{}, ErrPaymentPermission
	}
	filter.OutstandingOnly = true
	return s.store.ListPayables(ctx, actor.CompanyID, filter)
}

func (s *Payments) paymentAudit(actor party.Actor, record payment.Payment, action string, before, after PaymentMaterial, reason, requestID string, occurredAt time.Time) (PaymentAuditEvent, error) {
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

func RegistryForPayment(record payment.Payment) RegistryEntry {
	status, revision := "recorded", uint64(1)
	if record.Reversal != nil {
		status, revision = "reversed", 2
	}
	return RegistryEntry{
		ID: "registry-payment-" + record.ID, CompanyID: record.CompanyID, RecordType: "payment",
		RecordID: record.ID, DocumentNumber: record.Reference, Status: status,
		OccurredOn: record.PaymentDate, SourceRevision: revision,
	}
}

func PaymentMaterialFor(record payment.Payment) PaymentMaterial {
	status, revision := "recorded", uint64(1)
	material := PaymentMaterial{
		Status: status, Revision: revision, Kind: record.Kind, Direction: record.Direction,
		PaymentDate: record.PaymentDate.Format("2006-01-02"), Method: record.Method, PaymentAccountID: record.PaymentAccountID,
		Reference: record.Reference, Cash: record.Cash.String(), CreatedBy: record.CreatedBy, CreatedAt: timeStringForAudit(record.CreatedAt),
		Allocations: paymentMaterialAllocations(record.Allocations),
	}
	if record.Reversal != nil {
		material.Status, material.Revision = "reversed", 2
		material.Reversal = &PaymentMaterialReversal{
			ID: record.Reversal.ID, ActorID: record.Reversal.ActorID, ReversedAt: timeStringForAudit(record.Reversal.ReversedAt),
			Reason: record.Reversal.Reason, Allocations: paymentMaterialAllocations(record.Reversal.Allocations),
		}
	}
	return material
}

func paymentMaterialAllocations(allocations []payment.Allocation) []PaymentMaterialAllocation {
	result := make([]PaymentMaterialAllocation, len(allocations))
	for i, allocation := range allocations {
		result[i] = PaymentMaterialAllocation{
			ID: allocation.ID, DocumentID: allocation.Document.ID, AllocatedAt: timeStringForAudit(allocation.AllocatedAt),
			Cash: allocation.Cash.String(), ConfirmedWithholding: allocation.ConfirmedWithholding.String(),
			WithholdingReference: allocation.WithholdingReference,
		}
	}
	return result
}

func timeStringForAudit(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339Nano)
}

func clonePayment(record payment.Payment) payment.Payment {
	record.Allocations = append([]payment.Allocation(nil), record.Allocations...)
	if record.Reversal != nil {
		reversal := *record.Reversal
		reversal.Allocations = append([]payment.Allocation(nil), reversal.Allocations...)
		record.Reversal = &reversal
	}
	return record
}
