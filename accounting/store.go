package accounting

import (
	"context"
	"errors"
	"time"

	"agentaccount/expense"
	"agentaccount/party"
)

var (
	ErrNotFound            = errors.New("record not found")
	ErrConflict            = errors.New("concurrent modification conflict")
	ErrIdempotencyConflict = errors.New("idempotency key was used for a different request")
)

type RegistryEntry struct {
	ID             string
	CompanyID      string
	RecordType     string
	RecordID       string
	DocumentNumber string
	Status         string
	OccurredOn     time.Time
	SourceRevision uint64
}

type MaterialState struct {
	Status         expense.Status `json:"status"`
	Version        uint64         `json:"version"`
	DocumentNumber string         `json:"document_number"`
}

type AuditEvent struct {
	ID            string
	CompanyID     string
	AggregateType string
	AggregateID   string
	Action        string
	ActorUserID   string
	AgentID       string
	RequestID     string
	Reason        string
	Before        MaterialState
	After         MaterialState
	OccurredAt    time.Time
}

type Idempotency struct {
	Key         string
	Fingerprint string
}

type ExpenseFilter struct {
	Status *expense.Status
	Query  string
	From   *time.Time
	To     *time.Time
}

type ApprovedReport struct {
	Count  int
	Totals expense.Totals
	From   *time.Time
	To     *time.Time
}

type ExpenseStore interface {
	Expense(ctx context.Context, companyID, id string) (expense.Expense, error)
	ListExpenses(ctx context.Context, companyID string, filter ExpenseFilter) ([]expense.Expense, error)
	ApprovedTotal(ctx context.Context, companyID string, from, to *time.Time) (ApprovedReport, error)
	AuditEvents(ctx context.Context, companyID, expenseID string) ([]AuditEvent, error)
	FindIdempotent(ctx context.Context, companyID string, idempotency Idempotency) (expense.Expense, bool, error)
	CreateExpense(ctx context.Context, record expense.Expense, entry RegistryEntry, event AuditEvent, idempotency Idempotency) (expense.Expense, error)
	UpdateExpense(ctx context.Context, record expense.Expense, expectedVersion uint64, entry RegistryEntry, event AuditEvent, idempotency Idempotency) (expense.Expense, error)
}

func RegistryFor(record expense.Expense) RegistryEntry {
	return RegistryEntry{
		ID:             "registry-" + record.ID,
		CompanyID:      record.CompanyID,
		RecordType:     "expense",
		RecordID:       record.ID,
		DocumentNumber: record.ID,
		Status:         string(record.Status),
		OccurredOn:     record.DocumentDate,
		SourceRevision: record.Version,
	}
}

func Material(record expense.Expense) MaterialState {
	return MaterialState{Status: record.Status, Version: record.Version, DocumentNumber: record.SupplierDocumentNumber}
}

func ActorContext(actor party.Actor) (string, string) {
	return actor.UserID, actor.AgentID
}
