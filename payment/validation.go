package payment

import "fmt"

// ValidationError identifies the field that caused a payment validation failure.
// Allocation is a zero-based allocation index, or -1 for a payment-level field.
type ValidationError struct {
	Field      string
	Allocation int
	Cause      error
}

func NewValidationError(allocation int, field string, cause error) *ValidationError {
	return &ValidationError{Field: field, Allocation: allocation, Cause: cause}
}

func (e *ValidationError) Error() string {
	if e.Allocation >= 0 {
		return fmt.Sprintf("allocations[%d].%s: %v", e.Allocation, e.Field, e.Cause)
	}
	return fmt.Sprintf("%s: %v", e.Field, e.Cause)
}

func (e *ValidationError) Unwrap() []error {
	return []error{ErrInvalid, e.Cause}
}

func validationError(allocation int, field, format string, args ...any) error {
	return NewValidationError(allocation, field, fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...)))
}
