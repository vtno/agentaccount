ALTER TABLE audit_events ADD COLUMN before_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE audit_events ADD COLUMN after_json TEXT NOT NULL DEFAULT '{}';
