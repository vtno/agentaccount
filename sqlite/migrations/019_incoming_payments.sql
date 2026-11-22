DROP TRIGGER payment_allocation_approved_target;
DROP TRIGGER payment_allocation_cash_bound;
DROP TRIGGER payment_allocation_withholding_bound;

ALTER TABLE payments RENAME TO payments_legacy;
ALTER TABLE payment_allocations RENAME TO payment_allocations_legacy;
ALTER TABLE payment_reversals RENAME TO payment_reversals_legacy;
ALTER TABLE payment_reversal_allocations RENAME TO payment_reversal_allocations_legacy;

CREATE TABLE payments (
    id TEXT NOT NULL UNIQUE,
    company_id TEXT NOT NULL,
    revision INTEGER NOT NULL CHECK (revision IN (1, 2)),
    status TEXT NOT NULL CHECK (status IN ('recorded', 'reversed')),
    kind TEXT NOT NULL CHECK (kind IN ('cash_payment', 'withholding_settlement')),
    direction TEXT NOT NULL CHECK (direction IN ('', 'incoming', 'outgoing')),
    payment_date TEXT NOT NULL,
    method TEXT NOT NULL,
    payment_account_id TEXT NOT NULL DEFAULT '',
    reference TEXT NOT NULL,
    cash_satang INTEGER NOT NULL CHECK (cash_satang >= 0),
    idempotency_key TEXT NOT NULL,
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (company_id, id),
    CHECK (
        (kind = 'cash_payment' AND direction IN ('incoming', 'outgoing') AND method != '' AND cash_satang > 0)
        OR (kind = 'withholding_settlement' AND direction = '' AND method = '' AND payment_account_id = '' AND cash_satang = 0)
    )
);
INSERT INTO payments SELECT id, company_id, revision, status, kind, direction, payment_date, method, '', reference,
    cash_satang, idempotency_key, created_by, created_at FROM payments_legacy;

CREATE TABLE payment_allocations (
    id TEXT PRIMARY KEY,
    company_id TEXT NOT NULL,
    payment_id TEXT NOT NULL,
    document_id TEXT NOT NULL,
    document_type TEXT NOT NULL CHECK (document_type IN ('expense', 'invoice')),
    allocation_index INTEGER NOT NULL CHECK (allocation_index >= 0),
    allocated_at TEXT NOT NULL,
    cash_satang INTEGER NOT NULL CHECK (cash_satang >= 0),
    confirmed_withholding_satang INTEGER NOT NULL CHECK (confirmed_withholding_satang >= 0),
    withholding_reference TEXT NOT NULL,
    UNIQUE (company_id, payment_id, allocation_index),
    UNIQUE (company_id, payment_id, id),
    FOREIGN KEY (company_id, payment_id) REFERENCES payments(company_id, id)
);
INSERT INTO payment_allocations SELECT id, company_id, payment_id, document_id, 'expense', allocation_index,
    allocated_at, cash_satang, confirmed_withholding_satang, withholding_reference FROM payment_allocations_legacy;

CREATE TABLE payment_reversals (
    id TEXT PRIMARY KEY,
    company_id TEXT NOT NULL,
    payment_id TEXT NOT NULL UNIQUE,
    actor_id TEXT NOT NULL,
    reversed_at TEXT NOT NULL,
    reason TEXT NOT NULL,
    FOREIGN KEY (company_id, payment_id) REFERENCES payments(company_id, id)
);
INSERT INTO payment_reversals SELECT * FROM payment_reversals_legacy;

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
INSERT INTO payment_reversal_allocations SELECT * FROM payment_reversal_allocations_legacy;

DROP TABLE payment_reversal_allocations_legacy;
DROP TABLE payment_reversals_legacy;
DROP TABLE payment_allocations_legacy;
DROP TABLE payments_legacy;

CREATE INDEX payment_company_date ON payments(company_id, payment_date, id);
CREATE INDEX payment_allocation_document ON payment_allocations(company_id, document_type, document_id, payment_id);
CREATE INDEX payment_reversal_allocation_document ON payment_reversal_allocations(company_id, document_id, payment_id);

CREATE TRIGGER payment_allocation_direction
BEFORE INSERT ON payment_allocations
WHEN (NEW.document_type = 'expense' AND (SELECT direction FROM payments WHERE company_id = NEW.company_id AND id = NEW.payment_id) = 'incoming')
    OR (NEW.document_type = 'invoice' AND (SELECT direction FROM payments WHERE company_id = NEW.company_id AND id = NEW.payment_id) != 'incoming')
BEGIN
    SELECT RAISE(ABORT, 'payment direction does not match allocation target');
END;

CREATE TRIGGER payment_allocation_approved_target
BEFORE INSERT ON payment_allocations
WHEN NEW.document_type = 'expense'
    AND (SELECT status FROM expenses WHERE company_id = NEW.company_id AND id = NEW.document_id) != 'approved'
BEGIN
    SELECT RAISE(ABORT, 'payment target must be approved');
END;

CREATE TRIGGER payment_allocation_issued_target
BEFORE INSERT ON payment_allocations
WHEN NEW.document_type = 'invoice'
    AND (SELECT type || ':' || status FROM sales_documents WHERE company_id = NEW.company_id AND id = NEW.document_id) != 'invoice:issued'
BEGIN
    SELECT RAISE(ABORT, 'payment target must be an issued invoice');
END;

CREATE TRIGGER payment_allocation_cash_bound
BEFORE INSERT ON payment_allocations
WHEN NEW.cash_satang + (
    SELECT COALESCE(SUM(cash_satang), 0) FROM (
        SELECT a.cash_satang FROM payment_allocations a
        JOIN payments p ON p.company_id = a.company_id AND p.id = a.payment_id
        WHERE a.company_id = NEW.company_id AND a.document_id = NEW.document_id AND a.document_type = NEW.document_type
            AND p.direction = (SELECT direction FROM payments WHERE company_id = NEW.company_id AND id = NEW.payment_id)
        UNION ALL
        SELECT r.cash_satang FROM payment_reversal_allocations r
        JOIN payments p ON p.company_id = r.company_id AND p.id = r.payment_id
        WHERE r.company_id = NEW.company_id AND r.document_id = NEW.document_id
            AND p.direction = (SELECT direction FROM payments WHERE company_id = NEW.company_id AND id = NEW.payment_id)
    )
) > CASE NEW.document_type
    WHEN 'expense' THEN (SELECT gross_satang - withholding_satang FROM expenses WHERE company_id = NEW.company_id AND id = NEW.document_id)
    ELSE (SELECT gross_satang - withholding_satang FROM sales_documents WHERE company_id = NEW.company_id AND id = NEW.document_id)
END
BEGIN
    SELECT RAISE(ABORT, 'payment cash exceeds document settlement bound');
END;

CREATE TRIGGER payment_allocation_withholding_bound
BEFORE INSERT ON payment_allocations
WHEN NEW.confirmed_withholding_satang + (
    SELECT COALESCE(SUM(confirmed_withholding_satang), 0) FROM (
        SELECT a.confirmed_withholding_satang FROM payment_allocations a
        JOIN payments p ON p.company_id = a.company_id AND p.id = a.payment_id
        WHERE a.company_id = NEW.company_id AND a.document_id = NEW.document_id AND a.document_type = NEW.document_type
            AND p.direction = (SELECT direction FROM payments WHERE company_id = NEW.company_id AND id = NEW.payment_id)
        UNION ALL
        SELECT r.confirmed_withholding_satang FROM payment_reversal_allocations r
        JOIN payments p ON p.company_id = r.company_id AND p.id = r.payment_id
        WHERE r.company_id = NEW.company_id AND r.document_id = NEW.document_id
            AND p.direction = (SELECT direction FROM payments WHERE company_id = NEW.company_id AND id = NEW.payment_id)
    )
) > CASE NEW.document_type
    WHEN 'expense' THEN (SELECT withholding_satang FROM expenses WHERE company_id = NEW.company_id AND id = NEW.document_id)
    ELSE (SELECT withholding_satang FROM sales_documents WHERE company_id = NEW.company_id AND id = NEW.document_id)
END
BEGIN
    SELECT RAISE(ABORT, 'confirmed withholding exceeds document settlement bound');
END;
