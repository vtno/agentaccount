package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"agentaccount/accounting"
	"agentaccount/purchase"
)

type purchaseTransitionForm struct {
	Reason string
}

func (s *Server) loadPurchaseForTransition(w http.ResponseWriter, r *http.Request, current session, id string) (purchase.Order, bool) {
	if !current.actor.CanApprove() {
		http.Error(w, "An approver or owner role is required to close or void purchase orders.", http.StatusForbidden)
		return purchase.Order{}, false
	}
	record, err := s.purchases.Get(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return purchase.Order{}, false
	}
	return record, true
}

func (s *Server) webPurchaseTransitionForm(w http.ResponseWriter, r *http.Request, current session, id, action string) {
	record, ok := s.loadPurchaseForTransition(w, r, current, id)
	if !ok {
		return
	}
	if record.Status != purchase.StatusIssued {
		s.renderPurchaseTransition(w, r, http.StatusConflict, current, record, action, purchaseTransitionForm{},
			fmt.Errorf("only an issued purchase order can be %s; current status is %s at version %d", transitionCompleted(action), record.Status, record.Version))
		return
	}
	s.renderPurchaseTransition(w, r, http.StatusOK, current, record, action, purchaseTransitionForm{}, nil)
}

func (s *Server) webPurchaseTransitionSubmit(w http.ResponseWriter, r *http.Request, current session, id, action string) {
	record, ok := s.loadPurchaseForTransition(w, r, current, id)
	if !ok {
		return
	}
	input := purchaseTransitionForm{Reason: r.Form.Get("reason")}
	version, err := expectedVersion(r.Form.Get("version"))
	if err != nil {
		err = purchase.NewValidationError(-1, "version", fmt.Errorf("%w: %v", purchase.ErrInvalid, err))
	}
	if err == nil && strings.TrimSpace(r.Form.Get("idempotency_key")) == "" {
		err = purchase.NewValidationError(-1, "idempotency_key", errors.New("an idempotency key is required"))
	}
	if err == nil {
		var transitioned purchase.Order
		if action == "close" {
			transitioned, err = s.purchases.Close(r.Context(), current.actor, id, version, input.Reason, r.Form.Get("idempotency_key"))
		} else {
			transitioned, err = s.purchases.Void(r.Context(), current.actor, id, version, input.Reason, r.Form.Get("idempotency_key"))
		}
		if err == nil {
			redirectWeb(w, r, "/purchases/"+transitioned.ID)
			return
		}
	}
	if errors.Is(err, accounting.ErrNotFound) {
		s.webError(w, r, current, err)
		return
	}
	actionErr := err
	record, err = s.purchases.Get(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	err = actionErr
	status := purchaseEditorStatus(err)
	message := err.Error()
	if errors.Is(err, purchase.ErrStaleVersion) || errors.Is(err, purchase.ErrInvalidTransition) ||
		errors.Is(err, accounting.ErrConflict) || errors.Is(err, accounting.ErrIdempotencyConflict) {
		message = fmt.Sprintf("the purchase order was not %s; current status is %s at version %d", transitionCompleted(action), record.Status, record.Version)
		if record.Status == purchase.StatusIssued {
			r.Form.Set("idempotency_key", mustToken())
			message += "; your reason is preserved for review with the current version and a new idempotency key"
		} else {
			message += "; no further " + action + " action is available"
		}
		err = errors.New(message)
	}
	s.renderPurchaseTransition(w, r, status, current, record, action, input, err)
}

func transitionCompleted(action string) string {
	if action == "close" {
		return "closed"
	}
	return "voided"
}

type purchaseTransitionPage struct {
	basePage
	Purchase           purchaseOrderJSON
	PurchaseTransition string
	TransitionInput    purchaseTransitionForm
	Key                string
}

func (s *Server) renderPurchaseTransition(w http.ResponseWriter, r *http.Request, status int, current session, record purchase.Order, action string, input purchaseTransitionForm, validation error) {
	view, err := purchaseView(record, current.actor)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	message := ""
	if validation != nil {
		message = validation.Error()
		if status >= http.StatusInternalServerError {
			message = "The purchase order could not be " + transitionCompleted(action) + ". Try again."
		}
	}
	key := r.Form.Get("idempotency_key")
	if key == "" {
		key = mustToken()
	}
	s.render(w, status, "purchase-transition", purchaseTransitionPage{
		basePage:           basePage{Actor: current.actor, CSRF: current.csrf, Section: "purchases", Error: message, FieldErrors: purchaseEditorFieldErrors(validation)},
		Purchase:           view,
		PurchaseTransition: action,
		TransitionInput:    input,
		Key:                key,
	})
}
