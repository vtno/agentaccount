package accounting_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"strings"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/document"
	"agentaccount/expense"
	"agentaccount/party"
	"agentaccount/payment"
)

type attachmentStoreFake struct {
	expenses     map[string]expense.Expense
	payments     map[string]payment.Payment
	profiles     map[string]party.CompanyProfile
	records      map[string]document.Attachment
	expenseEvent accounting.AuditEvent
	paymentEvent accounting.PaymentAuditEvent
	assetEvent   accounting.AuditEvent
	saveErr      error
}

func newAttachmentStoreFake() *attachmentStoreFake {
	return &attachmentStoreFake{
		expenses: map[string]expense.Expense{}, payments: map[string]payment.Payment{},
		profiles: map[string]party.CompanyProfile{}, records: map[string]document.Attachment{},
	}
}

func (s *attachmentStoreFake) Attachment(_ context.Context, companyID, id string) (document.Attachment, error) {
	record, ok := s.records[companyID+"/"+id]
	if !ok {
		return document.Attachment{}, accounting.ErrNotFound
	}
	return record, nil
}
func (s *attachmentStoreFake) ListAttachments(_ context.Context, companyID string, ownerType document.OwnerType, ownerID string) ([]document.Attachment, error) {
	var result []document.Attachment
	for _, record := range s.records {
		if record.CompanyID == companyID && record.OwnerType == ownerType && record.OwnerID == ownerID {
			result = append(result, record)
		}
	}
	return result, nil
}
func (s *attachmentStoreFake) Expense(_ context.Context, companyID, id string) (expense.Expense, error) {
	record, ok := s.expenses[companyID+"/"+id]
	if !ok {
		return expense.Expense{}, accounting.ErrNotFound
	}
	return record.Clone(), nil
}
func (s *attachmentStoreFake) Payment(_ context.Context, companyID, id string) (payment.Payment, error) {
	record, ok := s.payments[companyID+"/"+id]
	if !ok {
		return payment.Payment{}, accounting.ErrNotFound
	}
	return record, nil
}
func (s *attachmentStoreFake) CompanyProfile(_ context.Context, companyID string) (party.CompanyProfile, error) {
	record, ok := s.profiles[companyID]
	if !ok {
		return party.CompanyProfile{}, accounting.ErrNotFound
	}
	return record, nil
}
func (s *attachmentStoreFake) SaveExpenseAttachment(_ context.Context, record document.Attachment, event accounting.AuditEvent) (document.Attachment, error) {
	if s.saveErr != nil {
		return document.Attachment{}, s.saveErr
	}
	s.records[record.CompanyID+"/"+record.ID] = record
	s.expenseEvent = event
	return record, nil
}
func (s *attachmentStoreFake) SavePaymentAttachment(_ context.Context, record document.Attachment, direction payment.Direction, event accounting.PaymentAuditEvent) (document.Attachment, error) {
	if s.saveErr != nil {
		return document.Attachment{}, s.saveErr
	}
	stored := s.payments[record.CompanyID+"/"+record.OwnerID]
	zeroCashSupplierSettlement := direction == payment.DirectionOutgoing && stored.Kind == payment.KindWithholdingSettlement && stored.Direction == ""
	if stored.Direction != direction && !zeroCashSupplierSettlement {
		return document.Attachment{}, accounting.ErrNotFound
	}
	s.records[record.CompanyID+"/"+record.ID] = record
	s.paymentEvent = event
	return record, nil
}
func (s *attachmentStoreFake) ReplaceCompanyAsset(_ context.Context, record document.Attachment, event accounting.AuditEvent) (document.Attachment, error) {
	if s.saveErr != nil {
		return document.Attachment{}, s.saveErr
	}
	s.records[record.CompanyID+"/"+record.ID] = record
	s.assetEvent = event
	return record, nil
}

type attachmentFilesFake struct {
	files   map[string][]byte
	removed []string
	max     int64
}

func (s *attachmentFilesFake) Save(_ context.Context, key string, source io.Reader, max int64) (document.StoredFile, error) {
	s.max = max
	content, err := io.ReadAll(io.LimitReader(source, max+1))
	if err != nil {
		return document.StoredFile{}, err
	}
	if int64(len(content)) > max {
		return document.StoredFile{}, document.ErrFileTooLarge
	}
	if s.files == nil {
		s.files = map[string][]byte{}
	}
	s.files[key] = content
	return document.StoredFile{ByteSize: int64(len(content)), SHA256: fmt.Sprintf("%x", sha256.Sum256(content))}, nil
}
func (s *attachmentFilesFake) Open(_ context.Context, key string) (io.ReadCloser, error) {
	content, ok := s.files[key]
	if !ok {
		return nil, accounting.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(content)), nil
}
func (s *attachmentFilesFake) Remove(_ context.Context, key string) error {
	delete(s.files, key)
	s.removed = append(s.removed, key)
	return nil
}

type countingReader struct{ read bool }

func (r *countingReader) Read([]byte) (int, error) {
	r.read = true
	return 0, io.EOF
}

func syntheticPNG(t *testing.T) []byte {
	t.Helper()
	var content bytes.Buffer
	if err := png.Encode(&content, image.NewRGBA(image.Rect(0, 0, 2, 1))); err != nil {
		t.Fatal(err)
	}
	return content.Bytes()
}

func TestExpenseEvidenceUploadListAndExactContent(t *testing.T) {
	ctx := context.Background()
	actor := party.Actor{UserID: "prep", CompanyID: "co", Role: party.RolePreparer}
	store := newAttachmentStoreFake()
	store.expenses["co/expense-1"] = expense.Expense{ID: "expense-1", CompanyID: "co", Status: expense.StatusDraft, Version: 1}
	files := &attachmentFilesFake{}
	now := time.Date(2026, 11, 27, 8, 0, 0, 0, time.UTC)
	service := accounting.NewAttachments(store, files, fixedClock{now: now}, &sequenceIDs{})
	content := syntheticPNG(t)
	record, err := service.UploadExpense(ctx, actor, "expense-1", `..\private\receipt.png`, bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	if record.Filename != "receipt.png" || record.MediaType != "image/png" || record.StorageKey == "" || record.SHA256 != fmt.Sprintf("%x", sha256.Sum256(content)) || !record.CreatedAt.Equal(now) {
		t.Fatalf("attachment = %+v", record)
	}
	listed, err := service.ListExpense(ctx, actor, "expense-1")
	if err != nil || len(listed) != 1 || listed[0].ID != record.ID {
		t.Fatalf("listed = %+v, %v", listed, err)
	}
	_, file, err := service.Open(ctx, party.Actor{UserID: "reader", CompanyID: "co", Role: party.RoleApprover}, record.ID)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	if !bytes.Equal(actual, content) {
		t.Fatal("downloaded bytes differ")
	}
	if _, err := service.Get(ctx, party.Actor{UserID: "other", CompanyID: "other", Role: party.RoleOwner}, record.ID); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("cross-company get = %v", err)
	}
	encoded, err := json.Marshal(store.expenseEvent)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), record.StorageKey) || strings.Contains(string(encoded), "receipt.png") || strings.Contains(string(encoded), string(content)) {
		t.Fatalf("sensitive audit material = %s", encoded)
	}
	denied := &countingReader{}
	if _, err := service.UploadExpense(ctx, party.Actor{UserID: "approver", CompanyID: "co", Role: party.RoleApprover}, "expense-1", "x.png", denied); !errors.Is(err, expense.ErrPermission) {
		t.Fatalf("permission = %v", err)
	}
	if denied.read {
		t.Fatal("denied upload consumed content")
	}
}

func TestPaymentDirectionsAndOwnerOnlyAssets(t *testing.T) {
	ctx := context.Background()
	approver := party.Actor{UserID: "pay", CompanyID: "co", Role: party.RoleApprover}
	owner := party.Actor{UserID: "owner", CompanyID: "co", Role: party.RoleOwner}
	store := newAttachmentStoreFake()
	store.payments["co/in"] = payment.Payment{ID: "in", CompanyID: "co", Direction: payment.DirectionIncoming}
	store.payments["co/out"] = payment.Payment{ID: "out", CompanyID: "co", Direction: payment.DirectionOutgoing}
	store.profiles["co"] = party.CompanyProfile{CompanyID: "co"}
	service := accounting.NewAttachments(store, &attachmentFilesFake{}, fixedClock{}, &sequenceIDs{})
	for _, id := range []string{"in", "out"} {
		direction := store.payments["co/"+id].Direction
		if _, err := service.UploadPayment(ctx, approver, id, direction, "proof.pdf", strings.NewReader("%PDF-1.4\n%%EOF\n")); err != nil {
			t.Fatalf("%s upload = %v", direction, err)
		}
	}
	if _, err := service.UploadPayment(ctx, approver, "in", payment.DirectionOutgoing, "proof.pdf", strings.NewReader("%PDF-1.4\n%%EOF\n")); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("wrong direction = %v", err)
	}
	if _, err := service.ReplaceCompanyAsset(ctx, approver, document.AssetLogo, "logo.png", bytes.NewReader(syntheticPNG(t))); !errors.Is(err, party.ErrPermission) {
		t.Fatalf("non-owner asset = %v", err)
	}
	asset, err := service.ReplaceCompanyAsset(ctx, owner, document.AssetLogo, "logo.png", bytes.NewReader(syntheticPNG(t)))
	if err != nil || asset.AssetKind != document.AssetLogo || store.assetEvent.After.CompanyProfile.LogoAssetID != asset.ID {
		t.Fatalf("asset = %+v, event = %+v, %v", asset, store.assetEvent, err)
	}
}

func TestZeroCashWithholdingSettlementEvidence(t *testing.T) {
	ctx := context.Background()
	approver := party.Actor{UserID: "pay", CompanyID: "co", Role: party.RoleApprover}
	store := newAttachmentStoreFake()
	store.payments["co/withholding"] = payment.Payment{ID: "withholding", CompanyID: "co", Kind: payment.KindWithholdingSettlement}
	store.payments["co/blank-cash"] = payment.Payment{ID: "blank-cash", CompanyID: "co", Kind: payment.KindCashPayment}
	service := accounting.NewAttachments(store, &attachmentFilesFake{}, fixedClock{}, &sequenceIDs{})
	record, err := service.UploadPayment(ctx, approver, "withholding", payment.DirectionOutgoing, "certificate.pdf", strings.NewReader("%PDF-1.4\n%%EOF\n"))
	if err != nil {
		t.Fatal(err)
	}
	listed, err := service.ListPayment(ctx, party.Actor{UserID: "prep", CompanyID: "co", Role: party.RolePreparer}, "withholding", payment.DirectionOutgoing)
	if err != nil || len(listed) != 1 || listed[0].ID != record.ID {
		t.Fatalf("zero-cash evidence = %+v, %v", listed, err)
	}
	if _, err := service.ListPayment(ctx, approver, "withholding", payment.DirectionIncoming); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("incoming zero-cash list = %v", err)
	}
	if _, err := service.UploadPayment(ctx, approver, "blank-cash", payment.DirectionOutgoing, "proof.pdf", strings.NewReader("%PDF-1.4\n%%EOF\n")); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("blank-direction cash upload = %v", err)
	}
	if _, err := service.ListPayment(ctx, approver, "blank-cash", payment.DirectionOutgoing); !errors.Is(err, accounting.ErrNotFound) {
		t.Fatalf("blank-direction cash list = %v", err)
	}
}

func TestUploadValidationAndMetadataFailureCleanUp(t *testing.T) {
	ctx := context.Background()
	actor := party.Actor{UserID: "prep", CompanyID: "co", Role: party.RolePreparer}
	store := newAttachmentStoreFake()
	store.expenses["co/draft"] = expense.Expense{ID: "draft", CompanyID: "co", Status: expense.StatusDraft}
	files := &attachmentFilesFake{}
	service := accounting.NewAttachments(store, files, fixedClock{}, &sequenceIDs{})
	if _, err := service.UploadExpense(ctx, actor, "draft", "fake.png", strings.NewReader("<svg onload=alert(1)>")); !errors.Is(err, document.ErrInvalidMedia) {
		t.Fatalf("SVG error = %v", err)
	}
	store.saveErr = errors.New("metadata failed")
	if _, err := service.UploadExpense(ctx, actor, "draft", "receipt.png", bytes.NewReader(syntheticPNG(t))); !errors.Is(err, store.saveErr) {
		t.Fatalf("metadata error = %v", err)
	}
	if len(files.files) != 0 || len(files.removed) != 1 {
		t.Fatalf("cleanup files = %v, removed = %v", files.files, files.removed)
	}
}

func TestSafeAttachmentFilename(t *testing.T) {
	if got := accounting.SafeAttachmentFilename("\n\r/"); got != "attachment" {
		t.Fatalf("filename = %q", got)
	}
	if got := accounting.SafeAttachmentFilename("a\x00b.pdf"); got != "ab.pdf" {
		t.Fatalf("filename = %q", got)
	}
}
