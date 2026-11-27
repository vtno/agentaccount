package accounting

import (
	"context"
	"fmt"
	"strings"
	"time"

	"agentaccount/expense"
	"agentaccount/party"
	"agentaccount/purchase"
)

type PurchaseStore interface {
	CompanyProfile(ctx context.Context, companyID string) (party.CompanyProfile, error)
	Purchase(ctx context.Context, companyID, id string) (purchase.Order, error)
	ListPurchases(ctx context.Context, companyID string, filter PurchaseFilter) (PurchasePage, error)
	AuditEvents(ctx context.Context, companyID, purchaseOrderID string) ([]AuditEvent, error)
	FindIdempotentPurchase(ctx context.Context, companyID string, idempotency Idempotency) (purchase.Order, bool, error)
	CreatePurchase(ctx context.Context, record purchase.Order, entry RegistryEntry, event AuditEvent, idempotency Idempotency) (purchase.Order, error)
	UpdatePurchase(ctx context.Context, record purchase.Order, expectedVersion uint64, entry RegistryEntry, event AuditEvent, idempotency Idempotency) (purchase.Order, error)
	IssuePurchase(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, number string, issuer purchase.IssuerSnapshot, now time.Time, event AuditEvent, idempotency Idempotency) (purchase.Order, error)
	ReceivePurchase(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, input purchase.ReceiptInput, now time.Time, event AuditEvent, idempotency Idempotency) (ReceiveResult, error)
}

type ReceiveResult struct {
	Receipt purchase.GoodsReceipt
	Order   purchase.Order
}

type PurchaseFilter struct {
	Status   *purchase.Status
	Query    string
	Party    string
	Project  string
	From     *time.Time
	To       *time.Time
	Sort     string
	Page     int
	PageSize int
}

type PurchaseTotals struct {
	Count  int
	Totals purchase.Totals
}

type PurchasePage struct {
	Orders     []purchase.Order
	Totals     PurchaseTotals
	Total      int
	Page       int
	PageSize   int
	TotalPages int
}

type Purchases struct {
	store PurchaseStore
	clock Clock
	ids   IDGenerator
}

func NewPurchases(store PurchaseStore, clock Clock, ids IDGenerator) *Purchases {
	return &Purchases{store: store, clock: clock, ids: ids}
}

func (s *Purchases) Create(ctx context.Context, actor party.Actor, input purchase.Draft, idempotencyKey string) (purchase.Order, error) {
	if !actor.CanPrepare() {
		return purchase.Order{}, purchase.ErrPermission
	}
	idempotency := makeIdempotency(actor.CompanyID, idempotencyKey, "purchase.create", input)
	if idempotency.Key != "" {
		record, ok, err := s.store.FindIdempotentPurchase(ctx, actor.CompanyID, idempotency)
		if err != nil || ok {
			return record, err
		}
	}
	id, err := s.ids.NewID()
	if err != nil {
		return purchase.Order{}, fmt.Errorf("generate purchase order ID: %w", err)
	}
	record, err := purchase.New(id, actor, input, s.clock.Now())
	if err != nil {
		return purchase.Order{}, err
	}
	event, err := s.purchaseAudit(actor, record, "purchase.create", MaterialState{}, MaterialPurchase(record), idempotency.Key, "")
	if err != nil {
		return purchase.Order{}, err
	}
	return s.store.CreatePurchase(ctx, record, PurchaseRegistryFor(record), event, idempotency)
}

func (s *Purchases) Get(ctx context.Context, actor party.Actor, id string) (purchase.Order, error) {
	if !actor.Authenticated() {
		return purchase.Order{}, purchase.ErrPermission
	}
	return s.store.Purchase(ctx, actor.CompanyID, id)
}

func (s *Purchases) Update(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, input purchase.Draft, idempotencyKey string) (purchase.Order, error) {
	if !actor.CanPrepare() {
		return purchase.Order{}, purchase.ErrPermission
	}
	idempotency := makeIdempotency(actor.CompanyID, idempotencyKey, "purchase.update", struct {
		ID      string
		Version uint64
		Input   purchase.Draft
	}{id, expectedVersion, input})
	if idempotency.Key != "" {
		record, ok, err := s.store.FindIdempotentPurchase(ctx, actor.CompanyID, idempotency)
		if err != nil || ok {
			return record, err
		}
	}
	before, err := s.store.Purchase(ctx, actor.CompanyID, id)
	if err != nil {
		return purchase.Order{}, err
	}
	record := before.Clone()
	if err := record.Edit(actor, expectedVersion, input, s.clock.Now()); err != nil {
		return purchase.Order{}, err
	}
	event, err := s.purchaseAudit(actor, record, "purchase.update", MaterialPurchase(before), MaterialPurchase(record), idempotency.Key, "")
	if err != nil {
		return purchase.Order{}, err
	}
	return s.store.UpdatePurchase(ctx, record, before.Version, PurchaseRegistryFor(record), event, idempotency)
}

func (s *Purchases) Issue(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, number, reason, idempotencyKey string) (purchase.Order, error) {
	if !actor.CanPrepare() {
		return purchase.Order{}, purchase.ErrPermission
	}
	number = strings.TrimSpace(number)
	reason = strings.TrimSpace(reason)
	idempotency := makeIdempotency(actor.CompanyID, idempotencyKey, "purchase.issue", struct {
		ID      string
		Version uint64
		Number  string
		Reason  string
	}{id, expectedVersion, number, reason})
	if idempotency.Key != "" {
		record, ok, err := s.store.FindIdempotentPurchase(ctx, actor.CompanyID, idempotency)
		if err != nil || ok {
			return record, err
		}
	}
	profile, err := s.store.CompanyProfile(ctx, actor.CompanyID)
	if err != nil {
		return purchase.Order{}, err
	}
	issuer := purchaseIssuer(profile)
	now := s.clock.Now()
	event, err := s.purchaseAudit(actor, purchase.Order{ID: id, UpdatedAt: now}, "purchase.issue", MaterialState{}, MaterialState{}, idempotency.Key, reason)
	if err != nil {
		return purchase.Order{}, err
	}
	return s.store.IssuePurchase(ctx, actor, id, expectedVersion, number, issuer, now, event, idempotency)
}

func purchaseIssuer(profile party.CompanyProfile) purchase.IssuerSnapshot {
	return purchase.IssuerSnapshot{
		LegalName: profile.LegalName, Address: profile.Address, TaxID: profile.TaxID, Branch: profile.Branch,
		Language: profile.OutputLanguage, IncludeSignature: profile.IncludeSignature, IncludeStamp: profile.IncludeStamp,
		LogoAssetID: profile.LogoAssetID, SignatureAssetID: profile.SignatureAssetID, StampAssetID: profile.StampAssetID,
	}
}

func (s *Purchases) Receive(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, input purchase.ReceiptInput, idempotencyKey string) (ReceiveResult, error) {
	if !actor.CanPrepare() {
		return ReceiveResult{}, purchase.ErrPermission
	}
	idempotency := makeIdempotency(actor.CompanyID, idempotencyKey, "purchase.receive", struct {
		ID      string
		Version uint64
		Input   purchase.ReceiptInput
	}{id, expectedVersion, input})
	if strings.TrimSpace(input.ID) == "" {
		receiptID, err := s.ids.NewID()
		if err != nil {
			return ReceiveResult{}, fmt.Errorf("generate goods receipt ID: %w", err)
		}
		input.ID = receiptID
	}
	now := s.clock.Now()
	event, err := s.purchaseAudit(actor, purchase.Order{ID: id, UpdatedAt: now}, "purchase.receive", MaterialState{}, MaterialState{}, idempotency.Key, "")
	if err != nil {
		return ReceiveResult{}, err
	}
	return s.store.ReceivePurchase(ctx, actor, id, expectedVersion, input, now, event, idempotency)
}

func (s *Purchases) Close(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, reason, idempotencyKey string) (purchase.Order, error) {
	return s.transition(ctx, actor, id, expectedVersion, reason, idempotencyKey, "purchase.close", func(record *purchase.Order, now time.Time) error {
		return record.Close(actor, expectedVersion, reason, now)
	})
}

func (s *Purchases) Void(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, reason, idempotencyKey string) (purchase.Order, error) {
	return s.transition(ctx, actor, id, expectedVersion, reason, idempotencyKey, "purchase.void", func(record *purchase.Order, now time.Time) error {
		return record.Void(actor, expectedVersion, reason, now)
	})
}

func (s *Purchases) transition(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, reason, idempotencyKey, action string, change func(*purchase.Order, time.Time) error) (purchase.Order, error) {
	reason = strings.TrimSpace(reason)
	if !actor.CanApprove() {
		return purchase.Order{}, purchase.ErrPermission
	}
	idempotency := makeIdempotency(actor.CompanyID, idempotencyKey, action, struct {
		ID      string
		Version uint64
		Reason  string
	}{id, expectedVersion, reason})
	if idempotency.Key != "" {
		record, ok, err := s.store.FindIdempotentPurchase(ctx, actor.CompanyID, idempotency)
		if err != nil || ok {
			return record, err
		}
	}
	before, err := s.store.Purchase(ctx, actor.CompanyID, id)
	if err != nil {
		return purchase.Order{}, err
	}
	record := before.Clone()
	if err := change(&record, s.clock.Now()); err != nil {
		return purchase.Order{}, err
	}
	event, err := s.purchaseAudit(actor, record, action, MaterialPurchase(before), MaterialPurchase(record), idempotency.Key, reason)
	if err != nil {
		return purchase.Order{}, err
	}
	return s.store.UpdatePurchase(ctx, record, before.Version, PurchaseRegistryFor(record), event, idempotency)
}

func (s *Purchases) List(ctx context.Context, actor party.Actor, filter PurchaseFilter) (PurchasePage, error) {
	if !actor.Authenticated() {
		return PurchasePage{}, purchase.ErrPermission
	}
	return s.store.ListPurchases(ctx, actor.CompanyID, filter)
}

func (s *Purchases) Audit(ctx context.Context, actor party.Actor, id string) ([]AuditEvent, error) {
	if !actor.Authenticated() {
		return nil, purchase.ErrPermission
	}
	if _, err := s.store.Purchase(ctx, actor.CompanyID, id); err != nil {
		return nil, err
	}
	return s.store.AuditEvents(ctx, actor.CompanyID, id)
}

func (s *Purchases) purchaseAudit(actor party.Actor, record purchase.Order, action string, before, after MaterialState, requestID, reason string) (AuditEvent, error) {
	id, err := s.ids.NewID()
	if err != nil {
		return AuditEvent{}, fmt.Errorf("generate audit ID: %w", err)
	}
	userID, agentID := ActorContext(actor)
	return AuditEvent{
		ID: id, CompanyID: actor.CompanyID, AggregateType: "purchase_order", AggregateID: record.ID,
		Action: action, ActorUserID: userID, AgentID: agentID, RequestID: requestID, Reason: reason,
		Before: before, After: after, OccurredAt: record.UpdatedAt,
	}, nil
}

func PurchaseRegistryFor(record purchase.Order) RegistryEntry {
	return RegistryEntry{
		ID: "registry-" + record.ID, CompanyID: record.CompanyID, RecordType: "purchase_order", RecordID: record.ID,
		DocumentNumber: record.Number, Status: string(record.Status), OccurredOn: record.DocumentDate, SourceRevision: record.Version,
	}
}

func GoodsReceiptRegistryFor(record purchase.GoodsReceipt) RegistryEntry {
	return RegistryEntry{
		ID: "registry-goods-receipt-" + record.ID, CompanyID: record.CompanyID, RecordType: "goods_receipt", RecordID: record.ID,
		DocumentNumber: record.ID, Status: string(record.Status), OccurredOn: record.ReceiptDate, SourceRevision: record.Version,
	}
}

func MaterialPurchase(record purchase.Order) MaterialState {
	totals, _ := record.Totals()
	lineTotals, _ := record.LineTotals()
	if len(lineTotals) != len(record.Lines) {
		lineTotals = make([]purchase.LineTotals, len(record.Lines))
	}
	lines := make([]MaterialLine, len(record.Lines))
	for i, line := range record.Lines {
		lines[i] = MaterialLine{
			Number: line.Number, Description: line.Description, CategoryCode: line.CategoryCode, CategoryName: line.CategoryName,
			Quantity: line.Quantity.String(), Unit: line.Unit, UnitPrice: line.UnitPrice.String(), UnitPriceSet: line.UnitPriceSet || line.UnitPrice != 0,
			Discount: line.Discount.String(), VATTreatment: string(line.VATTreatment), VATRate: line.VATRate.String(), VATRateSet: line.VATRateSet || line.VATRate != 0,
			Subtotal: lineTotals[i].Subtotal.String(), TaxableBase: lineTotals[i].Base.String(), VAT: lineTotals[i].VAT.String(), Gross: lineTotals[i].Gross.String(),
		}
	}
	internalNotes := ""
	if record.InternalNotes != "" {
		internalNotes = "[redacted]"
	}
	documentDate := ""
	if !record.DocumentDate.IsZero() {
		documentDate = record.DocumentDate.Format("2006-01-02")
	}
	dueDate := ""
	if !record.DueDate.IsZero() {
		dueDate = record.DueDate.Format("2006-01-02")
	}
	issuedAt := ""
	var issuer *MaterialIssuer
	if !record.IssuedAt.IsZero() {
		issuedAt = record.IssuedAt.UTC().Format(time.RFC3339Nano)
		issuer = &MaterialIssuer{
			LegalName: record.Issuer.LegalName, Address: record.Issuer.Address, TaxID: record.Issuer.TaxID, Branch: record.Issuer.Branch,
			OutputLanguage: record.Issuer.Language, IncludeSignature: record.Issuer.IncludeSignature, IncludeStamp: record.Issuer.IncludeStamp,
			LogoAssetID: record.Issuer.LogoAssetID, SignatureAssetID: record.Issuer.SignatureAssetID, StampAssetID: record.Issuer.StampAssetID,
		}
	}
	return MaterialState{
		Status: expense.Status(record.Status), Version: record.Version, DocumentNumber: record.Number, DocumentDate: documentDate,
		Buyer: record.Buyer, DueDate: dueDate, CreditDays: record.CreditDays, Warehouse: record.Warehouse,
		Supplier: MaterialSupplier{SupplierID: record.Supplier.SupplierID, LegalName: record.Supplier.LegalName, TaxID: record.Supplier.TaxID, Branch: record.Supplier.Branch},
		Issuer:   issuer, IssuedAt: issuedAt,
		Project: record.Project, Reference: record.Reference, Remarks: record.Remarks, InternalNotes: internalNotes,
		WithholdingRate: record.WithholdingRate.String(), RoundingPolicy: record.RoundingPolicy, Lines: lines,
		Totals:    MaterialTotals{Subtotal: totals.Subtotal.String(), Discount: totals.Discount.String(), TaxableBase: totals.TaxableBase.String(), VAT: totals.VAT.String(), Gross: totals.Gross.String(), Withholding: totals.Withholding.String(), Net: totals.Net.String()},
		CreatedBy: record.CreatedBy, SubmittedBy: record.IssuedBy, Receipts: materialReceipts(record.Receipts),
	}
}

func materialReceipts(receipts []purchase.GoodsReceipt) []MaterialReceipt {
	if len(receipts) == 0 {
		return nil
	}
	result := make([]MaterialReceipt, len(receipts))
	for i, receipt := range receipts {
		lines := make([]MaterialReceiptLine, len(receipt.Lines))
		for j, line := range receipt.Lines {
			lines[j] = MaterialReceiptLine{LineNumber: line.LineNumber, Quantity: line.Quantity.String(), Warehouse: line.Warehouse}
		}
		result[i] = MaterialReceipt{
			ID: receipt.ID, PurchaseOrderID: receipt.PurchaseOrderID, Version: receipt.Version, Status: string(receipt.Status),
			Supplier: MaterialSupplier{
				SupplierID: receipt.Supplier.SupplierID, LegalName: receipt.Supplier.LegalName, TaxID: receipt.Supplier.TaxID,
				Branch: receipt.Supplier.Branch,
			},
			ReceiptDate: receipt.ReceiptDate.Format("2006-01-02"), Warehouse: receipt.Warehouse, Note: receipt.Note, Lines: lines,
			CreatedBy: receipt.CreatedBy, CreatedAt: receipt.CreatedAt.UTC().Format(time.RFC3339Nano), UpdatedAt: receipt.UpdatedAt.UTC().Format(time.RFC3339Nano),
		}
	}
	return result
}
