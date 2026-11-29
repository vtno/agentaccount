CREATE TABLE numbering_sequences (
    company_id TEXT NOT NULL,
    document_type TEXT NOT NULL,
    period TEXT NOT NULL,
    next_value INTEGER NOT NULL CHECK (next_value > 1),
    PRIMARY KEY (company_id, document_type, period)
);
