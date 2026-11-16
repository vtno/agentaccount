package document

import (
	"errors"
	"fmt"
)

var ErrInvalid = errors.New("invalid document")

// ValidationError identifies the field that caused a document validation failure.
// Line is a zero-based line index, or -1 for a document-level field.
type ValidationError struct {
	Field string
	Line  int
	Cause error
}

func NewValidationError(line int, field string, cause error) *ValidationError {
	return &ValidationError{Field: field, Line: line, Cause: cause}
}

func (e *ValidationError) Error() string {
	if e.Line >= 0 {
		return fmt.Sprintf("lines[%d].%s: %v", e.Line, e.Field, e.Cause)
	}
	return fmt.Sprintf("%s: %v", e.Field, e.Cause)
}

func (e *ValidationError) Unwrap() []error {
	return []error{ErrInvalid, e.Cause}
}

func lineValidationError(line int, field, format string, args ...any) error {
	return NewValidationError(line, field, fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...)))
}
