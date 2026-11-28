package accounting

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"agentaccount/document"
	"agentaccount/expense"
	"agentaccount/party"
	"agentaccount/payment"
)

type AttachmentStore interface {
	Attachment(context.Context, string, string) (document.Attachment, error)
	ListAttachments(context.Context, string, document.OwnerType, string) ([]document.Attachment, error)
	Expense(context.Context, string, string) (expense.Expense, error)
	Payment(context.Context, string, string) (payment.Payment, error)
	CompanyProfile(context.Context, string) (party.CompanyProfile, error)
	SaveExpenseAttachment(context.Context, document.Attachment, AuditEvent) (document.Attachment, error)
	SavePaymentAttachment(context.Context, document.Attachment, payment.Direction, PaymentAuditEvent) (document.Attachment, error)
	ReplaceCompanyAsset(context.Context, document.Attachment, AuditEvent) (document.Attachment, error)
}

type Attachments struct {
	store AttachmentStore
	files document.FileStore
	clock Clock
	ids   IDGenerator
}

func NewAttachments(store AttachmentStore, files document.FileStore, clock Clock, ids IDGenerator) *Attachments {
	return &Attachments{store: store, files: files, clock: clock, ids: ids}
}

func (s *Attachments) UploadExpense(ctx context.Context, actor party.Actor, expenseID, filename string, content io.Reader) (document.Attachment, error) {
	if !actor.CanPrepare() {
		return document.Attachment{}, expense.ErrPermission
	}
	record, err := s.store.Expense(ctx, actor.CompanyID, expenseID)
	if err != nil {
		return document.Attachment{}, err
	}
	if record.Status != expense.StatusDraft {
		return document.Attachment{}, expense.ErrInvalidTransition
	}
	return s.upload(ctx, actor, document.OwnerExpense, record.ID, document.PurposeSupplierDocument, "", payment.DirectionOutgoing, filename, content, document.EvidenceMaxBytes, record, nil, party.CompanyProfile{})
}

func (s *Attachments) UploadPayment(ctx context.Context, actor party.Actor, paymentID string, direction payment.Direction, filename string, content io.Reader) (document.Attachment, error) {
	if !actor.CanPay() {
		return document.Attachment{}, ErrPaymentPermission
	}
	if direction != payment.DirectionIncoming && direction != payment.DirectionOutgoing {
		return document.Attachment{}, ErrNotFound
	}
	record, err := s.store.Payment(ctx, actor.CompanyID, paymentID)
	if err != nil {
		return document.Attachment{}, err
	}
	if !PaymentDirectionMatches(record, direction) {
		return document.Attachment{}, ErrNotFound
	}
	return s.upload(ctx, actor, document.OwnerPayment, record.ID, document.PurposePaymentEvidence, "", direction, filename, content, document.EvidenceMaxBytes, expense.Expense{}, &record, party.CompanyProfile{})
}

func PaymentDirectionMatches(record payment.Payment, direction payment.Direction) bool {
	if direction != payment.DirectionIncoming && direction != payment.DirectionOutgoing {
		return false
	}
	zeroCashSupplierSettlement := direction == payment.DirectionOutgoing && record.Kind == payment.KindWithholdingSettlement && record.Direction == ""
	return record.Direction == direction || zeroCashSupplierSettlement
}

func (s *Attachments) ReplaceCompanyAsset(ctx context.Context, actor party.Actor, kind document.AssetKind, filename string, content io.Reader) (document.Attachment, error) {
	if !actor.Authenticated() || actor.Role != party.RoleOwner {
		return document.Attachment{}, party.ErrPermission
	}
	if !document.ValidAssetKind(kind) {
		return document.Attachment{}, document.ErrInvalidMedia
	}
	profile, err := s.store.CompanyProfile(ctx, actor.CompanyID)
	if err != nil {
		return document.Attachment{}, err
	}
	return s.upload(ctx, actor, document.OwnerCompany, actor.CompanyID, document.PurposeCompanyAsset, kind, payment.DirectionOutgoing, filename, content, document.AssetMaxBytes, expense.Expense{}, nil, profile)
}

func (s *Attachments) upload(ctx context.Context, actor party.Actor, ownerType document.OwnerType, ownerID string, purpose document.Purpose, kind document.AssetKind, direction payment.Direction, filename string, content io.Reader, maxBytes int64, expenseRecord expense.Expense, paymentRecord *payment.Payment, profile party.CompanyProfile) (result document.Attachment, returnErr error) {
	if content == nil {
		return document.Attachment{}, document.ErrInvalidMedia
	}
	reader := bufio.NewReader(content)
	prefix, _ := reader.Peek(512)
	mediaType, err := document.DetectMediaType(prefix, purpose == document.PurposeCompanyAsset)
	if err != nil {
		return document.Attachment{}, err
	}
	id, err := s.ids.NewID()
	if err != nil {
		return document.Attachment{}, fmt.Errorf("generate attachment ID: %w", err)
	}
	storageKey, err := s.ids.NewID()
	if err != nil {
		return document.Attachment{}, fmt.Errorf("generate storage key: %w", err)
	}
	if storageKey == id {
		storageKey += "_file"
	}
	stored, err := s.files.Save(ctx, storageKey, reader, maxBytes)
	if err != nil {
		return document.Attachment{}, err
	}
	defer func() {
		if returnErr != nil {
			if cleanupErr := s.files.Remove(context.WithoutCancel(ctx), storageKey); cleanupErr != nil {
				returnErr = errors.Join(returnErr, fmt.Errorf("clean up uncommitted attachment: %w", cleanupErr))
			}
		}
	}()
	file, err := s.files.Open(ctx, storageKey)
	if err != nil {
		return document.Attachment{}, err
	}
	validationErr := document.ValidateContent(mediaType, file)
	closeErr := file.Close()
	if validationErr != nil {
		return document.Attachment{}, validationErr
	}
	if closeErr != nil {
		return document.Attachment{}, closeErr
	}
	now := s.clock.Now().UTC()
	result = document.Attachment{
		ID: id, CompanyID: actor.CompanyID, OwnerType: ownerType, OwnerID: ownerID, Purpose: purpose, AssetKind: kind,
		StorageKey: storageKey, Filename: SafeAttachmentFilename(filename), MediaType: mediaType,
		ByteSize: stored.ByteSize, SHA256: stored.SHA256, UploadedBy: actor.UserID, CreatedAt: now, UpdatedAt: now,
		Status: "available", ScanStatus: "not_scanned",
	}
	material := MaterialForAttachment(result)
	auditID, err := s.ids.NewID()
	if err != nil {
		return document.Attachment{}, fmt.Errorf("generate attachment audit ID: %w", err)
	}
	userID, agentID := ActorContext(actor)
	switch ownerType {
	case document.OwnerExpense:
		before := Material(expenseRecord)
		after := before
		after.Attachment = &material
		_, err = s.store.SaveExpenseAttachment(ctx, result, AuditEvent{
			ID: auditID, CompanyID: actor.CompanyID, AggregateType: "expense", AggregateID: ownerID,
			Action: "expense.attachment_upload", ActorUserID: userID, AgentID: agentID,
			Before: before, After: after, OccurredAt: now,
		})
	case document.OwnerPayment:
		before := PaymentMaterialFor(*paymentRecord)
		after := before
		after.Attachment = &material
		_, err = s.store.SavePaymentAttachment(ctx, result, direction, PaymentAuditEvent{
			ID: auditID, CompanyID: actor.CompanyID, AggregateID: ownerID, Action: "payment.attachment_upload",
			ActorUserID: userID, AgentID: agentID, Before: before, After: after, OccurredAt: now,
		})
	case document.OwnerCompany:
		before := MaterialCompany(profile)
		switch kind {
		case document.AssetLogo:
			profile.LogoAssetID = result.ID
		case document.AssetSignature:
			profile.SignatureAssetID = result.ID
		case document.AssetStamp:
			profile.StampAssetID = result.ID
		}
		after := MaterialCompany(profile)
		after.Attachment = &material
		_, err = s.store.ReplaceCompanyAsset(ctx, result, AuditEvent{
			ID: auditID, CompanyID: actor.CompanyID, AggregateType: "company_profile", AggregateID: actor.CompanyID,
			Action: "company_asset.replace", ActorUserID: userID, AgentID: agentID,
			Before: before, After: after, OccurredAt: now,
		})
	}
	if err != nil {
		return document.Attachment{}, err
	}
	return result, nil
}

func (s *Attachments) ListExpense(ctx context.Context, actor party.Actor, expenseID string) ([]document.Attachment, error) {
	if !actor.Authenticated() {
		return nil, expense.ErrPermission
	}
	if _, err := s.store.Expense(ctx, actor.CompanyID, expenseID); err != nil {
		return nil, err
	}
	return s.store.ListAttachments(ctx, actor.CompanyID, document.OwnerExpense, expenseID)
}

func (s *Attachments) ListPayment(ctx context.Context, actor party.Actor, paymentID string, direction payment.Direction) ([]document.Attachment, error) {
	if !actor.Authenticated() {
		return nil, ErrPaymentPermission
	}
	record, err := s.store.Payment(ctx, actor.CompanyID, paymentID)
	if err != nil {
		return nil, err
	}
	if !PaymentDirectionMatches(record, direction) {
		return nil, ErrNotFound
	}
	return s.store.ListAttachments(ctx, actor.CompanyID, document.OwnerPayment, paymentID)
}

func (s *Attachments) ListCompanyAssets(ctx context.Context, actor party.Actor) ([]document.Attachment, error) {
	if !actor.Authenticated() {
		return nil, party.ErrPermission
	}
	if _, err := s.store.CompanyProfile(ctx, actor.CompanyID); err != nil {
		return nil, err
	}
	return s.store.ListAttachments(ctx, actor.CompanyID, document.OwnerCompany, actor.CompanyID)
}

func (s *Attachments) Get(ctx context.Context, actor party.Actor, id string) (document.Attachment, error) {
	if !actor.Authenticated() {
		return document.Attachment{}, expense.ErrPermission
	}
	return s.store.Attachment(ctx, actor.CompanyID, id)
}

func (s *Attachments) Open(ctx context.Context, actor party.Actor, id string) (document.Attachment, io.ReadCloser, error) {
	record, err := s.Get(ctx, actor, id)
	if err != nil {
		return document.Attachment{}, nil, err
	}
	file, err := s.files.Open(ctx, record.StorageKey)
	if err != nil {
		return document.Attachment{}, nil, err
	}
	return record, file, nil
}

func (s *Attachments) ResolveCompanyAsset(ctx context.Context, companyID, id string) (document.AssetImage, error) {
	record, err := s.store.Attachment(ctx, companyID, id)
	if err != nil {
		return document.AssetImage{}, err
	}
	if record.Purpose != document.PurposeCompanyAsset || (record.MediaType != "image/png" && record.MediaType != "image/jpeg") {
		return document.AssetImage{}, ErrNotFound
	}
	file, err := s.files.Open(ctx, record.StorageKey)
	if err != nil {
		return document.AssetImage{}, err
	}
	content, readErr := io.ReadAll(io.LimitReader(file, document.AssetMaxBytes+1))
	closeErr := file.Close()
	if readErr != nil {
		return document.AssetImage{}, readErr
	}
	if closeErr != nil {
		return document.AssetImage{}, closeErr
	}
	if int64(len(content)) != record.ByteSize || int64(len(content)) > document.AssetMaxBytes || fmt.Sprintf("%x", sha256.Sum256(content)) != record.SHA256 {
		return document.AssetImage{}, fmt.Errorf("company asset %s failed integrity verification", record.ID)
	}
	if err := document.ValidateContent(record.MediaType, bytes.NewReader(content)); err != nil {
		return document.AssetImage{}, err
	}
	return document.AssetImage{MediaType: record.MediaType, Data: content}, nil
}

func SafeAttachmentFilename(filename string) string {
	filename = path.Base(strings.ReplaceAll(filename, "\\", "/"))
	filename = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(filename))
	if filename == "" || filename == "." || filename == "/" {
		return "attachment"
	}
	if len(filename) > 255 {
		filename = filename[:255]
		for !utf8.ValidString(filename) {
			filename = filename[:len(filename)-1]
		}
	}
	return filename
}
