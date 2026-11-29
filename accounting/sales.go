package accounting

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"agentaccount/expense"
	"agentaccount/party"
	"agentaccount/sales"
)

type SalesRelation struct {
	SourceDocumentID string
	TargetDocumentID string
	RelationType     sales.RelationType
}

type SalesFilter struct {
	Type      *sales.Type
	Scope     string
	DateBasis string
	Status    *sales.Status
	Query     string
	Customer  string
	Project   string
	From      *time.Time
	To        *time.Time
	Sort      string
	Page      int
	PageSize  int
}

type SalesPage struct {
	Documents  []sales.Document
	Totals     sales.Totals
	Total      int
	Page       int
	PageSize   int
	TotalPages int
}

type IssuedSalesReport struct {
	Count  int
	Totals sales.Totals
}

type SalesStore interface {
	Sale(ctx context.Context, companyID, id string) (sales.Document, error)
	ListSales(ctx context.Context, companyID string, filter SalesFilter) (SalesPage, error)
	IssuedSalesTotal(ctx context.Context, companyID string, from, to *time.Time) (IssuedSalesReport, error)
	SalesRelations(ctx context.Context, companyID, sourceDocumentID string) ([]SalesRelation, error)
	AuditEvents(ctx context.Context, companyID, id string) ([]AuditEvent, error)
	CompanyProfile(ctx context.Context, companyID string) (party.CompanyProfile, error)
	ReceiptPaymentSnapshots(ctx context.Context, companyID, invoiceID string, allocationIDs []string) ([]sales.PaymentSnapshot, error)
	FindIdempotentSale(ctx context.Context, companyID string, idempotency Idempotency) (sales.Document, bool, error)
	CreateSale(ctx context.Context, record sales.Document, entry RegistryEntry, event AuditEvent, idempotency Idempotency) (sales.Document, error)
	UpdateSale(ctx context.Context, record sales.Document, expectedVersion uint64, entry RegistryEntry, event AuditEvent, idempotency Idempotency) (sales.Document, error)
	IssueSale(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, number string, issuer sales.IssuerSnapshot, now time.Time, event AuditEvent, idempotency Idempotency) (sales.Document, error)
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

func (s *Sales) CreateReceipt(ctx context.Context, actor party.Actor, input sales.ReceiptDraft, idempotencyKey string) (sales.Document, error) {
	if !sales.CanCreateFiscal(actor, sales.TypeReceipt) {
		return sales.Document{}, sales.ErrPermission
	}
	idempotency := makeIdempotency(actor.CompanyID, idempotencyKey, "sales.create_receipt", input)
	if replay, ok, err := s.store.FindIdempotentSale(ctx, actor.CompanyID, idempotency); err != nil || ok {
		return replay, err
	}
	source, err := s.store.Sale(ctx, actor.CompanyID, input.SourceInvoiceID)
	if err != nil {
		return sales.Document{}, err
	}
	payments, err := s.store.ReceiptPaymentSnapshots(ctx, actor.CompanyID, input.SourceInvoiceID, input.AllocationIDs)
	if err != nil {
		return sales.Document{}, err
	}
	id, err := s.ids.NewID()
	if err != nil {
		return sales.Document{}, fmt.Errorf("generate receipt ID: %w", err)
	}
	record, err := sales.NewReceipt(id, actor, input, source, payments, s.clock.Now())
	if err != nil {
		return sales.Document{}, err
	}
	event, err := s.salesAudit(actor, record, "sales.create_receipt", MaterialState{}, MaterialSales(record), idempotency.Key)
	if err != nil {
		return sales.Document{}, err
	}
	return s.store.CreateSale(ctx, record, SalesRegistryFor(record), event, idempotency)
}

func (s *Sales) ReceiptPaymentOptions(ctx context.Context, actor party.Actor, sourceInvoiceID string, allocationIDs []string) ([]sales.PaymentSnapshot, error) {
	if !sales.CanCreateFiscal(actor, sales.TypeReceipt) {
		return nil, sales.ErrPermission
	}
	payments, err := s.store.ReceiptPaymentSnapshots(ctx, actor.CompanyID, sourceInvoiceID, allocationIDs)
	if err != nil {
		return nil, err
	}
	result := make([]sales.PaymentSnapshot, 0, len(payments))
	for _, payment := range payments {
		if payment.HasRemainingCash() {
			result = append(result, payment)
		}
	}
	return result, nil
}

func (s *Sales) CreateTaxInvoice(ctx context.Context, actor party.Actor, input sales.TaxInvoiceDraft, idempotencyKey string) (sales.Document, error) {
	if !sales.CanCreateFiscal(actor, sales.TypeTaxInvoice) {
		return sales.Document{}, sales.ErrPermission
	}
	idempotency := makeIdempotency(actor.CompanyID, idempotencyKey, "sales.create_tax_invoice", input)
	if replay, ok, err := s.store.FindIdempotentSale(ctx, actor.CompanyID, idempotency); err != nil || ok {
		return replay, err
	}
	source, err := s.store.Sale(ctx, actor.CompanyID, input.SourceInvoiceID)
	if err != nil {
		return sales.Document{}, err
	}
	id, err := s.ids.NewID()
	if err != nil {
		return sales.Document{}, fmt.Errorf("generate tax invoice ID: %w", err)
	}
	record, err := sales.NewTaxInvoice(id, actor, input, source, s.clock.Now())
	if err != nil {
		return sales.Document{}, err
	}
	event, err := s.salesAudit(actor, record, "sales.create_tax_invoice", MaterialState{}, MaterialSales(record), idempotency.Key)
	if err != nil {
		return sales.Document{}, err
	}
	return s.store.CreateSale(ctx, record, SalesRegistryFor(record), event, idempotency)
}

func (s *Sales) CreateAdjustment(ctx context.Context, actor party.Actor, input sales.AdjustmentDraft, idempotencyKey string) (sales.Document, error) {
	if !actor.CanPrepare() {
		return sales.Document{}, sales.ErrPermission
	}
	idempotency := makeIdempotency(actor.CompanyID, idempotencyKey, "sales.create_adjustment", input)
	if replay, ok, err := s.store.FindIdempotentSale(ctx, actor.CompanyID, idempotency); err != nil || ok {
		return replay, err
	}
	source, err := s.store.Sale(ctx, actor.CompanyID, input.SourceDocumentID)
	if err != nil {
		return sales.Document{}, err
	}
	id, err := s.ids.NewID()
	if err != nil {
		return sales.Document{}, fmt.Errorf("generate sales adjustment ID: %w", err)
	}
	record, err := sales.NewAdjustment(id, actor, input, source, s.clock.Now())
	if err != nil {
		return sales.Document{}, err
	}
	event, err := s.salesAudit(actor, record, "sales.create_adjustment", MaterialState{}, MaterialSales(record), idempotency.Key)
	if err != nil {
		return sales.Document{}, err
	}
	event.Reason = record.AdjustmentReason
	return s.store.CreateSale(ctx, record, SalesRegistryFor(record), event, idempotency)
}

func (s *Sales) Get(ctx context.Context, actor party.Actor, id string) (sales.Document, error) {
	if !actor.Authenticated() {
		return sales.Document{}, sales.ErrPermission
	}
	return s.store.Sale(ctx, actor.CompanyID, id)
}

func (s *Sales) List(ctx context.Context, actor party.Actor, filter SalesFilter) (SalesPage, error) {
	if !actor.Authenticated() {
		return SalesPage{}, sales.ErrPermission
	}
	filter.Scope = strings.TrimSpace(filter.Scope)
	filter.DateBasis = strings.TrimSpace(filter.DateBasis)
	if filter.Type != nil && !filter.Type.Valid() {
		return SalesPage{}, sales.NewValidationError(-1, "type", fmt.Errorf("%w: type must be quotation, invoice, receipt, tax_invoice, credit_note, or debit_note", sales.ErrInvalid))
	}
	if filter.Scope != "" && filter.Scope != "recognized" && filter.Scope != "all" {
		return SalesPage{}, sales.NewValidationError(-1, "scope", fmt.Errorf("%w: scope must be recognized or all", sales.ErrInvalid))
	}
	if filter.Type != nil && filter.Scope != "" {
		return SalesPage{}, sales.NewValidationError(-1, "scope", fmt.Errorf("%w: scope cannot be combined with type", sales.ErrInvalid))
	}
	if filter.DateBasis != "" && filter.DateBasis != "document_date" && filter.DateBasis != "tax_date" {
		return SalesPage{}, sales.NewValidationError(-1, "date_basis", fmt.Errorf("%w: date_basis must be document_date or tax_date", sales.ErrInvalid))
	}
	if filter.Status != nil && !filter.Status.Valid() {
		return SalesPage{}, sales.NewValidationError(-1, "status", fmt.Errorf("%w: status is invalid", sales.ErrInvalid))
	}
	if filter.From != nil && filter.To != nil && filter.To.Before(*filter.From) {
		return SalesPage{}, sales.NewValidationError(-1, "to", fmt.Errorf("%w: to date must not precede from date", sales.ErrInvalid))
	}
	if filter.Sort == "" {
		filter.Sort = "document_date_desc"
	}
	switch filter.Sort {
	case "document_date_desc", "document_date_asc", "customer_asc", "gross_asc", "gross_desc":
	default:
		return SalesPage{}, sales.NewValidationError(-1, "sort", fmt.Errorf("%w: invalid sales sort", sales.ErrInvalid))
	}
	if filter.Page == 0 {
		filter.Page = 1
	}
	if filter.PageSize == 0 {
		filter.PageSize = 20
	}
	if filter.Page < 1 || filter.PageSize < 1 || filter.PageSize > 100 {
		return SalesPage{}, sales.NewValidationError(-1, "page", fmt.Errorf("%w: page must be positive and page size must be between 1 and 100", sales.ErrInvalid))
	}
	filter.Query = strings.TrimSpace(filter.Query)
	filter.Customer = strings.TrimSpace(filter.Customer)
	filter.Project = strings.TrimSpace(filter.Project)
	return s.store.ListSales(ctx, actor.CompanyID, filter)
}

func (s *Sales) IssuedTotal(ctx context.Context, actor party.Actor, from, to *time.Time) (IssuedSalesReport, error) {
	if !actor.Authenticated() {
		return IssuedSalesReport{}, sales.ErrPermission
	}
	if from != nil && to != nil && to.Before(*from) {
		return IssuedSalesReport{}, sales.NewValidationError(-1, "to", fmt.Errorf("%w: to date must not precede from date", sales.ErrInvalid))
	}
	return s.store.IssuedSalesTotal(ctx, actor.CompanyID, from, to)
}

func (s *Sales) Audit(ctx context.Context, actor party.Actor, id string) ([]AuditEvent, error) {
	if !actor.Authenticated() {
		return nil, sales.ErrPermission
	}
	if _, err := s.store.Sale(ctx, actor.CompanyID, id); err != nil {
		return nil, err
	}
	return s.store.AuditEvents(ctx, actor.CompanyID, id)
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

func (s *Sales) Issue(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, number, reason, idempotencyKey string) (sales.Document, error) {
	if !actor.CanPrepare() {
		return sales.Document{}, sales.ErrPermission
	}
	number = strings.TrimSpace(number)
	reason = strings.TrimSpace(reason)
	idempotency := makeIdempotency(actor.CompanyID, idempotencyKey, "sales.issue", struct {
		ID      string
		Version uint64
		Number  string
		Reason  string
	}{id, expectedVersion, number, reason})
	if idempotency.Key != "" {
		record, ok, err := s.store.FindIdempotentSale(ctx, actor.CompanyID, idempotency)
		if err != nil || ok {
			return record, err
		}
	}
	profile, err := s.store.CompanyProfile(ctx, actor.CompanyID)
	if err != nil {
		return sales.Document{}, err
	}
	issuer := salesIssuer(profile)
	now := s.clock.Now()
	event, err := s.salesAudit(actor, sales.Document{ID: id, UpdatedAt: now}, "sales.issue", MaterialState{}, MaterialState{}, idempotency.Key)
	if err != nil {
		return sales.Document{}, err
	}
	event.Reason = reason
	return s.store.IssueSale(ctx, actor, id, expectedVersion, number, issuer, now, event, idempotency)
}

func (s *Sales) CanIssue(ctx context.Context, actor party.Actor, record sales.Document) (bool, error) {
	if !actor.CanPrepare() || actor.CompanyID != record.CompanyID || record.Status != sales.StatusDraft {
		return false, nil
	}
	profile, err := s.store.CompanyProfile(ctx, actor.CompanyID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return record.CanIssue(salesIssuer(profile)), nil
}

func salesIssuer(profile party.CompanyProfile) sales.IssuerSnapshot {
	return sales.IssuerSnapshot{
		LegalName: profile.LegalName, Address: profile.Address, TaxID: profile.TaxID, Branch: profile.Branch,
		Language: profile.OutputLanguage, ContactEmail: profile.ContactEmail, Website: profile.Website,
		IncludeSignature: profile.IncludeSignature, IncludeStamp: profile.IncludeStamp,
		LogoAssetID: profile.LogoAssetID, SignatureAssetID: profile.SignatureAssetID, StampAssetID: profile.StampAssetID,
	}
}

func (s *Sales) Accept(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, idempotencyKey string) (sales.Document, error) {
	return s.transition(ctx, actor, id, expectedVersion, "", idempotencyKey, "sales.accept", func(record *sales.Document, now time.Time) error {
		return record.Accept(actor, expectedVersion, now)
	})
}

func (s *Sales) Reject(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, reason, idempotencyKey string) (sales.Document, error) {
	return s.transition(ctx, actor, id, expectedVersion, reason, idempotencyKey, "sales.reject", func(record *sales.Document, now time.Time) error {
		return record.Reject(actor, expectedVersion, reason, now)
	})
}

func (s *Sales) Void(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, reason, idempotencyKey string) (sales.Document, error) {
	return s.transition(ctx, actor, id, expectedVersion, reason, idempotencyKey, "sales.void", func(record *sales.Document, now time.Time) error {
		return record.Void(actor, expectedVersion, reason, now)
	})
}

func (s *Sales) transition(ctx context.Context, actor party.Actor, id string, expectedVersion uint64, reason, idempotencyKey, action string, change func(*sales.Document, time.Time) error) (sales.Document, error) {
	if !actor.CanApprove() {
		return sales.Document{}, sales.ErrPermission
	}
	reason = strings.TrimSpace(reason)
	idempotency := makeIdempotency(actor.CompanyID, idempotencyKey, action, struct {
		ID      string
		Version uint64
		Reason  string
	}{id, expectedVersion, reason})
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
	if err := change(&record, s.clock.Now()); err != nil {
		return sales.Document{}, err
	}
	event, err := s.salesAudit(actor, record, action, MaterialSales(before), MaterialSales(record), idempotency.Key)
	if err != nil {
		return sales.Document{}, err
	}
	event.Reason = reason
	return s.store.UpdateSale(ctx, record, before.Version, SalesRegistryFor(record), event, idempotency)
}

func (s *Sales) Convert(ctx context.Context, actor party.Actor, quotationID string, expectedVersion uint64, idempotencyKey string) (sales.Document, error) {
	if !actor.CanPrepare() {
		return sales.Document{}, sales.ErrPermission
	}
	idempotency := makeIdempotency(actor.CompanyID, idempotencyKey, "sales.convert", struct {
		ID      string
		Version uint64
	}{quotationID, expectedVersion})
	if idempotency.Key != "" {
		record, ok, err := s.store.FindIdempotentSale(ctx, actor.CompanyID, idempotency)
		if err != nil || ok {
			return record, err
		}
	}
	quotation, err := s.store.Sale(ctx, actor.CompanyID, quotationID)
	if err != nil {
		return sales.Document{}, err
	}
	if quotation.Version != expectedVersion {
		return sales.Document{}, sales.ErrStaleVersion
	}
	id, err := s.ids.NewID()
	if err != nil {
		return sales.Document{}, fmt.Errorf("generate invoice ID: %w", err)
	}
	record, err := sales.NewInvoiceFromQuotation(id, actor, quotation, s.clock.Now())
	if err != nil {
		return sales.Document{}, err
	}
	event, err := s.salesAudit(actor, record, "sales.convert", MaterialState{}, MaterialSales(record), idempotency.Key)
	if err != nil {
		return sales.Document{}, err
	}
	return s.store.CreateSale(ctx, record, SalesRegistryFor(record), event, idempotency)
}

func (s *Sales) Relations(ctx context.Context, actor party.Actor, sourceDocumentID string) ([]SalesRelation, error) {
	if !actor.Authenticated() {
		return nil, sales.ErrPermission
	}
	if _, err := s.store.Sale(ctx, actor.CompanyID, sourceDocumentID); err != nil {
		return nil, err
	}
	return s.store.SalesRelations(ctx, actor.CompanyID, sourceDocumentID)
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
		DocumentNumber: record.Number, Status: string(record.Status), OccurredOn: record.DocumentDate, SourceRevision: record.Version,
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
		lines[i] = materialSalesLine(line, lineTotals[i])
	}
	adjustmentLines := make([]MaterialAdjustmentLine, len(record.AdjustmentLines))
	for i, line := range record.AdjustmentLines {
		original := MaterialLine{}
		if line.SourceLineNumber > 0 {
			original = materialSalesLine(line.OriginalLine, line.OriginalTotals)
		}
		adjustmentLines[i] = MaterialAdjustmentLine{
			LineNumber: line.LineNumber, SourceLineNumber: line.SourceLineNumber,
			Original: original, Revised: materialSalesLineTotals(line.RevisedTotals),
		}
	}
	internalNotes := ""
	if record.InternalNotes != "" {
		internalNotes = "[redacted]"
	}
	documentDate, dueDate, taxDate := "", "", ""
	if !record.DocumentDate.IsZero() {
		documentDate = record.DocumentDate.Format("2006-01-02")
	}
	if !record.DueDate.IsZero() {
		dueDate = record.DueDate.Format("2006-01-02")
	}
	if !record.TaxDate.IsZero() {
		taxDate = record.TaxDate.Format("2006-01-02")
	}
	var issuer *MaterialIssuer
	issuedAt, sourceInvoiceIssuedAt, sourceDocumentIssuedAt := "", "", ""
	if !record.SourceInvoiceIssuedAt.IsZero() {
		sourceInvoiceIssuedAt = record.SourceInvoiceIssuedAt.UTC().Format(time.RFC3339Nano)
	}
	if !record.SourceDocumentIssuedAt.IsZero() {
		sourceDocumentIssuedAt = record.SourceDocumentIssuedAt.UTC().Format(time.RFC3339Nano)
	}
	if !record.IssuedAt.IsZero() {
		issuedAt = record.IssuedAt.UTC().Format(time.RFC3339Nano)
		issuer = &MaterialIssuer{
			LegalName: record.Issuer.LegalName, Address: record.Issuer.Address, TaxID: record.Issuer.TaxID, Branch: record.Issuer.Branch,
			OutputLanguage: record.Issuer.Language, ContactEmail: record.Issuer.ContactEmail, Website: record.Issuer.Website,
			IncludeSignature: record.Issuer.IncludeSignature, IncludeStamp: record.Issuer.IncludeStamp,
			LogoAssetID: record.Issuer.LogoAssetID, SignatureAssetID: record.Issuer.SignatureAssetID, StampAssetID: record.Issuer.StampAssetID,
		}
	}
	adjustmentSign := 0
	adjustmentOriginal, adjustmentRevised, adjustmentSigned := MaterialTotals{}, MaterialTotals{}, MaterialTotals{}
	if record.IsAdjustment() {
		adjustmentSign, _ = record.Type.AdjustmentSign()
		original, revised, _, _ := record.AdjustmentTotals()
		signed, _ := record.SignedAdjustmentTotals()
		adjustmentOriginal = materialSalesTotals(original)
		adjustmentRevised = materialSalesTotals(revised)
		adjustmentSigned = materialSalesTotals(signed)
	}
	var receiptBalance *sales.ReceiptBalanceSnapshot
	if record.ReceiptBalance != nil {
		snapshot := *record.ReceiptBalance
		receiptBalance = &snapshot
	}
	return MaterialState{
		Status: expense.Status(record.Status), DocumentType: string(record.Type), Version: record.Version,
		DocumentNumber: record.Number, Issuer: issuer, IssuedAt: issuedAt, SubmittedBy: record.IssuedBy,
		SourceQuotationID: record.SourceQuotationID, SourceInvoiceID: record.SourceInvoiceID,
		SourceInvoiceNumber: record.SourceInvoiceNumber, SourceInvoiceIssuedAt: sourceInvoiceIssuedAt,
		SourceDocumentID: record.SourceDocumentID, SourceDocumentType: string(record.SourceDocumentType),
		SourceDocumentNumber: record.SourceDocumentNumber, SourceDocumentIssuedAt: sourceDocumentIssuedAt,
		AdjustmentReason: record.AdjustmentReason, AdjustmentSign: adjustmentSign,
		AdjustmentOriginalTotals: adjustmentOriginal, AdjustmentRevisedTotals: adjustmentRevised, AdjustmentSignedTotals: adjustmentSigned,
		AdjustmentLines: adjustmentLines, TaxDate: taxDate, TaxTimingApprovedBy: record.TaxTimingApprovedBy,
		PaymentSnapshots: append([]sales.PaymentSnapshot(nil), record.PaymentSnapshots...), ReceiptBalance: receiptBalance,
		RejectedBy: record.RejectedBy, RejectionReason: record.RejectionReason,
		DocumentDate: documentDate, DueDate: dueDate, Project: record.ProjectID, Reference: record.Reference,
		Remarks: record.Remarks, InternalNotes: internalNotes, WithholdingRate: record.WithholdingRate.String(),
		RoundingPolicy: record.RoundingPolicy, Lines: lines, CreatedBy: record.CreatedBy,
		Customer: MaterialCustomer{
			CustomerID: record.Customer.CustomerID, LegalName: record.Customer.LegalName, TaxID: record.Customer.TaxID,
			Branch: record.Customer.Branch, Email: record.Customer.Email, Phone: record.Customer.Phone,
		},
		Totals: materialSalesTotals(totals),
	}
}

func materialSalesLine(line sales.Line, totals sales.LineTotals) MaterialLine {
	return MaterialLine{
		Number: line.Number, Description: line.Description, Quantity: line.Quantity.String(), Unit: line.Unit,
		UnitPrice: line.UnitPrice.String(), UnitPriceSet: line.UnitPriceSet || line.UnitPrice != 0,
		Discount: line.Discount.String(), VATTreatment: string(line.VATTreatment), VATRate: line.VATRate.String(),
		VATRateSet: line.VATRateSet || line.VATRate != 0, Subtotal: totals.Subtotal.String(),
		TaxableBase: totals.Base.String(), VAT: totals.VAT.String(), Gross: totals.Gross.String(),
	}
}

func materialSalesLineTotals(totals sales.LineTotals) MaterialLineTotals {
	return MaterialLineTotals{
		Subtotal: totals.Subtotal.String(), Discount: totals.Discount.String(), TaxableBase: totals.Base.String(),
		VAT: totals.VAT.String(), Gross: totals.Gross.String(),
	}
}

func materialSalesTotals(totals sales.Totals) MaterialTotals {
	return MaterialTotals{
		Subtotal: totals.Subtotal.String(), Discount: totals.Discount.String(), TaxableBase: totals.TaxableBase.String(),
		VAT: totals.VAT.String(), Gross: totals.Gross.String(), Withholding: totals.Withholding.String(), Net: totals.Net.String(),
	}
}
