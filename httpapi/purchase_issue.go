package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"agentaccount/accounting"
	"agentaccount/purchase"
)

type purchaseIssueForm struct {
	Number string
	Reason string
}

func (s *Server) webPurchaseIssueForm(w http.ResponseWriter, r *http.Request, current session, id string) {
	if !current.actor.CanPrepare() {
		http.Error(w, "A preparer or owner role is required to issue purchase orders.", http.StatusForbidden)
		return
	}
	record, err := s.purchases.Get(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	if !record.CanIssue() {
		s.renderPurchaseIssue(w, r, http.StatusConflict, current, record, purchaseIssueForm{},
			fmt.Errorf("only a complete draft purchase order can be issued; current status is %s at version %d", record.Status, record.Version))
		return
	}
	s.renderPurchaseIssue(w, r, http.StatusOK, current, record, purchaseIssueForm{}, nil)
}

func (s *Server) webPurchaseIssueSubmit(w http.ResponseWriter, r *http.Request, current session, id string) {
	if !current.actor.CanPrepare() {
		http.Error(w, "A preparer or owner role is required to issue purchase orders.", http.StatusForbidden)
		return
	}
	input := purchaseIssueForm{Number: r.Form.Get("number"), Reason: r.Form.Get("reason")}
	version, err := expectedVersion(r.Form.Get("version"))
	if err != nil {
		err = purchase.NewValidationError(-1, "version", fmt.Errorf("%w: %v", purchase.ErrInvalid, err))
	}
	if err == nil && strings.TrimSpace(r.Form.Get("idempotency_key")) == "" {
		err = purchase.NewValidationError(-1, "idempotency_key", errors.New("an idempotency key is required"))
	}
	if err == nil {
		record, issueErr := s.purchases.Issue(r.Context(), current.actor, id, version, input.Number, input.Reason, r.Form.Get("idempotency_key"))
		if issueErr == nil {
			redirectWeb(w, r, "/purchases/"+record.ID)
			return
		}
		err = issueErr
	}
	if errors.Is(err, accounting.ErrNotFound) {
		s.webError(w, r, current, err)
		return
	}
	record, getErr := s.purchases.Get(r.Context(), current.actor, id)
	if getErr != nil {
		s.webError(w, r, current, getErr)
		return
	}
	status := purchaseEditorStatus(err)
	message := err.Error()
	if errors.Is(err, purchase.ErrStaleVersion) || errors.Is(err, purchase.ErrInvalidTransition) ||
		errors.Is(err, accounting.ErrConflict) || errors.Is(err, accounting.ErrIdempotencyConflict) {
		message = fmt.Sprintf("the purchase order was not issued; current status is %s at version %d", record.Status, record.Version)
		if record.CanIssue() {
			r.Form.Set("idempotency_key", mustToken())
			message += "; your number and reason are preserved for review with the current version and a new idempotency key"
		} else {
			message += "; no further issue action is available"
		}
		err = errors.New(message)
	}
	s.renderPurchaseIssue(w, r, status, current, record, input, err)
}

type purchaseIssuePage struct {
	basePage
	Purchase           purchaseOrderJSON
	PurchaseCanIssue   bool
	PurchaseIssueInput purchaseIssueForm
	Key                string
}

func (s *Server) renderPurchaseIssue(w http.ResponseWriter, r *http.Request, status int, current session, record purchase.Order, input purchaseIssueForm, validation error) {
	view, err := purchaseView(record, current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	message := ""
	if validation != nil {
		message = validation.Error()
		if status >= http.StatusInternalServerError {
			message = "The purchase order could not be issued. Try again."
		}
	}
	key := r.Form.Get("idempotency_key")
	if key == "" {
		key = mustToken()
	}
	s.render(w, status, "purchase-issue", purchaseIssuePage{
		basePage:           basePage{Actor: current.actor, CSRF: current.csrf, Section: "purchases", Error: message, FieldErrors: purchaseEditorFieldErrors(validation)},
		Purchase:           view,
		PurchaseCanIssue:   record.CanIssue(),
		PurchaseIssueInput: input,
		Key:                key,
	})
}
