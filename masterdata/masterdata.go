package masterdata

import (
	"fmt"
	"time"

	"agentaccount/party"
)

type Clock interface {
	Now() time.Time
}

type IDGenerator interface {
	NewID() (string, error)
}

func validateIdentity(id, companyID string, version uint64, createdAt, updatedAt time.Time) error {
	if id == "" {
		return invalid("id", "id is required")
	}
	if companyID == "" {
		return invalid("company_id", "company_id is required")
	}
	if version == 0 {
		return invalid("version", "version must be positive")
	}
	if createdAt.IsZero() {
		return invalid("created_at", "created_at is required")
	}
	if updatedAt.IsZero() {
		return invalid("updated_at", "updated_at is required")
	}
	return nil
}

func invalid(field, format string, args ...any) error {
	return party.NewValidationError(field, fmt.Errorf("%w: %s", party.ErrInvalid, fmt.Sprintf(format, args...)))
}
