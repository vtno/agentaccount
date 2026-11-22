package masterdata

import (
	"crypto/sha256"
	"fmt"
	"strings"
)

type CreateIdempotency struct {
	Key         string
	Fingerprint string
}

func createIdempotency(companyID, operation string, input any, idempotencyKey string) CreateIdempotency {
	key := CreateIdempotency{Key: strings.TrimSpace(idempotencyKey)}
	if key.Key != "" {
		digest := sha256.Sum256(fmt.Appendf(nil, "%s|%s|%#v", companyID, operation, input))
		key.Fingerprint = fmt.Sprintf("%x", digest)
	}
	return key
}
