package accounting

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"agentaccount/document"
	"agentaccount/party"
)

type CompanySettingsStore interface {
	CompanyProfile(ctx context.Context, companyID string) (party.CompanyProfile, error)
	NumberingPolicy(ctx context.Context, companyID string, documentType document.Type) (document.NumberingPolicy, error)
	UpdateCompanyProfile(ctx context.Context, profile party.CompanyProfile, expectedVersion uint64, event AuditEvent, idempotency Idempotency) (party.CompanyProfile, error)
	UpdateNumberingPolicy(ctx context.Context, policy document.NumberingPolicy, expectedVersion uint64, event AuditEvent, idempotency Idempotency) (document.NumberingPolicy, error)
}

type CompanySettings struct {
	store CompanySettingsStore
	clock Clock
	ids   IDGenerator
}

func NewCompanySettings(store CompanySettingsStore, clock Clock, ids IDGenerator) *CompanySettings {
	return &CompanySettings{store: store, clock: clock, ids: ids}
}

func (s *CompanySettings) Profile(ctx context.Context, actor party.Actor) (party.CompanyProfile, error) {
	if !actor.Authenticated() {
		return party.CompanyProfile{}, party.ErrPermission
	}
	return s.store.CompanyProfile(ctx, actor.CompanyID)
}

func (s *CompanySettings) NumberingPolicy(ctx context.Context, actor party.Actor, documentType document.Type) (document.NumberingPolicy, error) {
	if !actor.Authenticated() {
		return document.NumberingPolicy{}, party.ErrPermission
	}
	return s.store.NumberingPolicy(ctx, actor.CompanyID, documentType)
}

func (s *CompanySettings) AuthorizeUpdate(actor party.Actor) error {
	if !actor.Authenticated() || actor.Role != party.RoleOwner {
		return party.ErrPermission
	}
	return nil
}

func (s *CompanySettings) UpdateProfile(ctx context.Context, actor party.Actor, expectedVersion uint64, input party.CompanyProfile, idempotencyKey string) (party.CompanyProfile, error) {
	if err := s.AuthorizeUpdate(actor); err != nil {
		return party.CompanyProfile{}, err
	}
	input = input.Normalize()
	input.CompanyID = actor.CompanyID
	idempotency := makeIdempotency(actor.CompanyID, idempotencyKey, "company_profile.update", struct {
		Version uint64
		Input   party.CompanyProfile
	}{expectedVersion, input})
	input.Version = expectedVersion
	updated, err := input.Update(actor, expectedVersion, s.clock.Now())
	if errors.Is(err, party.ErrConflict) {
		err = ErrConflict
	}
	if err != nil {
		return party.CompanyProfile{}, err
	}
	event, err := s.settingsAudit(actor, "company_profile", actor.CompanyID, "company_profile.update", idempotency.Key, updated.UpdatedAt)
	if err != nil {
		return party.CompanyProfile{}, err
	}
	return s.store.UpdateCompanyProfile(ctx, updated, expectedVersion, event, idempotency)
}

func (s *CompanySettings) UpdateNumberingPolicy(ctx context.Context, actor party.Actor, expectedVersion uint64, input document.NumberingPolicy, idempotencyKey string) (document.NumberingPolicy, error) {
	if err := s.AuthorizeUpdate(actor); err != nil {
		return document.NumberingPolicy{}, err
	}
	input.CompanyID = actor.CompanyID
	input.DocumentType = document.Type(strings.TrimSpace(string(input.DocumentType)))
	input.Prefix = strings.TrimSpace(input.Prefix)
	if input.FormatVersion == 0 {
		input.FormatVersion = document.NumberingFormatVersion1
	}
	idempotency := makeIdempotency(actor.CompanyID, idempotencyKey, "numbering_policy.update", struct {
		Version uint64
		Input   document.NumberingPolicy
	}{expectedVersion, input})
	input.Version = expectedVersion + 1
	if expectedVersion == 0 {
		return document.NumberingPolicy{}, ErrConflict
	}
	if err := input.Validate(); err != nil {
		return document.NumberingPolicy{}, err
	}
	now := s.clock.Now().UTC()
	input.UpdatedAt = now
	event, err := s.settingsAudit(actor, "numbering_policy", string(input.DocumentType), "numbering_policy.update", idempotency.Key, now)
	if err != nil {
		return document.NumberingPolicy{}, err
	}
	return s.store.UpdateNumberingPolicy(ctx, input, expectedVersion, event, idempotency)
}

func (s *CompanySettings) settingsAudit(actor party.Actor, aggregateType, aggregateID, action, requestID string, occurredAt time.Time) (AuditEvent, error) {
	id, err := s.ids.NewID()
	if err != nil {
		return AuditEvent{}, fmt.Errorf("generate audit ID: %w", err)
	}
	userID, agentID := ActorContext(actor)
	return AuditEvent{
		ID: id, CompanyID: actor.CompanyID, AggregateType: aggregateType, AggregateID: aggregateID,
		Action: action, ActorUserID: userID, AgentID: agentID, RequestID: requestID, OccurredAt: occurredAt,
	}, nil
}

func MaterialCompany(profile party.CompanyProfile) MaterialState {
	return MaterialState{CompanyProfile: &MaterialCompanyProfile{
		CompanyID: profile.CompanyID, LegalName: profile.LegalName, Address: profile.Address, TaxID: profile.TaxID,
		Branch: profile.Branch, OutputLanguage: profile.OutputLanguage, Currency: profile.Currency, TimeZone: profile.TimeZone,
		ContactEmail: profile.ContactEmail, Website: profile.Website, IncludeSignature: profile.IncludeSignature,
		IncludeStamp: profile.IncludeStamp, LogoAssetID: profile.LogoAssetID, SignatureAssetID: profile.SignatureAssetID,
		StampAssetID: profile.StampAssetID, Version: profile.Version, CreatedAt: profile.CreatedAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt: profile.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}}
}

func MaterialNumbering(policy document.NumberingPolicy) MaterialState {
	return MaterialState{NumberingPolicy: &MaterialNumberingPolicy{
		ID: policy.ID, CompanyID: policy.CompanyID, DocumentType: string(policy.DocumentType), Prefix: policy.Prefix,
		PeriodRule: string(policy.PeriodRule), NextValue: policy.NextValue, Format: policy.Format,
		FormatVersion: policy.FormatVersion, Version: policy.Version,
		CreatedAt: policy.CreatedAt.UTC().Format(time.RFC3339Nano), UpdatedAt: policy.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}}
}
