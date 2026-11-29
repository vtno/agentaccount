package sqlite

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"agentaccount/accounting"
	"agentaccount/document"
	"agentaccount/expense"
	"agentaccount/party"
	"agentaccount/payment"
	"agentaccount/storage"
)

func attachmentPNG(t *testing.T) []byte {
	t.Helper()
	var content bytes.Buffer
	if err := png.Encode(&content, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	return content.Bytes()
}

func TestPrivateAttachmentSQLiteAndDiskRoundTrip(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	files, err := storage.OpenLocal(filepath.Join(t.TempDir(), "storage"))
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	service := accounting.NewAttachments(store, files, purchaseClock{now: testTime}, &prefixedPurchaseIDs{prefix: "attachment"})
	draft := makeExpense(t, "exp-evidence", testPreparer)
	createRecord(t, store, draft, accounting.Idempotency{})
	content := attachmentPNG(t)
	record, err := service.UploadExpense(ctx, testPreparer, draft.ID, "receipt.png", bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	listed, err := service.ListExpense(ctx, testApprover, draft.ID)
	if err != nil || len(listed) != 1 || listed[0].SHA256 != record.SHA256 {
		t.Fatalf("listed = %+v, %v", listed, err)
	}
	metadata, file, err := service.Open(ctx, testApprover, record.ID)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if metadata.Filename != "receipt.png" || !bytes.Equal(actual, content) {
		t.Fatalf("round trip metadata = %+v, bytes match = %v", metadata, bytes.Equal(actual, content))
	}
	if _, _, err := service.Open(ctx, party.Actor{UserID: "other", CompanyID: "company-b", Role: party.RoleOwner}, record.ID); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("cross-company content = %v", err)
	}
	events, err := store.AuditEvents(ctx, draft.CompanyID, draft.ID)
	if err != nil || len(events) != 2 {
		t.Fatalf("events = %+v, %v", events, err)
	}
	var uploadEvent accounting.AuditEvent
	for _, event := range events {
		if event.Action == "expense.attachment_upload" {
			uploadEvent = event
		}
	}
	if uploadEvent.After.Attachment == nil {
		t.Fatalf("upload event = %+v", uploadEvent)
	}
	encoded, err := json.Marshal(uploadEvent)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), record.StorageKey) || strings.Contains(string(encoded), record.Filename) {
		t.Fatalf("audit leaked private metadata: %s", encoded)
	}
	if _, err := store.db.Exec(`UPDATE attachments SET original_filename = 'changed' WHERE id = ?`, record.ID); err == nil {
		t.Fatal("attachment metadata was mutable")
	}
	if err := draft.Submit(testPreparer, 1, testTime); err != nil {
		t.Fatal(err)
	}
	updateWithEvent(t, store, draft)
	if _, err := service.UploadExpense(ctx, testPreparer, draft.ID, "late.png", bytes.NewReader(content)); !errors.Is(err, expense.ErrInvalidTransition) {
		t.Fatalf("submitted upload = %v", err)
	}
}

func TestCompanyAssetReplacementSurvivesProfileEdits(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	files, err := storage.OpenLocal(filepath.Join(t.TempDir(), "storage"))
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	ids := &prefixedPurchaseIDs{prefix: "company-asset"}
	service := accounting.NewAttachments(store, files, purchaseClock{now: testTime}, ids)
	owner := party.Actor{UserID: "owner", CompanyID: "company-a", Role: party.RoleOwner}
	first, err := service.ReplaceCompanyAsset(ctx, owner, document.AssetLogo, "first.png", bytes.NewReader(attachmentPNG(t)))
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.ReplaceCompanyAsset(ctx, owner, document.AssetLogo, "second.png", bytes.NewReader(attachmentPNG(t)))
	if err != nil {
		t.Fatal(err)
	}
	profile, err := store.CompanyProfile(ctx, owner.CompanyID)
	if err != nil || profile.LogoAssetID != second.ID {
		t.Fatalf("profile = %+v, %v", profile, err)
	}
	settings := accounting.NewCompanySettings(store, purchaseClock{now: testTime}, ids)
	profile.LegalName = "Renamed Fictional Buyer"
	updated, err := settings.UpdateProfile(ctx, owner, profile.Version, profile, "")
	if err != nil || updated.LogoAssetID != second.ID {
		t.Fatalf("updated = %+v, %v", updated, err)
	}
	if _, _, err := service.Open(ctx, owner, first.ID); err != nil {
		t.Fatalf("old asset was not retained: %v", err)
	}
	assets, err := service.ListCompanyAssets(ctx, testPreparer)
	if err != nil || len(assets) != 2 {
		t.Fatalf("assets = %+v, %v", assets, err)
	}
}

func TestPaymentEvidenceSQLiteDirection(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	expenseRecord := approvedPaymentExpense(t, store, "exp-payment-evidence", "company-a", "3")
	payments := newPaymentService(store)
	paymentRecord := recordCash(t, payments, supplierPaymentInput(expenseRecord.ID, 1000, 0), "evidence-payment")
	files, err := storage.OpenLocal(filepath.Join(t.TempDir(), "storage"))
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	service := accounting.NewAttachments(store, files, purchaseClock{now: testTime}, &prefixedPurchaseIDs{prefix: "payment-asset"})
	if _, err := service.UploadPayment(ctx, testApprover, paymentRecord.ID, payment.DirectionOutgoing, "proof.pdf", strings.NewReader("%PDF-1.4\n%%EOF\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ListPayment(ctx, testApprover, paymentRecord.ID, payment.DirectionIncoming); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("wrong direction list = %v", err)
	}
	listed, err := service.ListPayment(ctx, testPreparer, paymentRecord.ID, payment.DirectionOutgoing)
	if err != nil || len(listed) != 1 {
		t.Fatalf("payment evidence = %+v, %v", listed, err)
	}
	if _, err := store.SavePaymentAttachment(ctx, document.Attachment{
		CompanyID: paymentRecord.CompanyID, ID: "blank-direction-cash", OwnerType: document.OwnerPayment,
		OwnerID: paymentRecord.ID, Purpose: document.PurposePaymentEvidence,
	}, "", accounting.PaymentAuditEvent{}); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("blank-direction cash write = %v", err)
	}
}

func TestZeroCashWithholdingEvidenceSQLite(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	expenseRecord := approvedPaymentExpense(t, store, "exp-withholding-evidence", "company-a", "100")
	input := supplierPaymentInput(expenseRecord.ID, 0, 35000)
	input.Method = ""
	input.Reference = "WHT-SETTLEMENT-EVIDENCE"
	paymentRecord, err := newPaymentService(store).RecordWithholding(ctx, testApprover, input, "withholding-evidence")
	if err != nil {
		t.Fatal(err)
	}
	files, err := storage.OpenLocal(filepath.Join(t.TempDir(), "storage"))
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	service := accounting.NewAttachments(store, files, purchaseClock{now: testTime}, &prefixedPurchaseIDs{prefix: "withholding-evidence"})
	record, err := service.UploadPayment(ctx, testApprover, paymentRecord.ID, payment.DirectionOutgoing, "certificate.pdf", strings.NewReader("%PDF-1.4\n%%EOF\n"))
	if err != nil {
		t.Fatal(err)
	}
	listed, err := service.ListPayment(ctx, testPreparer, paymentRecord.ID, payment.DirectionOutgoing)
	if err != nil || len(listed) != 1 || listed[0].ID != record.ID {
		t.Fatalf("zero-cash payment evidence = %+v, %v", listed, err)
	}
	if _, err := service.ListPayment(ctx, testPreparer, paymentRecord.ID, payment.DirectionIncoming); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("incoming zero-cash evidence = %v", err)
	}
}

func TestIssuedPurchaseAndSalesFreezeOnlySnapshotAssetIDs(t *testing.T) {
	ctx := context.Background()
	t.Run("purchase", func(t *testing.T) {
		store := openTestStore(t)
		files, err := storage.OpenLocal(filepath.Join(t.TempDir(), "storage"))
		if err != nil {
			t.Fatal(err)
		}
		defer files.Close()
		ids := &prefixedPurchaseIDs{prefix: "purchase-asset"}
		assets := accounting.NewAttachments(store, files, purchaseClock{now: testTime}, ids)
		purchases := accounting.NewPurchases(store, purchaseClock{now: testTime}, ids)
		legacy, err := purchases.Create(ctx, testPreparer, purchaseDraftFixture(), "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := purchases.Issue(ctx, testPreparer, legacy.ID, 1, "", "", ""); err != nil {
			t.Fatal(err)
		}
		owner := party.Actor{UserID: "owner", CompanyID: "company-a", Role: party.RoleOwner}
		first, err := assets.ReplaceCompanyAsset(ctx, owner, document.AssetLogo, "first.png", bytes.NewReader(attachmentPNG(t)))
		if err != nil {
			t.Fatal(err)
		}
		frozen, err := purchases.Create(ctx, testPreparer, purchaseDraftFixture(), "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := purchases.Issue(ctx, testPreparer, frozen.ID, 1, "", "", ""); err != nil {
			t.Fatal(err)
		}
		second, err := assets.ReplaceCompanyAsset(ctx, owner, document.AssetLogo, "second.png", bytes.NewReader(attachmentPNG(t)))
		if err != nil {
			t.Fatal(err)
		}
		loadedLegacy, err := store.Purchase(ctx, legacy.CompanyID, legacy.ID)
		if err != nil || loadedLegacy.Issuer.LogoAssetID != "" {
			t.Fatalf("legacy assets = %+v, %v", loadedLegacy.Issuer, err)
		}
		loadedFrozen, err := store.Purchase(ctx, frozen.CompanyID, frozen.ID)
		if err != nil || loadedFrozen.Issuer.LogoAssetID != first.ID || loadedFrozen.Issuer.LogoAssetID == second.ID {
			t.Fatalf("frozen assets = %+v, %v", loadedFrozen.Issuer, err)
		}
	})

	t.Run("sales", func(t *testing.T) {
		store, salesService, preparer, _, input := salesLifecycleFixture(t)
		files, err := storage.OpenLocal(filepath.Join(t.TempDir(), "storage"))
		if err != nil {
			t.Fatal(err)
		}
		defer files.Close()
		assets := accounting.NewAttachments(store, files, purchaseClock{now: testTime}, &prefixedPurchaseIDs{prefix: "sale-asset"})
		legacy, err := salesService.Create(ctx, preparer, input, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := salesService.Issue(ctx, preparer, legacy.ID, 1, "", "", ""); err != nil {
			t.Fatal(err)
		}
		owner := party.Actor{UserID: "owner", CompanyID: preparer.CompanyID, Role: party.RoleOwner}
		first, err := assets.ReplaceCompanyAsset(ctx, owner, document.AssetLogo, "first.png", bytes.NewReader(attachmentPNG(t)))
		if err != nil {
			t.Fatal(err)
		}
		frozen, err := salesService.Create(ctx, preparer, input, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := salesService.Issue(ctx, preparer, frozen.ID, 1, "", "", ""); err != nil {
			t.Fatal(err)
		}
		second, err := assets.ReplaceCompanyAsset(ctx, owner, document.AssetLogo, "second.png", bytes.NewReader(attachmentPNG(t)))
		if err != nil {
			t.Fatal(err)
		}
		loadedLegacy, err := store.Sale(ctx, legacy.CompanyID, legacy.ID)
		if err != nil || loadedLegacy.Issuer.LogoAssetID != "" {
			t.Fatalf("legacy sale assets = %+v, %v", loadedLegacy.Issuer, err)
		}
		loadedFrozen, err := store.Sale(ctx, frozen.CompanyID, frozen.ID)
		if err != nil || loadedFrozen.Issuer.LogoAssetID != first.ID || loadedFrozen.Issuer.LogoAssetID == second.ID {
			t.Fatalf("frozen sale assets = %+v, %v", loadedFrozen.Issuer, err)
		}
		if _, err := store.db.Exec(`UPDATE document_asset_snapshots SET attachment_id = ? WHERE company_id = ? AND document_id = ?`, second.ID, frozen.CompanyID, frozen.ID); err == nil {
			t.Fatal("document asset snapshot was mutable")
		}
	})
}

func TestAttachmentAuditRebuildsTransactionalBeforeAfter(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)

	draft := makeExpense(t, "exp-tx-audit", testPreparer)
	createRecord(t, store, draft, accounting.Idempotency{})
	expRecord := document.Attachment{
		ID: "att-tx-exp", CompanyID: draft.CompanyID, OwnerType: document.OwnerExpense, OwnerID: draft.ID,
		Purpose: document.PurposeSupplierDocument, StorageKey: "key-exp", Filename: "bill.png",
		MediaType: "image/png", ByteSize: 10, SHA256: strings.Repeat("a", 64), UploadedBy: testPreparer.UserID,
		CreatedAt: testTime, UpdatedAt: testTime, Status: "available", ScanStatus: "not_scanned",
	}
	if _, err := store.SaveExpenseAttachment(ctx, expRecord, accounting.AuditEvent{
		ID: "audit-tx-exp", CompanyID: draft.CompanyID, AggregateType: "expense", AggregateID: draft.ID,
		Action: "expense.attachment_upload", ActorUserID: testPreparer.UserID,
		Before: accounting.MaterialState{Status: "stale-status"}, After: accounting.MaterialState{Status: "stale-after"}, OccurredAt: testTime,
	}); err != nil {
		t.Fatal(err)
	}
	expEvents, err := store.AuditEvents(ctx, draft.CompanyID, draft.ID)
	if err != nil || len(expEvents) != 2 {
		t.Fatalf("expense events = %+v, %v", expEvents, err)
	}
	lastExp := expEvents[len(expEvents)-1]
	if lastExp.Before.Status != expense.StatusDraft || lastExp.After.Attachment == nil || lastExp.After.Attachment.ID != expRecord.ID {
		t.Fatalf("expense transactional audit = %+v", lastExp)
	}

	payExpense := approvedPaymentExpense(t, store, "exp-tx-pay", "company-a", "3")
	payRecord := recordCash(t, newPaymentService(store), supplierPaymentInput(payExpense.ID, 1000, 0), "tx-pay-audit")
	payAtt := document.Attachment{
		ID: "att-tx-pay", CompanyID: payRecord.CompanyID, OwnerType: document.OwnerPayment, OwnerID: payRecord.ID,
		Purpose: document.PurposePaymentEvidence, StorageKey: "key-pay", Filename: "slip.png",
		MediaType: "image/png", ByteSize: 20, SHA256: strings.Repeat("b", 64), UploadedBy: testApprover.UserID,
		CreatedAt: testTime, UpdatedAt: testTime, Status: "available", ScanStatus: "not_scanned",
	}
	if _, err := store.SavePaymentAttachment(ctx, payAtt, payment.DirectionOutgoing, accounting.PaymentAuditEvent{
		ID: "audit-tx-pay", CompanyID: payRecord.CompanyID, AggregateID: payRecord.ID,
		Action: "payment.attachment_upload", ActorUserID: testApprover.UserID,
		Before: accounting.PaymentMaterial{Reference: "stale"}, After: accounting.PaymentMaterial{Reference: "stale"}, OccurredAt: testTime,
	}); err != nil {
		t.Fatal(err)
	}
	var payBefore, payAfter string
	if err := store.db.QueryRowContext(ctx, `SELECT before_json, after_json FROM audit_events WHERE id = ?`, "audit-tx-pay").Scan(&payBefore, &payAfter); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payBefore, payRecord.Reference) || !strings.Contains(payAfter, payAtt.ID) || strings.Contains(payBefore, `"stale"`) {
		t.Fatalf("payment transactional audit before=%s after=%s", payBefore, payAfter)
	}

	firstAsset := document.Attachment{
		ID: "att-tx-logo-1", CompanyID: "company-a", OwnerType: document.OwnerCompany, OwnerID: "company-a",
		Purpose: document.PurposeCompanyAsset, AssetKind: document.AssetLogo, StorageKey: "key-logo-1", Filename: "logo1.png",
		MediaType: "image/png", ByteSize: 11, SHA256: strings.Repeat("c", 64), UploadedBy: "owner",
		CreatedAt: testTime, UpdatedAt: testTime, Status: "available", ScanStatus: "not_scanned",
	}
	if _, err := store.ReplaceCompanyAsset(ctx, firstAsset, accounting.AuditEvent{
		ID: "audit-tx-logo-1", CompanyID: "company-a", AggregateType: "company_profile", AggregateID: "company-a",
		Action: "company_asset.replace", ActorUserID: "owner", OccurredAt: testTime,
	}); err != nil {
		t.Fatal(err)
	}
	secondAsset := document.Attachment{
		ID: "att-tx-logo-2", CompanyID: "company-a", OwnerType: document.OwnerCompany, OwnerID: "company-a",
		Purpose: document.PurposeCompanyAsset, AssetKind: document.AssetLogo, StorageKey: "key-logo-2", Filename: "logo2.png",
		MediaType: "image/png", ByteSize: 12, SHA256: strings.Repeat("d", 64), UploadedBy: "owner",
		CreatedAt: testTime, UpdatedAt: testTime, Status: "available", ScanStatus: "not_scanned",
	}
	if _, err := store.ReplaceCompanyAsset(ctx, secondAsset, accounting.AuditEvent{
		ID: "audit-tx-logo-2", CompanyID: "company-a", AggregateType: "company_profile", AggregateID: "company-a",
		Action: "company_asset.replace", ActorUserID: "owner",
		Before: accounting.MaterialCompany(party.CompanyProfile{CompanyID: "company-a"}), OccurredAt: testTime,
	}); err != nil {
		t.Fatal(err)
	}
	assetEvents, err := store.AuditEvents(ctx, "company-a", "company-a")
	if err != nil || len(assetEvents) < 2 {
		t.Fatalf("asset events = %+v, %v", assetEvents, err)
	}
	lastAsset := assetEvents[len(assetEvents)-1]
	if lastAsset.Before.CompanyProfile == nil || lastAsset.Before.CompanyProfile.LogoAssetID != firstAsset.ID ||
		lastAsset.After.CompanyProfile == nil || lastAsset.After.CompanyProfile.LogoAssetID != secondAsset.ID ||
		lastAsset.After.Attachment == nil || lastAsset.After.Attachment.ID != secondAsset.ID {
		t.Fatalf("asset transactional audit = %+v", lastAsset)
	}
}
