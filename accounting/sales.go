package accounting

import (
	"context"
	"fmt"

	"agentaccount/expense"
	"agentaccount/party"
	"agentaccount/sales"
)

type SalesStore interface {
	Sale(ctx context.Context, companyID, id string) (sales.Document, error)
	ListSales(ctx context.Context, companyID string, documentType *sales.Type) ([]sales.Document, error)
	FindIdempotentSale(ctx context.Context, companyID string, idempotency Idempotency) (sales.Document, bool, error)
	CreateSale(ctx context.Context, record sales.Document, entry RegistryEntry, event AuditEvent, idempotency Idempotency) (sales.Document, error)
	UpdateSale(ctx context.Context, record sales.Document, expectedVersion uint64, entry RegistryEntry, event AuditEvent, idempotency Idempotency) (sales.Document, error)
}

type Sales struct {
	store SalesStore
	clock Clock
	ids   IDGenerator
}

func NewSales(store SalesStore, clock Clock, ids IDGenerator) *Sales {
	return &Sales{store: store, clock: clock, ids: ids}
}

func (s *Sales) Create(ctx context.Context, actor party.Actor, input sales.Draft, idempotencyKey string) (sales.Document, error) {
	if !actor.CanPrepare() {
		return sales.Document{}, sales.ErrPermission
	}
	idempotency := makeIdempotency(actor.CompanyID, idempotencyKey, "sales.create", input)
	if idempotency.Key != "" {
		record, ok, err := s.store.FindIdempotentSale(ctx, actor.CompanyID, idempotency)
		if err != nil || ok {
			return record, err
		}
	}
	id, err := s.ids.NewID()
	if err != nil {
		return sales.Document{}, fmt.Errorf("generate sales document ID: %w", err)
	}
	record, err := sales.New(id, actor, input, s.clock.Now())
	if err != nil {
		return sales.Document{}, err
	}
	event, err := s.salesAudit(actor, record, "sales.create", idempotency.Key)
	if err != nil {
		return sales.Document{}, err
	}
	return s.store.CreateSale(ctx, record, SalesRegistryFor(record), event, idempotency)
}

func (s *Sales) Get(ctx context.Context, actor party.Actor, id string) (sales.Document, error) {
	if !actor.Authenticated() {
		return sales.Document{}, sales.ErrPermission
	}
	return s.store.Sale(ctx, actor.CompanyID, id)
}

func (s *Sales) List(ctx context.Context, actor party.Actor, documentType *sales.Type) ([]sales.Document, error) {
	if !actor.Authenticated() {
		return nil, sales.ErrPermission
	}
	if documentType != nil && !documentType.Valid() {
		return nil, sales.NewValidationError(-1, "type", fmt.Errorf("%w: type must be quotation or invoice", sales.ErrInvalid))
	}
	return s.store.ListSales(ctx, actor.CompanyID, documentType)
}

func (s *Sales) Update(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, input sales.Draft, idempotencyKey string) (sales.Document, error) {
	if !actor.CanPrepare() {
		return sales.Document{}, sales.ErrPermission
	}
	idempotency := makeIdempotency(actor.CompanyID, idempotencyKey, "sales.update", struct {
		ID      string
		Version uint64
		Input   sales.Draft
	}{id, expectedVersion, input})
	if idempotency.Key != "" {
		record, ok, err := s.store.FindIdempotentSale(ctx, actor.CompanyID, idempotency)
		if err != nil || ok {
			return record, err
		}
	}
	before, err := s.store.Sale(ctx, actor.CompanyID, id)
	if err != nil {
		return sales.Document{}, err
	}
	record := before.Clone()
	if err := record.Edit(actor, expectedVersion, input, s.clock.Now()); err != nil {
		return sales.Document{}, err
	}
	event, err := s.salesAudit(actor, record, "sales.update", idempotency.Key)
	if err != nil {
		return sales.Document{}, err
	}
	return s.store.UpdateSale(ctx, record, before.Version, SalesRegistryFor(record), event, idempotency)
}

func (s *Sales) salesAudit(actor party.Actor, record sales.Document, action, requestID string) (AuditEvent, error) {
	id, err := s.ids.NewID()
	if err != nil {
		return AuditEvent{}, fmt.Errorf("generate audit ID: %w", err)
	}
	userID, agentID := ActorContext(actor)
	return AuditEvent{
		ID: id, CompanyID: actor.CompanyID, AggregateType: "sales_document", AggregateID: record.ID,
		Action: action, ActorUserID: userID, AgentID: agentID, RequestID: requestID,
		After:      MaterialState{Status: expense.Status(record.Status), Version: record.Version},
		OccurredAt: record.UpdatedAt,
	}, nil
}

func SalesRegistryFor(record sales.Document) RegistryEntry {
	return RegistryEntry{
		ID: "registry-sales-" + record.ID, CompanyID: record.CompanyID, RecordType: "sales_document", RecordID: record.ID,
		Status: string(record.Status), OccurredOn: record.DocumentDate, SourceRevision: record.Version,
	}
}
