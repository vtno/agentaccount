package payment

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"agentaccount/document"
	"agentaccount/money"
)

var (
	ErrInvalid         = errors.New("invalid payment")
	ErrAlreadyReversed = errors.New("payment is already reversed")
)

type Direction string

const (
	DirectionIncoming Direction = "incoming"
	DirectionOutgoing Direction = "outgoing"
)

type Kind string

const (
	KindCashPayment           Kind = "cash_payment"
	KindWithholdingSettlement Kind = "withholding_settlement"
)

type SettlementStatus string

const (
	SettlementUnpaid        SettlementStatus = "unpaid"
	SettlementPartiallyPaid SettlementStatus = "partially_paid"
	SettlementSettled       SettlementStatus = "settled"
)

type Target struct {
	Document                  document.Ref
	Approved                  bool
	Issued                    bool
	Gross                     money.Money
	ExpectedWithholding       money.Money
	PriorCash                 money.Money
	PriorConfirmedWithholding money.Money
}

type AllocationInput struct {
	ID                   string
	AllocatedAt          time.Time
	Target               Target
	Cash                 money.Money
	ConfirmedWithholding money.Money
	WithholdingReference string
}

type Input struct {
	CompanyID        string
	PaymentDate      time.Time
	Method           string
	PaymentAccountID string
	Reference        string
	Cash             money.Money
	IdempotencyKey   string
	Allocations      []AllocationInput
}

type Allocation struct {
	ID                   string
	AllocatedAt          time.Time
	Document             document.Ref
	Cash                 money.Money
	ConfirmedWithholding money.Money
	WithholdingReference string
}

type Payment struct {
	ID               string
	CompanyID        string
	Kind             Kind
	Direction        Direction
	PaymentDate      time.Time
	Method           string
	PaymentAccountID string
	Reference        string
	Cash             money.Money
	IdempotencyKey   string
	Allocations      []Allocation
	CreatedBy        string
	CreatedAt        time.Time
	Reversal         *Reversal
}

type Reversal struct {
	ID          string
	PaymentID   string
	CompanyID   string
	ActorID     string
	ReversedAt  time.Time
	Reason      string
	Allocations []Allocation
}

type Balance struct {
	Cash                   money.Money
	ConfirmedWithholding   money.Money
	OutstandingCash        money.Money
	OutstandingWithholding money.Money
	Status                 SettlementStatus
}

func New(id string, input Input, actorID string, now time.Time) (Payment, error) {
	return newRecord(id, input, actorID, now, KindCashPayment, DirectionOutgoing)
}

func NewIncoming(id string, input Input, actorID string, now time.Time) (Payment, error) {
	return newRecord(id, input, actorID, now, KindCashPayment, DirectionIncoming)
}

func NewWithholdingSettlement(id string, input Input, actorID string, now time.Time) (Payment, error) {
	return newRecord(id, input, actorID, now, KindWithholdingSettlement, "")
}

func newRecord(id string, input Input, actorID string, now time.Time, kind Kind, direction Direction) (Payment, error) {
	switch {
	case strings.TrimSpace(id) == "":
		return Payment{}, validationError(-1, "id", "payment ID is required")
	case strings.TrimSpace(input.CompanyID) == "":
		return Payment{}, validationError(-1, "company_id", "company ID is required")
	case input.PaymentDate.IsZero():
		return Payment{}, validationError(-1, "payment_date", "payment date is required")
	case kind == KindCashPayment && strings.TrimSpace(input.Method) == "":
		return Payment{}, validationError(-1, "method", "payment method is required")
	case kind == KindWithholdingSettlement && strings.TrimSpace(input.Method) != "":
		return Payment{}, validationError(-1, "method", "withholding settlement must not have a payment method")
	case (direction == DirectionOutgoing || direction == DirectionIncoming) && strings.TrimSpace(input.Reference) == "":
		return Payment{}, validationError(-1, "reference", "payment reference is required")
	case direction == DirectionIncoming && input.PaymentAccountID != "" && strings.TrimSpace(input.PaymentAccountID) == "":
		return Payment{}, validationError(-1, "payment_account_id", "payment account ID must not be blank")
	case kind == KindCashPayment && input.Cash <= 0:
		return Payment{}, validationError(-1, "cash", "payment cash must be greater than zero")
	case kind == KindWithholdingSettlement && input.Cash != 0:
		return Payment{}, validationError(-1, "cash", "withholding settlement cash must be zero")
	case strings.TrimSpace(input.IdempotencyKey) == "":
		return Payment{}, validationError(-1, "idempotency_key", "idempotency key is required")
	case len(input.Allocations) == 0:
		return Payment{}, validationError(-1, "allocations", "at least one allocation is required")
	case strings.TrimSpace(actorID) == "":
		return Payment{}, validationError(-1, "created_by", "creator is required")
	case now.IsZero():
		return Payment{}, validationError(-1, "created_at", "creation timestamp is required")
	}

	record := Payment{
		ID: strings.TrimSpace(id), CompanyID: strings.TrimSpace(input.CompanyID), Kind: kind, Direction: direction,
		PaymentDate: dateOnly(input.PaymentDate), PaymentAccountID: strings.TrimSpace(input.PaymentAccountID),
		Reference: strings.TrimSpace(input.Reference), Cash: input.Cash,
		IdempotencyKey: strings.TrimSpace(input.IdempotencyKey), CreatedBy: strings.TrimSpace(actorID), CreatedAt: now.UTC(),
		Allocations: make([]Allocation, len(input.Allocations)),
	}
	if kind == KindCashPayment {
		record.Method = strings.TrimSpace(input.Method)
	}

	var allocated, confirmed money.Money
	targets := make(map[document.Ref]Target)
	balances := make(map[document.Ref]Balance)
	allocationIDs := make(map[string]bool)
	lastAllocations := make(map[document.Ref]int)
	var targetOrder []document.Ref
	for i, item := range input.Allocations {
		allocationID := strings.TrimSpace(item.ID)
		switch {
		case allocationID == "":
			return Payment{}, validationError(i, "id", "allocation ID is required")
		case allocationIDs[allocationID]:
			return Payment{}, validationError(i, "id", "allocation ID must be unique within the payment")
		case item.AllocatedAt.IsZero():
			return Payment{}, validationError(i, "allocated_at", "allocation timestamp is required")
		case item.Target.Document.CompanyID != record.CompanyID:
			return Payment{}, validationError(i, "target.company_id", "target must belong to the payment company")
		case direction == DirectionIncoming && item.Target.Document.Type != document.TypeInvoice:
			return Payment{}, validationError(i, "target.type", "incoming payment target must be an invoice")
		case direction == DirectionOutgoing && item.Target.Document.Type != document.TypeExpense:
			return Payment{}, validationError(i, "target.type", "outgoing payment target must be an expense")
		case kind == KindCashPayment && item.Cash <= 0:
			return Payment{}, validationError(i, "cash", "allocated cash must be greater than zero")
		case kind == KindWithholdingSettlement && item.Cash != 0:
			return Payment{}, validationError(i, "cash", "withholding settlement allocations must have zero cash")
		case item.ConfirmedWithholding < 0:
			return Payment{}, validationError(i, "confirmed_withholding", "confirmed withholding must not be negative")
		case item.ConfirmedWithholding > 0 && strings.TrimSpace(item.WithholdingReference) == "":
			return Payment{}, validationError(i, "withholding_reference", "withholding evidence reference is required")
		}
		allocationIDs[allocationID] = true

		target := item.Target
		if previous, ok := targets[target.Document]; ok {
			if previous != item.Target {
				return Payment{}, validationError(i, "target", "target snapshots for the same document must match")
			}
			target.PriorCash = balances[target.Document].Cash
			target.PriorConfirmedWithholding = balances[target.Document].ConfirmedWithholding
		} else {
			targetOrder = append(targetOrder, target.Document)
		}
		allocation := Allocation{
			ID: allocationID, AllocatedAt: item.AllocatedAt.UTC(), Document: target.Document,
			Cash: item.Cash, ConfirmedWithholding: item.ConfirmedWithholding,
			WithholdingReference: strings.TrimSpace(item.WithholdingReference),
		}
		balance, err := Settlement(target, allocation)
		if err != nil {
			var validation *ValidationError
			if errors.As(err, &validation) {
				validation.Allocation = i
			}
			return Payment{}, err
		}
		targets[target.Document] = item.Target
		balances[target.Document] = balance
		lastAllocations[target.Document] = i

		allocated, err = allocated.Add(item.Cash)
		if err != nil {
			return Payment{}, NewValidationError(i, "cash", err)
		}
		if kind == KindWithholdingSettlement {
			confirmed, err = confirmed.Add(item.ConfirmedWithholding)
			if err != nil {
				return Payment{}, NewValidationError(i, "confirmed_withholding", err)
			}
		}
		record.Allocations[i] = allocation
	}
	if allocated != input.Cash {
		return Payment{}, validationError(-1, "cash", "cash allocations %s must equal payment cash %s", allocated, input.Cash)
	}
	if kind == KindWithholdingSettlement {
		if confirmed <= 0 {
			return Payment{}, validationError(-1, "confirmed_withholding", "withholding settlement must confirm positive withholding")
		}
		for _, ref := range targetOrder {
			balance := balances[ref]
			if balance.Status == SettlementSettled {
				continue
			}
			allocation := lastAllocations[ref]
			if balance.OutstandingCash != 0 {
				return Payment{}, validationError(allocation, "cash", "withholding settlement must settle outstanding cash exactly")
			}
			return Payment{}, validationError(allocation, "confirmed_withholding", "withholding settlement must confirm expected withholding exactly")
		}
	}
	return record, nil
}

func Settlement(target Target, allocations ...Allocation) (Balance, error) {
	if err := validateTarget(target, -1); err != nil {
		return Balance{}, err
	}
	cash := target.PriorCash
	withholding := target.PriorConfirmedWithholding
	for i, allocation := range allocations {
		if allocation.Document != target.Document {
			return Balance{}, validationError(i, "target", "allocation document does not match settlement target")
		}
		if allocation.ConfirmedWithholding != 0 && strings.TrimSpace(allocation.WithholdingReference) == "" {
			return Balance{}, validationError(i, "withholding_reference", "withholding evidence reference is required")
		}
		var err error
		cash, err = cash.Add(allocation.Cash)
		if err != nil {
			return Balance{}, NewValidationError(i, "cash", err)
		}
		withholding, err = withholding.Add(allocation.ConfirmedWithholding)
		if err != nil {
			return Balance{}, NewValidationError(i, "confirmed_withholding", err)
		}
		if cash < 0 {
			return Balance{}, validationError(i, "cash", "settled cash cannot be negative")
		}
		if withholding < 0 {
			return Balance{}, validationError(i, "confirmed_withholding", "confirmed withholding cannot be negative")
		}
		if err := validateBounds(target, cash, withholding, i); err != nil {
			return Balance{}, err
		}
	}
	return balance(target, cash, withholding)
}

func (p *Payment) Reverse(id, actorID, reason string, now time.Time) (Reversal, error) {
	if p == nil {
		return Reversal{}, validationError(-1, "payment", "payment is required")
	}
	if p.Reversal != nil {
		return Reversal{}, ErrAlreadyReversed
	}
	switch {
	case strings.TrimSpace(id) == "":
		return Reversal{}, validationError(-1, "reversal_id", "reversal ID is required")
	case strings.TrimSpace(actorID) == "":
		return Reversal{}, validationError(-1, "actor_id", "reversal actor is required")
	case strings.TrimSpace(reason) == "":
		return Reversal{}, validationError(-1, "reason", "reversal reason is required")
	case now.IsZero():
		return Reversal{}, validationError(-1, "reversed_at", "reversal timestamp is required")
	}
	reversal := Reversal{
		ID: strings.TrimSpace(id), PaymentID: p.ID, CompanyID: p.CompanyID,
		ActorID: strings.TrimSpace(actorID), ReversedAt: now.UTC(), Reason: strings.TrimSpace(reason),
		Allocations: make([]Allocation, len(p.Allocations)),
	}
	for i, allocation := range p.Allocations {
		cash, err := money.THB(0).Sub(allocation.Cash)
		if err != nil {
			return Reversal{}, NewValidationError(i, "cash", err)
		}
		withholding, err := money.THB(0).Sub(allocation.ConfirmedWithholding)
		if err != nil {
			return Reversal{}, NewValidationError(i, "confirmed_withholding", err)
		}
		reversal.Allocations[i] = Allocation{
			ID: allocation.ID, AllocatedAt: allocation.AllocatedAt, Document: allocation.Document,
			Cash: cash, ConfirmedWithholding: withholding, WithholdingReference: allocation.WithholdingReference,
		}
	}
	p.Reversal = &reversal
	return reversal, nil
}

func validateTarget(target Target, allocation int) error {
	switch {
	case target.Document.Type != document.TypeExpense && target.Document.Type != document.TypeInvoice:
		return validationError(allocation, "target.type", "payment target must be an expense or invoice")
	case strings.TrimSpace(target.Document.ID) == "":
		return validationError(allocation, "target.id", "target document ID is required")
	case strings.TrimSpace(target.Document.CompanyID) == "":
		return validationError(allocation, "target.company_id", "target company ID is required")
	case target.Document.Type == document.TypeExpense && !target.Approved:
		return validationError(allocation, "target.approved", "payment target must be approved")
	case target.Document.Type == document.TypeInvoice && !target.Issued:
		return validationError(allocation, "target.issued", "payment target must be issued")
	case target.Gross <= 0:
		return validationError(allocation, "target.gross", "target gross must be greater than zero")
	case target.ExpectedWithholding < 0:
		return validationError(allocation, "target.expected_withholding", "expected withholding must not be negative")
	case target.ExpectedWithholding > target.Gross:
		return validationError(allocation, "target.expected_withholding", "expected withholding cannot exceed gross")
	case target.PriorCash < 0:
		return validationError(allocation, "target.prior_cash", "prior cash must not be negative")
	case target.PriorConfirmedWithholding < 0:
		return validationError(allocation, "target.prior_confirmed_withholding", "prior confirmed withholding must not be negative")
	}
	return validateBounds(target, target.PriorCash, target.PriorConfirmedWithholding, allocation)
}

func validateBounds(target Target, cash, withholding money.Money, allocation int) error {
	cashDue, err := target.Gross.Sub(target.ExpectedWithholding)
	if err != nil {
		return NewValidationError(allocation, "target.gross", err)
	}
	if cash > cashDue {
		return validationError(allocation, "cash", "cash %s exceeds outstanding cash %s", cash, cashDue)
	}
	if withholding > target.ExpectedWithholding {
		return validationError(allocation, "confirmed_withholding", "confirmed withholding %s exceeds expected withholding %s", withholding, target.ExpectedWithholding)
	}
	return nil
}

func balance(target Target, cash, withholding money.Money) (Balance, error) {
	cashDue, err := target.Gross.Sub(target.ExpectedWithholding)
	if err != nil {
		return Balance{}, fmt.Errorf("%w: %s", ErrInvalid, err)
	}
	outstandingCash, err := cashDue.Sub(cash)
	if err != nil {
		return Balance{}, NewValidationError(-1, "cash", err)
	}
	outstandingWithholding, err := target.ExpectedWithholding.Sub(withholding)
	if err != nil {
		return Balance{}, NewValidationError(-1, "confirmed_withholding", err)
	}
	status := SettlementPartiallyPaid
	if cash == 0 && withholding == 0 {
		status = SettlementUnpaid
	} else if outstandingCash == 0 && outstandingWithholding == 0 {
		status = SettlementSettled
	}
	return Balance{
		Cash: cash, ConfirmedWithholding: withholding, OutstandingCash: outstandingCash,
		OutstandingWithholding: outstandingWithholding, Status: status,
	}, nil
}

func dateOnly(value time.Time) time.Time {
	year, month, day := value.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}
