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
	event, err := s.salesAudit(actor, record, "sales.create", MaterialState{}, MaterialSales(record), idempotency.Key)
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
	event, err := s.salesAudit(actor, record, "sales.update", MaterialSales(before), MaterialSales(record), idempotency.Key)
	if err != nil {
		return sales.Document{}, err
	}
	return s.store.UpdateSale(ctx, record, before.Version, SalesRegistryFor(record), event, idempotency)
}

func (s *Sales) salesAudit(actor party.Actor, record sales.Document, action string, before, after MaterialState, requestID string) (AuditEvent, error) {
	id, err := s.ids.NewID()
	if err != nil {
		return AuditEvent{}, fmt.Errorf("generate audit ID: %w", err)
	}
	userID, agentID := ActorContext(actor)
	return AuditEvent{
		ID: id, CompanyID: actor.CompanyID, AggregateType: "sales_document", AggregateID: record.ID,
		Action: action, ActorUserID: userID, AgentID: agentID, RequestID: requestID,
		Before: before, After: after, OccurredAt: record.UpdatedAt,
	}, nil
}

func SalesRegistryFor(record sales.Document) RegistryEntry {
	return RegistryEntry{
		ID: "registry-sales-" + record.ID, CompanyID: record.CompanyID, RecordType: "sales_document", RecordID: record.ID,
		Status: string(record.Status), OccurredOn: record.DocumentDate, SourceRevision: record.Version,
	}
}

func MaterialSales(record sales.Document) MaterialState {
	totals, _ := record.Totals()
	lineTotals, _ := record.LineTotals()
	if len(lineTotals) != len(record.Lines) {
		lineTotals = make([]sales.LineTotals, len(record.Lines))
	}
	lines := make([]MaterialLine, len(record.Lines))
	for i, line := range record.Lines {
		lines[i] = MaterialLine{
			Number: line.Number, Description: line.Description, Quantity: line.Quantity.String(), Unit: line.Unit,
			UnitPrice: line.UnitPrice.String(), UnitPriceSet: line.UnitPriceSet || line.UnitPrice != 0,
			Discount: line.Discount.String(), VATTreatment: string(line.VATTreatment), VATRate: line.VATRate.String(),
			VATRateSet: line.VATRateSet || line.VATRate != 0, Subtotal: lineTotals[i].Subtotal.String(),
			TaxableBase: lineTotals[i].Base.String(), VAT: lineTotals[i].VAT.String(), Gross: lineTotals[i].Gross.String(),
		}
	}
	internalNotes := ""
	if record.InternalNotes != "" {
		internalNotes = "[redacted]"
	}
	documentDate, dueDate := "", ""
	if !record.DocumentDate.IsZero() {
		documentDate = record.DocumentDate.Format("2006-01-02")
	}
	if !record.DueDate.IsZero() {
		dueDate = record.DueDate.Format("2006-01-02")
	}
	return MaterialState{
		Status: expense.Status(record.Status), DocumentType: string(record.Type), Version: record.Version,
		DocumentDate: documentDate, DueDate: dueDate, Project: record.ProjectID, Reference: record.Reference,
		Remarks: record.Remarks, InternalNotes: internalNotes, WithholdingRate: record.WithholdingRate.String(),
		RoundingPolicy: record.RoundingPolicy, Lines: lines, CreatedBy: record.CreatedBy,
		Customer: MaterialCustomer{
			CustomerID: record.Customer.CustomerID, LegalName: record.Customer.LegalName, TaxID: record.Customer.TaxID,
			Branch: record.Customer.Branch, Email: record.Customer.Email, Phone: record.Customer.Phone,
		},
		Totals: MaterialTotals{
			Subtotal: totals.Subtotal.String(), Discount: totals.Discount.String(), TaxableBase: totals.TaxableBase.String(),
			VAT: totals.VAT.String(), Gross: totals.Gross.String(), Withholding: totals.Withholding.String(), Net: totals.Net.String(),
		},
	}
}
