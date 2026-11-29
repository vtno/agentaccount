ALTER TABLE numbering_policies ADD COLUMN id TEXT NOT NULL DEFAULT '';
ALTER TABLE numbering_policies ADD COLUMN created_at TEXT NOT NULL DEFAULT '';
ALTER TABLE numbering_policies ADD COLUMN updated_at TEXT NOT NULL DEFAULT '';

UPDATE numbering_policies
SET id = 'num_' || lower(hex(randomblob(16))),
    created_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now'),
    updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
WHERE id = '';

CREATE UNIQUE INDEX numbering_policies_id ON numbering_policies(id);
