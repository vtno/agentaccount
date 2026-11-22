package accounting_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/document"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/payment"
)

type incomingPreviewStore struct {
	accounting.IncomingPaymentStore
	target payment.Target
	calls  int
}

func (s *incomingPreviewStore) IncomingPaymentTarget(_ context.Context, companyID, invoiceID string) (payment.Target, error) {
	s.calls++
	if companyID != s.target.Document.CompanyID || invoiceID != s.target.Document.ID {
		return payment.Target{}, accounting.ErrNotFound
	}
	return s.target, nil
}

func (s *incomingPreviewStore) IncomingPaymentSettlementTarget(ctx context.Context, companyID, invoiceID string) (payment.Target, error) {
	return s.IncomingPaymentTarget(ctx, companyID, invoiceID)
}

func TestIncomingPaymentPreviewUsesCurrentIssuedInvoiceBalance(t *testing.T) {
	store := &incomingPreviewStore{target: payment.Target{
		Document: document.Ref{ID: "invoice-1", CompanyID: "company-1", Type: document.TypeInvoice},
		Issued:   true, Gross: money.THB(10000), ExpectedWithholding: money.THB(300), PriorCash: money.THB(2000),
	}}
	service := accounting.NewIncomingPayments(store, fixedClock{time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)}, &sequenceIDs{})
	actor := party.Actor{UserID: "owner", CompanyID: "company-1", Role: party.RoleOwner}
	preview, err := service.PreviewAllocation(context.Background(), actor, accounting.IncomingPaymentAllocationInput{InvoiceID: "invoice-1", Cash: money.THB(7700), ConfirmedWithholding: money.THB(300), WithholdingReference: "WHT-1"})
	if err != nil || preview.Status != payment.SettlementSettled || preview.OutstandingCash != 0 || store.calls != 1 {
		t.Fatalf("preview = %+v, calls %d, err %v", preview, store.calls, err)
	}
	if _, err := service.PreviewAllocation(context.Background(), party.Actor{UserID: "preparer", CompanyID: "company-1", Role: party.RolePreparer}, accounting.IncomingPaymentAllocationInput{}); !errors.Is(err, accounting.ErrPaymentPermission) {
		t.Fatalf("preview permission = %v", err)
	}
}
