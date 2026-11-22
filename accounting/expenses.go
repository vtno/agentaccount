package accounting

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"agentaccount/expense"
	"agentaccount/party"
	"agentaccount/purchase"
)

type Clock interface {
	Now() time.Time
}

type IDGenerator interface {
	NewID() (string, error)
}

type ExpensePurchaseStore interface {
	Purchase(ctx context.Context, companyID, id string) (purchase.Order, error)
}

type Expenses struct {
	store     ExpenseStore
	purchases ExpensePurchaseStore
	clock     Clock
	ids       IDGenerator
}

func NewExpenses(store ExpenseStore, clock Clock, ids IDGenerator) *Expenses {
	return &Expenses{store: store, clock: clock, ids: ids}
}

func NewExpensesWithPurchase(store ExpenseStore, purchases ExpensePurchaseStore, clock Clock, ids IDGenerator) *Expenses {
	return &Expenses{store: store, purchases: purchases, clock: clock, ids: ids}
}

func (s *Expenses) Create(ctx context.Context, actor party.Actor, input expense.Draft, idempotencyKey string) (expense.Expense, error) {
	if !actor.CanPrepare() {
		return expense.Expense{}, expense.ErrPermission
	}
	idempotency := makeIdempotency(actor.CompanyID, idempotencyKey, "expense.create", input)
	if record, ok, err := s.replayed(ctx, actor.CompanyID, idempotency); err != nil || ok {
		return record, err
	}
	input, err := s.validatePurchaseLink(ctx, actor.CompanyID, input)
	if err != nil {
		return expense.Expense{}, err
	}
	id, err := s.ids.NewID()
	if err != nil {
		return expense.Expense{}, fmt.Errorf("generate expense ID: %w", err)
	}
	record, err := expense.New(id, actor, input, s.clock.Now())
	if err != nil {
		return expense.Expense{}, err
	}
	event, err := s.audit(actor, record, "expense.create", MaterialState{}, Material(record), "", idempotency.Key)
	if err != nil {
		return expense.Expense{}, err
	}
	return s.store.CreateExpense(ctx, record, RegistryFor(record), event, idempotency)
}

func (s *Expenses) Update(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, input expense.Draft, idempotencyKey string) (expense.Expense, error) {
	if !actor.CanPrepare() {
		return expense.Expense{}, expense.ErrPermission
	}
	idempotency := makeIdempotency(actor.CompanyID, idempotencyKey, "expense.update", struct {
		ID      string
		Version uint64
		Input   expense.Draft
	}{id, expectedVersion, input})
	if record, ok, err := s.replayed(ctx, actor.CompanyID, idempotency); err != nil || ok {
		return record, err
	}
	before, err := s.store.Expense(ctx, actor.CompanyID, id)
	if err != nil {
		return expense.Expense{}, err
	}
	input, err = s.validatePurchaseLink(ctx, actor.CompanyID, input)
	if err != nil {
		return expense.Expense{}, err
	}
	record := before.Clone()
	if err := record.Edit(actor, expectedVersion, input, s.clock.Now()); err != nil {
		return expense.Expense{}, err
	}
	event, err := s.audit(actor, record, "expense.update", Material(before), Material(record), "", idempotency.Key)
	if err != nil {
		return expense.Expense{}, err
	}
	return s.store.UpdateExpense(ctx, record, before.Version, RegistryFor(record), event, idempotency)
}

func (s *Expenses) LinkPurchase(ctx context.Context, actor party.Actor, expenseID string, expectedVersion uint64, purchaseOrderID, key string) (expense.Expense, error) {
	if !actor.CanPrepare() {
		return expense.Expense{}, expense.ErrPermission
	}
	purchaseOrderID = strings.TrimSpace(purchaseOrderID)
	idempotency := makeIdempotency(actor.CompanyID, key, "expense.link_purchase", struct {
		ID              string
		Version         uint64
		PurchaseOrderID string
	}{expenseID, expectedVersion, purchaseOrderID})
	if record, ok, err := s.replayed(ctx, actor.CompanyID, idempotency); err != nil || ok {
		return record, err
	}
	before, err := s.store.Expense(ctx, actor.CompanyID, expenseID)
	if err != nil {
		return expense.Expense{}, err
	}
	input := expense.Draft{
		Supplier: before.Supplier, PurchaseOrderID: purchaseOrderID, DocumentDate: before.DocumentDate,
		SupplierDocumentNumber: before.SupplierDocumentNumber, Project: before.Project, Reference: before.Reference,
		Remarks: before.Remarks, InternalNotes: before.InternalNotes, WithholdingRate: before.WithholdingRate, Lines: before.Clone().Lines,
	}
	input, err = s.validatePurchaseLink(ctx, actor.CompanyID, input)
	if err != nil {
		return expense.Expense{}, err
	}
	record := before.Clone()
	if err := record.Edit(actor, expectedVersion, input, s.clock.Now()); err != nil {
		return expense.Expense{}, err
	}
	event, err := s.audit(actor, record, "expense.link_purchase", Material(before), Material(record), "", idempotency.Key)
	if err != nil {
		return expense.Expense{}, err
	}
	return s.store.UpdateExpense(ctx, record, before.Version, RegistryFor(record), event, idempotency)
}

func (s *Expenses) Submit(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, idempotencyKey string) (expense.Expense, error) {
	return s.transition(ctx, actor, id, expectedVersion, "", idempotencyKey, "expense.submit", func(record *expense.Expense, now time.Time) error {
		return record.Submit(actor, expectedVersion, now)
	})
}

func (s *Expenses) Approve(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, idempotencyKey string) (expense.Expense, error) {
	return s.transition(ctx, actor, id, expectedVersion, "", idempotencyKey, "expense.approve", func(record *expense.Expense, now time.Time) error {
		return record.Approve(actor, expectedVersion, now)
	})
}

func (s *Expenses) Reject(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, reason, idempotencyKey string) (expense.Expense, error) {
	if strings.TrimSpace(reason) == "" {
		return expense.Expense{}, fmt.Errorf("%w: rejection reason is required", expense.ErrInvalid)
	}
	return s.transition(ctx, actor, id, expectedVersion, reason, idempotencyKey, "expense.reject", func(record *expense.Expense, now time.Time) error {
		return record.Reject(actor, expectedVersion, reason, now)
	})
}

func (s *Expenses) transition(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, reason, idempotencyKey, action string, change func(*expense.Expense, time.Time) error) (expense.Expense, error) {
	if !actor.Authenticated() {
		return expense.Expense{}, expense.ErrPermission
	}
	idempotency := makeIdempotency(actor.CompanyID, idempotencyKey, action, struct {
		ID      string
		Version uint64
		Reason  string
	}{id, expectedVersion, strings.TrimSpace(reason)})
	if record, ok, err := s.replayed(ctx, actor.CompanyID, idempotency); err != nil || ok {
		return record, err
	}
	before, err := s.store.Expense(ctx, actor.CompanyID, id)
	if err != nil {
		return expense.Expense{}, err
	}
	record := before.Clone()
	if err := change(&record, s.clock.Now()); err != nil {
		return expense.Expense{}, err
	}
	event, err := s.audit(actor, record, action, Material(before), Material(record), reason, idempotency.Key)
	if err != nil {
		return expense.Expense{}, err
	}
	return s.store.UpdateExpense(ctx, record, before.Version, RegistryFor(record), event, idempotency)
}

func (s *Expenses) Get(ctx context.Context, actor party.Actor, id string) (expense.Expense, error) {
	if !actor.Authenticated() {
		return expense.Expense{}, expense.ErrPermission
	}
	return s.store.Expense(ctx, actor.CompanyID, id)
}

func (s *Expenses) List(ctx context.Context, actor party.Actor, filter ExpenseFilter) (ExpensePage, error) {
	if !actor.Authenticated() {
		return ExpensePage{}, expense.ErrPermission
	}
	return s.store.ListExpenses(ctx, actor.CompanyID, filter)
}

func (s *Expenses) ForPurchase(ctx context.Context, actor party.Actor, purchaseOrderID string) ([]PurchaseExpense, error) {
	if !actor.Authenticated() {
		return nil, expense.ErrPermission
	}
	return s.store.ExpensesForPurchase(ctx, actor.CompanyID, purchaseOrderID)
}

func (s *Expenses) ApprovedTotal(ctx context.Context, actor party.Actor, filter ExpenseFilter) (ApprovedReport, error) {
	if !actor.Authenticated() {
		return ApprovedReport{}, expense.ErrPermission
	}
	return s.store.ApprovedTotal(ctx, actor.CompanyID, filter)
}

func (s *Expenses) Audit(ctx context.Context, actor party.Actor, id string) ([]AuditEvent, error) {
	if !actor.Authenticated() {
		return nil, expense.ErrPermission
	}
	if _, err := s.store.Expense(ctx, actor.CompanyID, id); err != nil {
		return nil, err
	}
	return s.store.AuditEvents(ctx, actor.CompanyID, id)
}

func (s *Expenses) validatePurchaseLink(ctx context.Context, companyID string, input expense.Draft) (expense.Draft, error) {
	input.PurchaseOrderID = strings.TrimSpace(input.PurchaseOrderID)
	if input.PurchaseOrderID == "" {
		return input, nil
	}
	invalid := func(message string) error {
		return expense.NewValidationError(-1, "purchase_order_id", fmt.Errorf("%w: %s", expense.ErrInvalid, message))
	}
	if s.purchases == nil {
		return expense.Draft{}, invalid("purchase order validation is unavailable")
	}
	order, err := s.purchases.Purchase(ctx, companyID, input.PurchaseOrderID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return expense.Draft{}, invalid("purchase order must be issued or closed")
		}
		return expense.Draft{}, err
	}
	if order.CompanyID != companyID || (order.Status != purchase.StatusIssued && order.Status != purchase.StatusClosed) {
		return expense.Draft{}, invalid("purchase order must be issued or closed")
	}
	if strings.TrimSpace(input.Supplier.SupplierID) == "" {
		input.Supplier = order.Supplier
		return input, nil
	}
	if strings.TrimSpace(input.Supplier.SupplierID) != strings.TrimSpace(order.Supplier.SupplierID) {
		return expense.Draft{}, invalid("supplier does not match purchase order")
	}
	return input, nil
}

func (s *Expenses) replayed(ctx context.Context, companyID string, idempotency Idempotency) (expense.Expense, bool, error) {
	if idempotency.Key == "" {
		return expense.Expense{}, false, nil
	}
	return s.store.FindIdempotent(ctx, companyID, idempotency)
}

func (s *Expenses) audit(actor party.Actor, record expense.Expense, action string, before, after MaterialState, reason, requestID string) (AuditEvent, error) {
	id, err := s.ids.NewID()
	if err != nil {
		return AuditEvent{}, fmt.Errorf("generate audit ID: %w", err)
	}
	userID, agentID := ActorContext(actor)
	return AuditEvent{
		ID: id, CompanyID: actor.CompanyID, AggregateType: "expense", AggregateID: record.ID,
		Action: action, ActorUserID: userID, AgentID: agentID, RequestID: requestID, Reason: reason,
		Before: before, After: after, OccurredAt: record.UpdatedAt,
	}, nil
}

func makeIdempotency(companyID, key, action string, input any) Idempotency {
	key = strings.TrimSpace(key)
	if key == "" {
		return Idempotency{}
	}
	digest := sha256.Sum256(fmt.Appendf(nil, "%s|%s|%#v", companyID, action, input))
	return Idempotency{Key: key, Fingerprint: fmt.Sprintf("%x", digest)}
}
