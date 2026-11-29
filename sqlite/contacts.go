package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"agentaccount/party"
)

var _ party.ContactStore = (*Store)(nil)

func (s *Store) ListContacts(ctx context.Context, companyID string) ([]party.Contact, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, company_id, role, legal_name, display_name, tax_id, branch, address,
		email, phone, default_payment_terms, version, created_at, updated_at FROM contacts
		WHERE company_id = ? ORDER BY display_name, legal_name, id`, companyID)
	if err != nil {
		return nil, fmt.Errorf("list contacts: %w", err)
	}
	defer rows.Close()
	contacts := make([]party.Contact, 0)
	for rows.Next() {
		contact, err := scanContact(rows)
		if err != nil {
			return nil, err
		}
		contacts = append(contacts, contact)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return contacts, nil
}

func (s *Store) CreateContact(ctx context.Context, contact party.Contact, key party.ContactIdempotency) (party.Contact, error) {
	contact = contact.Normalize()
	if err := contact.Validate(); err != nil {
		return party.Contact{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return party.Contact{}, err
	}
	defer tx.Rollback()
	if replay, ok, err := replayContactTx(ctx, tx, contact.CompanyID, key); err != nil || ok {
		return replay, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO contacts (id, company_id, role, legal_name, display_name, tax_id, branch,
		address, email, phone, default_payment_terms, version, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		contact.ID, contact.CompanyID, contact.Role, contact.LegalName, contact.DisplayName, contact.TaxID, contact.Branch,
		contact.Address, contact.Email, contact.Phone, contact.DefaultPaymentTerms, contact.Version,
		timeString(contact.CreatedAt), timeString(contact.UpdatedAt))
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return party.Contact{}, party.ErrConflict
		}
		return party.Contact{}, fmt.Errorf("create contact: %w", err)
	}
	if key.Key != "" {
		responseJSON, err := json.Marshal(contact)
		if err != nil {
			return party.Contact{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO idempotency_keys (company_id, key, fingerprint, record_id, created_at, response_json)
			VALUES (?, ?, ?, ?, ?, ?)`, contact.CompanyID, key.Key, key.Fingerprint, contact.ID, timeString(contact.CreatedAt), responseJSON); err != nil {
			if strings.Contains(err.Error(), "UNIQUE constraint failed") {
				tx.Rollback()
				replayed, _, replayErr := replayContactTx(ctx, s.db, contact.CompanyID, key)
				if replayErr == nil {
					return replayed, nil
				}
				return party.Contact{}, replayErr
			}
			return party.Contact{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return party.Contact{}, err
	}
	return contact, nil
}

func replayContactTx(ctx context.Context, q querier, companyID string, key party.ContactIdempotency) (party.Contact, bool, error) {
	if key.Key == "" {
		return party.Contact{}, false, nil
	}
	var fingerprint, responseJSON string
	err := q.QueryRowContext(ctx, `SELECT fingerprint, response_json FROM idempotency_keys WHERE company_id = ? AND key = ?`, companyID, key.Key).Scan(&fingerprint, &responseJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return party.Contact{}, false, nil
	}
	if err != nil {
		return party.Contact{}, false, err
	}
	if fingerprint != key.Fingerprint || responseJSON == "" {
		return party.Contact{}, false, party.ErrConflict
	}
	var replay party.Contact
	if err := json.Unmarshal([]byte(responseJSON), &replay); err != nil {
		return party.Contact{}, false, fmt.Errorf("decode idempotent contact result: %w", err)
	}
	return replay, true, nil
}

type contactScanner interface {
	Scan(dest ...any) error
}

func scanContact(row contactScanner) (party.Contact, error) {
	var contact party.Contact
	var createdAt, updatedAt string
	if err := row.Scan(&contact.ID, &contact.CompanyID, &contact.Role, &contact.LegalName, &contact.DisplayName,
		&contact.TaxID, &contact.Branch, &contact.Address, &contact.Email, &contact.Phone, &contact.DefaultPaymentTerms,
		&contact.Version, &createdAt, &updatedAt); err != nil {
		return party.Contact{}, err
	}
	var err error
	if contact.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt); err != nil {
		return party.Contact{}, fmt.Errorf("parse contact creation time: %w", err)
	}
	if contact.UpdatedAt, err = time.Parse(time.RFC3339Nano, updatedAt); err != nil {
		return party.Contact{}, fmt.Errorf("parse contact update time: %w", err)
	}
	return contact, contact.Validate()
}
