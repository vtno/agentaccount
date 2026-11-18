package purchase

import (
	"errors"
	"fmt"
	"strings"

	"agentaccount/document"
)

// ValidationError identifies the field that caused a purchase validation failure.
// Line is a zero-based line index, or -1 for an order- or receipt-level field.
type ValidationError struct {
	Field string
	Line  int
	Cause error
}

func NewValidationError(line int, field string, cause error) *ValidationError {
	return &ValidationError{Field: field, Line: line, Cause: cause}
}

func (e *ValidationError) Error() string {
	return document.NewValidationError(e.Line, e.Field, e.Cause).Error()
}

func (e *ValidationError) Unwrap() []error {
	return []error{ErrInvalid, e.Cause}
}

func validationError(line int, field, format string, args ...any) error {
	return NewValidationError(line, field, fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...)))
}

func purchaseValidationError(err error) error {
	if err == nil {
		return nil
	}
	var validation *document.ValidationError
	if !errors.As(err, &validation) {
		return err
	}
	cause := validation.Cause
	if errors.Is(cause, document.ErrInvalid) {
		message := strings.TrimPrefix(cause.Error(), document.ErrInvalid.Error()+": ")
		cause = fmt.Errorf("%w: %s", ErrInvalid, message)
	}
	return NewValidationError(validation.Line, validation.Field, cause)
}

func purchaseLineValidationError(err error, line int) error {
	err = purchaseValidationError(err)
	var validation *ValidationError
	if errors.As(err, &validation) {
		return NewValidationError(line, validation.Field, validation.Cause)
	}
	return err
}
