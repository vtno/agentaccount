CREATE TABLE registry_entries_new (
    id TEXT PRIMARY KEY,
    company_id TEXT NOT NULL,
    record_type TEXT NOT NULL,
    record_id TEXT NOT NULL,
    document_number TEXT NOT NULL,
    status TEXT NOT NULL,
    occurred_on TEXT NOT NULL,
    source_revision INTEGER NOT NULL,
    UNIQUE (company_id, record_type, record_id)
);
INSERT INTO registry_entries_new SELECT * FROM registry_entries;
DROP TABLE registry_entries;
ALTER TABLE registry_entries_new RENAME TO registry_entries;
CREATE INDEX registry_company_status_date ON registry_entries(company_id, record_type, status, occurred_on);

CREATE TABLE audit_events_new (
    id TEXT PRIMARY KEY,
    company_id TEXT NOT NULL,
    aggregate_type TEXT NOT NULL,
    aggregate_id TEXT NOT NULL,
    action TEXT NOT NULL,
    actor_user_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    request_id TEXT NOT NULL,
    reason TEXT NOT NULL,
    before_status TEXT NOT NULL,
    before_version INTEGER NOT NULL,
    before_document_number TEXT NOT NULL,
    after_status TEXT NOT NULL,
    after_version INTEGER NOT NULL,
    after_document_number TEXT NOT NULL,
    occurred_at TEXT NOT NULL,
    before_json TEXT NOT NULL DEFAULT '{}',
    after_json TEXT NOT NULL DEFAULT '{}'
);
INSERT INTO audit_events_new SELECT * FROM audit_events;
DROP TABLE audit_events;
ALTER TABLE audit_events_new RENAME TO audit_events;
CREATE INDEX audit_company_aggregate ON audit_events(company_id, aggregate_type, aggregate_id, occurred_at, id);

CREATE TABLE idempotency_keys_new (
    company_id TEXT NOT NULL,
    key TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    record_id TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (company_id, key)
);
INSERT INTO idempotency_keys_new SELECT * FROM idempotency_keys;
DROP TABLE idempotency_keys;
ALTER TABLE idempotency_keys_new RENAME TO idempotency_keys;

CREATE TABLE payments (
    id TEXT NOT NULL UNIQUE,
    company_id TEXT NOT NULL,
    revision INTEGER NOT NULL CHECK (revision IN (1, 2)),
    status TEXT NOT NULL CHECK (status IN ('recorded', 'reversed')),
    kind TEXT NOT NULL CHECK (kind IN ('cash_payment', 'withholding_settlement')),
    direction TEXT NOT NULL CHECK (direction IN ('', 'outgoing')),
    payment_date TEXT NOT NULL,
    method TEXT NOT NULL,
    reference TEXT NOT NULL,
    cash_satang INTEGER NOT NULL CHECK (cash_satang >= 0),
    idempotency_key TEXT NOT NULL,
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (company_id, id),
    CHECK (
        (kind = 'cash_payment' AND direction = 'outgoing' AND method != '' AND cash_satang > 0)
        OR (kind = 'withholding_settlement' AND direction = '' AND method = '' AND cash_satang = 0)
    )
);
CREATE INDEX payment_company_date ON payments(company_id, payment_date, id);

CREATE TABLE payment_allocations (
    id TEXT PRIMARY KEY,
    company_id TEXT NOT NULL,
    payment_id TEXT NOT NULL,
    document_id TEXT NOT NULL,
    allocation_index INTEGER NOT NULL CHECK (allocation_index >= 0),
    allocated_at TEXT NOT NULL,
    cash_satang INTEGER NOT NULL CHECK (cash_satang >= 0),
    confirmed_withholding_satang INTEGER NOT NULL CHECK (confirmed_withholding_satang >= 0),
    withholding_reference TEXT NOT NULL,
    UNIQUE (company_id, payment_id, allocation_index),
    UNIQUE (company_id, payment_id, id),
    FOREIGN KEY (company_id, payment_id) REFERENCES payments(company_id, id),
    FOREIGN KEY (company_id, document_id) REFERENCES expenses(company_id, id)
);
CREATE INDEX payment_allocation_document ON payment_allocations(company_id, document_id, payment_id);

CREATE TABLE payment_reversals (
    id TEXT PRIMARY KEY,
    company_id TEXT NOT NULL,
    payment_id TEXT NOT NULL UNIQUE,
    actor_id TEXT NOT NULL,
    reversed_at TEXT NOT NULL,
    reason TEXT NOT NULL,
    FOREIGN KEY (company_id, payment_id) REFERENCES payments(company_id, id)
);

CREATE TABLE payment_reversal_allocations (
    company_id TEXT NOT NULL,
    payment_id TEXT NOT NULL,
    reversal_id TEXT NOT NULL,
    allocation_id TEXT NOT NULL,
    document_id TEXT NOT NULL,
    allocation_index INTEGER NOT NULL CHECK (allocation_index >= 0),
    allocated_at TEXT NOT NULL,
    cash_satang INTEGER NOT NULL CHECK (cash_satang <= 0),
    confirmed_withholding_satang INTEGER NOT NULL CHECK (confirmed_withholding_satang <= 0),
    withholding_reference TEXT NOT NULL,
    PRIMARY KEY (reversal_id, allocation_id),
    UNIQUE (reversal_id, allocation_index),
    FOREIGN KEY (company_id, payment_id) REFERENCES payments(company_id, id),
    FOREIGN KEY (company_id, payment_id, allocation_id) REFERENCES payment_allocations(company_id, payment_id, id),
    FOREIGN KEY (reversal_id) REFERENCES payment_reversals(id)
);
CREATE INDEX payment_reversal_allocation_document ON payment_reversal_allocations(company_id, document_id, payment_id);

CREATE TRIGGER payment_allocation_approved_target
BEFORE INSERT ON payment_allocations
WHEN (SELECT status FROM expenses WHERE company_id = NEW.company_id AND id = NEW.document_id) != 'approved'
BEGIN
    SELECT RAISE(ABORT, 'payment target must be approved');
END;

CREATE TRIGGER payment_allocation_cash_bound
BEFORE INSERT ON payment_allocations
WHEN NEW.cash_satang + (
    SELECT COALESCE(SUM(cash_satang), 0) FROM (
        SELECT cash_satang FROM payment_allocations
        WHERE company_id = NEW.company_id AND document_id = NEW.document_id
        UNION ALL
        SELECT cash_satang FROM payment_reversal_allocations
        WHERE company_id = NEW.company_id AND document_id = NEW.document_id
    )
) > (SELECT gross_satang - withholding_satang FROM expenses WHERE company_id = NEW.company_id AND id = NEW.document_id)
BEGIN
    SELECT RAISE(ABORT, 'payment cash exceeds expense settlement bound');
END;

CREATE TRIGGER payment_allocation_withholding_bound
BEFORE INSERT ON payment_allocations
WHEN NEW.confirmed_withholding_satang + (
    SELECT COALESCE(SUM(confirmed_withholding_satang), 0) FROM (
        SELECT confirmed_withholding_satang FROM payment_allocations
        WHERE company_id = NEW.company_id AND document_id = NEW.document_id
        UNION ALL
        SELECT confirmed_withholding_satang FROM payment_reversal_allocations
        WHERE company_id = NEW.company_id AND document_id = NEW.document_id
    )
) > (SELECT withholding_satang FROM expenses WHERE company_id = NEW.company_id AND id = NEW.document_id)
BEGIN
    SELECT RAISE(ABORT, 'confirmed withholding exceeds expense settlement bound');
END;
