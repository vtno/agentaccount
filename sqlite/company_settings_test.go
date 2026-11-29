package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/document"
	"agentaccount/party"
	"agentaccount/purchase"
)

func TestCompanySettingsProfileLifecycleAndIsolation(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	clock := purchaseClock{now: testTime}
	service := accounting.NewCompanySettings(store, clock, &prefixedPurchaseIDs{prefix: "settings-audit"})
	owner := party.Actor{UserID: "owner", CompanyID: "company-a", Role: party.RoleOwner, AgentID: "agent-settings"}
	created, err := store.CompanyProfile(ctx, owner.CompanyID)
	if err != nil || created.Currency != "THB" || created.TimeZone != "Asia/Bangkok" || created.Version != 1 || created.CreatedAt.IsZero() || !created.UpdatedAt.Equal(created.CreatedAt) {
		t.Fatalf("created defaults = %+v, %v", created, err)
	}
	if _, err := service.Profile(ctx, party.Actor{}); !errors.Is(err, party.ErrPermission) {
		t.Fatalf("unauthenticated read = %v", err)
	}
	if got, err := service.Profile(ctx, testPreparer); err != nil || got.CompanyID != owner.CompanyID {
		t.Fatalf("member read = %+v, %v", got, err)
	}
	if err := store.CreateCompanyProfile(ctx, companyProfileFixture("company-b")); err != nil {
		t.Fatal(err)
	}
	input := created
	input.CompanyID = "company-b"
	input.LegalName = "  Updated Fictional Buyer  "
	input.ContactEmail = "  owner@example.test  "
	input.Website = "  https://example.test/company  "
	input.OutputLanguage = "th"
	updated, err := service.UpdateProfile(ctx, owner, 1, input, "profile-original")
	if err != nil || updated.CompanyID != "company-a" || updated.Version != 2 || updated.LegalName != "Updated Fictional Buyer" ||
		updated.ContactEmail != "owner@example.test" || updated.Website != "https://example.test/company" || !updated.UpdatedAt.Equal(testTime) || !updated.CreatedAt.Equal(created.CreatedAt) {
		t.Fatalf("updated profile = %+v, %v", updated, err)
	}
	other, err := store.CompanyProfile(ctx, "company-b")
	if err != nil || other.LegalName != "Fictional Buyer Co." {
		t.Fatalf("actor company did not override input: %+v, %v", other, err)
	}
	if _, err := service.UpdateProfile(ctx, testPreparer, 2, updated, "profile-denied"); !errors.Is(err, party.ErrPermission) {
		t.Fatalf("preparer update = %v", err)
	}
	if _, err := service.UpdateProfile(ctx, owner, 1, updated, "profile-stale"); !errors.Is(err, accounting.ErrConflict) {
		t.Fatalf("stale update = %v", err)
	}
	invalid := updated
	invalid.Currency = "USD"
	if _, err := service.UpdateProfile(ctx, owner, 2, invalid, "profile-invalid"); !errors.Is(err, party.ErrInvalid) {
		t.Fatalf("invalid currency = %v", err)
	}

	later := updated
	later.Address = "2 Later Road"
	laterResult, err := service.UpdateProfile(ctx, owner, 2, later, "profile-later")
	if err != nil || laterResult.Version != 3 {
		t.Fatalf("later update = %+v, %v", laterResult, err)
	}
	replayed, err := service.UpdateProfile(ctx, owner, 1, input, "profile-original")
	if err != nil || replayed.Version != 2 || replayed.Address != updated.Address {
		t.Fatalf("original replay = %+v, %v", replayed, err)
	}
	changed := input
	changed.Address = "Changed retry"
	if _, err := service.UpdateProfile(ctx, owner, 1, changed, "profile-original"); !errors.Is(err, accounting.ErrIdempotencyConflict) {
		t.Fatalf("changed replay = %v", err)
	}
	events, err := store.AuditEvents(ctx, "company-a", "company-a")
	if err != nil || len(events) != 2 {
		t.Fatalf("profile audit events = %+v, %v", events, err)
	}
	var original accounting.AuditEvent
	for _, event := range events {
		if event.RequestID == "profile-original" {
			original = event
		}
	}
	if original.ID == "" || original.ActorUserID != owner.UserID || original.AgentID != owner.AgentID ||
		original.Before.CompanyProfile == nil || original.After.CompanyProfile == nil ||
		original.Before.CompanyProfile.LegalName != created.LegalName || original.After.CompanyProfile.LegalName != updated.LegalName ||
		original.After.CompanyProfile.TimeZone != "Asia/Bangkok" || original.After.Totals.Gross != "" {
		t.Fatalf("profile audit material = %+v", original)
	}

	duplicateAudit := original.ID
	rollback := laterResult
	rollback.LegalName = "Must Roll Back"
	rollback.Version = 4
	rollback.UpdatedAt = testTime.Add(time.Hour)
	_, err = store.UpdateCompanyProfile(ctx, rollback, 3, accounting.AuditEvent{ID: duplicateAudit, ActorUserID: owner.UserID, OccurredAt: rollback.UpdatedAt}, accounting.Idempotency{})
	if err == nil {
		t.Fatal("duplicate audit unexpectedly committed")
	}
	persisted, err := store.CompanyProfile(ctx, "company-a")
	if err != nil || persisted.Version != 3 || persisted.LegalName != laterResult.LegalName {
		t.Fatalf("rollback persisted profile = %+v, %v", persisted, err)
	}
}

func TestCompanySettingsNumberingReplayAndMonotonicity(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	settings := accounting.NewCompanySettings(store, purchaseClock{now: testTime}, &prefixedPurchaseIDs{prefix: "numbering-audit"})
	purchases := accounting.NewPurchases(store, purchaseClock{now: testTime}, &prefixedPurchaseIDs{prefix: "numbering-purchase"})
	owner := party.Actor{UserID: "owner", CompanyID: "company-a", Role: party.RoleOwner}
	issue := func(key string) purchase.Order {
		t.Helper()
		created, err := purchases.Create(ctx, testPreparer, purchaseDraftFixture(), key+"-create")
		if err != nil {
			t.Fatal(err)
		}
		issued, err := purchases.Issue(ctx, testPreparer, created.ID, 1, "", "", key)
		if err != nil {
			t.Fatal(err)
		}
		return issued
	}
	if got := issue("settings-number-0001"); got.Number != "PO-202611-0001" {
		t.Fatalf("first number = %q", got.Number)
	}
	policy, err := settings.NumberingPolicy(ctx, testApprover, document.TypePurchaseOrder)
	if err != nil || policy.Version != 1 || policy.FormatVersion != 1 || policy.ID == "" || policy.CreatedAt.IsZero() || !policy.UpdatedAt.Equal(policy.CreatedAt) {
		t.Fatalf("policy read = %+v, %v", policy, err)
	}
	originalID, originalCreatedAt := policy.ID, policy.CreatedAt
	policy.CompanyID = "company-b"
	policy.ID = "caller-supplied-id"
	policy.CreatedAt = testTime.Add(-24 * time.Hour)
	policy.UpdatedAt = testTime.Add(-24 * time.Hour)
	policy.NextValue = 10
	policy.Prefix = "BUY"
	updated, err := settings.UpdateNumberingPolicy(ctx, owner, 1, policy, "numbering-forward")
	if err != nil || updated.Version != 2 || updated.CompanyID != "company-a" || updated.ID != originalID ||
		!updated.CreatedAt.Equal(originalCreatedAt) || !updated.UpdatedAt.Equal(testTime) {
		t.Fatalf("policy update = %+v, %v", updated, err)
	}
	if got := issue("settings-number-0010"); got.Number != "BUY-202611-0010" {
		t.Fatalf("raised number = %q", got.Number)
	}
	lower := updated
	lower.NextValue = 2
	lowered, err := settings.UpdateNumberingPolicy(ctx, owner, 2, lower, "numbering-lower")
	if err != nil || lowered.Version != 3 {
		t.Fatalf("lower policy = %+v, %v", lowered, err)
	}
	if got := issue("settings-number-0011"); got.Number != "BUY-202611-0011" {
		t.Fatalf("monotonic number = %q", got.Number)
	}
	if _, err := settings.UpdateNumberingPolicy(ctx, owner, 1, policy, "numbering-stale"); !errors.Is(err, accounting.ErrConflict) {
		t.Fatalf("stale policy = %v", err)
	}
	replayed, err := settings.UpdateNumberingPolicy(ctx, owner, 1, policy, "numbering-forward")
	if err != nil || replayed.Version != 2 || replayed.Prefix != "BUY" || replayed.NextValue != 10 {
		t.Fatalf("policy replay = %+v, %v", replayed, err)
	}
	changed := policy
	changed.Prefix = "CHANGED"
	if _, err := settings.UpdateNumberingPolicy(ctx, owner, 1, changed, "numbering-forward"); !errors.Is(err, accounting.ErrIdempotencyConflict) {
		t.Fatalf("changed policy replay = %v", err)
	}
	if _, err := settings.UpdateNumberingPolicy(ctx, testPreparer, 3, lowered, "numbering-denied"); !errors.Is(err, party.ErrPermission) {
		t.Fatalf("member policy update = %v", err)
	}
	if _, err := settings.NumberingPolicy(ctx, party.Actor{UserID: "other", CompanyID: "company-b", Role: party.RoleOwner}, document.TypePurchaseOrder); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("cross-company policy read = %v", err)
	}
	events, err := store.AuditEvents(ctx, "company-a", "purchase_order")
	if err != nil || len(events) != 2 {
		t.Fatalf("numbering audit events = %+v, %v", events, err)
	}
	if events[0].Before.NumberingPolicy == nil || events[0].After.NumberingPolicy == nil || events[0].After.NumberingPolicy.NextValue != 10 {
		t.Fatalf("numbering audit material = %+v", events[0])
	}
}

func TestCompanyProfileUpdateDoesNotChangeIssuedSnapshot(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	ids := &prefixedPurchaseIDs{prefix: "snapshot-settings"}
	purchases := accounting.NewPurchases(store, purchaseClock{now: testTime}, ids)
	settings := accounting.NewCompanySettings(store, purchaseClock{now: testTime.Add(time.Hour)}, ids)
	owner := party.Actor{UserID: "owner", CompanyID: "company-a", Role: party.RoleOwner}
	created, err := purchases.Create(ctx, testPreparer, purchaseDraftFixture(), "snapshot-create")
	if err != nil {
		t.Fatal(err)
	}
	issued, err := purchases.Issue(ctx, testPreparer, created.ID, 1, "", "", "snapshot-issue")
	if err != nil {
		t.Fatal(err)
	}
	profile, err := settings.Profile(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	profile.LegalName = "New Mutable Name"
	profile.Address = "New Mutable Address"
	profile.ContactEmail = "new@example.test"
	if _, err := settings.UpdateProfile(ctx, owner, profile.Version, profile, "snapshot-profile-update"); err != nil {
		t.Fatal(err)
	}
	persisted, err := purchases.Get(ctx, testPreparer, issued.ID)
	if err != nil || persisted.Issuer != issued.Issuer || persisted.Issuer.LegalName == profile.LegalName {
		t.Fatalf("issued snapshot changed = %+v, %v", persisted.Issuer, err)
	}
}

func TestCompanySettingsMigrationPreservesLegacyProfile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-company-settings.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	legacy.SetMaxOpenConns(1)
	versions := []string{
		"001_expenses.sql", "002_audit_material.sql", "003_financial_presence.sql", "004_supplier_payments.sql",
		"005_reversal_lower_bounds.sql", "006_purchase_orders.sql", "007_purchase_idempotent_results.sql",
		"008_purchase_numbering.sql", "009_company_profiles_and_numbering.sql", "010_goods_receipts.sql", "011_expense_purchase_links.sql",
	}
	if _, err := legacy.Exec(`CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for _, version := range versions {
		script, err := migrations.ReadFile("migrations/" + version)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := legacy.Exec(string(script)); err != nil {
			t.Fatalf("apply %s: %v", version, err)
		}
		if _, err := legacy.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (?, ?)`, version, testTime); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := legacy.Exec(`INSERT INTO company_profiles (company_id, legal_name, address, tax_id, branch, output_language, include_signature, include_stamp)
		VALUES ('legacy-company', 'Legacy Name', 'Legacy Address', '0105559999999', '00001', 'th', 0, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`INSERT INTO numbering_policies (company_id, document_type, prefix, period_rule, next_value, format, version)
		VALUES ('legacy-company', 'purchase_order', 'LEG', 'yearly', 7, 'prefix-period-sequence', 3)`); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	profile, err := store.CompanyProfile(context.Background(), "legacy-company")
	if err != nil || profile.LegalName != "Legacy Name" || profile.OutputLanguage != "th" || profile.IncludeSignature || !profile.IncludeStamp ||
		profile.Currency != "THB" || profile.TimeZone != "Asia/Bangkok" || profile.Version != 1 || !profile.CreatedAt.Equal(time.Unix(0, 0).UTC()) {
		t.Fatalf("migrated profile = %+v, %v", profile, err)
	}
	seeded, err := store.NumberingPolicy(context.Background(), "company-demo-th", document.TypePurchaseOrder)
	if err != nil || seeded.FormatVersion != 1 || seeded.Version != 1 || seeded.ID == "" || seeded.CreatedAt.IsZero() || seeded.UpdatedAt.IsZero() {
		t.Fatalf("migrated numbering format = %+v, %v", seeded, err)
	}
	migrated, err := store.NumberingPolicy(context.Background(), "legacy-company", document.TypePurchaseOrder)
	if err != nil || migrated.ID == "" || migrated.ID == seeded.ID || migrated.Prefix != "LEG" || migrated.NextValue != 7 || migrated.Version != 3 ||
		migrated.CreatedAt.IsZero() || !migrated.UpdatedAt.Equal(migrated.CreatedAt) {
		t.Fatalf("migrated legacy numbering = %+v, %v", migrated, err)
	}
	settings := accounting.NewCompanySettings(store, purchaseClock{now: testTime}, &prefixedPurchaseIDs{prefix: "migration-settings"})
	migrated.CompanyID = "ignored"
	migrated.ID = "replacement-id"
	migrated.CreatedAt = time.Time{}
	migrated.Prefix = "NEW"
	updated, err := settings.UpdateNumberingPolicy(context.Background(), party.Actor{UserID: "legacy-owner", CompanyID: "legacy-company", Role: party.RoleOwner}, 3, migrated, "migration-update")
	if err != nil || updated.ID == "replacement-id" || updated.ID == "" || updated.CreatedAt.IsZero() || !updated.UpdatedAt.Equal(testTime) {
		t.Fatalf("updated migrated numbering = %+v, %v", updated, err)
	}
	reread, err := store.NumberingPolicy(context.Background(), "legacy-company", document.TypePurchaseOrder)
	if err != nil || reread.ID != updated.ID || !reread.CreatedAt.Equal(updated.CreatedAt) || !reread.UpdatedAt.Equal(testTime) || reread.NextValue != 7 {
		t.Fatalf("reread migrated numbering = %+v, %v", reread, err)
	}
}

func TestCompanySettingsInvalidNumbering(t *testing.T) {
	store := openTestStore(t)
	service := accounting.NewCompanySettings(store, purchaseClock{now: testTime}, &prefixedPurchaseIDs{prefix: "invalid-numbering"})
	owner := party.Actor{UserID: "owner", CompanyID: "company-a", Role: party.RoleOwner}
	policy := document.DefaultNumberingPolicy("company-a", document.TypePurchaseOrder)
	for i, change := range []func(*document.NumberingPolicy){
		func(p *document.NumberingPolicy) { p.Prefix = "" },
		func(p *document.NumberingPolicy) { p.NextValue = 0 },
		func(p *document.NumberingPolicy) { p.PeriodRule = "daily" },
		func(p *document.NumberingPolicy) { p.Format = "opaque" },
		func(p *document.NumberingPolicy) { p.FormatVersion = 2 },
	} {
		invalid := policy
		change(&invalid)
		if _, err := service.UpdateNumberingPolicy(context.Background(), owner, 1, invalid, fmt.Sprintf("invalid-%d", i)); !errors.Is(err, document.ErrInvalid) {
			t.Fatalf("invalid policy %d = %v", i, err)
		}
	}
}

func TestSaveNumberingPolicyPreservesRecordMetadata(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	before, err := store.NumberingPolicy(ctx, "company-a", document.TypePurchaseOrder)
	if err != nil {
		t.Fatal(err)
	}
	changed := before
	changed.ID = ""
	changed.CreatedAt = time.Time{}
	changed.UpdatedAt = testTime
	changed.Prefix = "SAVE"
	changed.Version = 2
	changed.NextValue = 8
	if err := store.SaveNumberingPolicy(ctx, changed); err != nil {
		t.Fatal(err)
	}
	after, err := store.NumberingPolicy(ctx, "company-a", document.TypePurchaseOrder)
	if err != nil || after.ID != before.ID || !after.CreatedAt.Equal(before.CreatedAt) || !after.UpdatedAt.Equal(testTime) ||
		after.Prefix != "SAVE" || after.Version != 2 || after.NextValue != 8 {
		t.Fatalf("saved numbering metadata = %+v, %v", after, err)
	}
}
