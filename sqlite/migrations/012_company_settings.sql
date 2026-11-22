ALTER TABLE company_profiles ADD COLUMN currency TEXT NOT NULL DEFAULT 'THB';
ALTER TABLE company_profiles ADD COLUMN time_zone TEXT NOT NULL DEFAULT 'Asia/Bangkok';
ALTER TABLE company_profiles ADD COLUMN contact_email TEXT NOT NULL DEFAULT '';
ALTER TABLE company_profiles ADD COLUMN website TEXT NOT NULL DEFAULT '';
ALTER TABLE company_profiles ADD COLUMN version INTEGER NOT NULL DEFAULT 1 CHECK (version > 0);
ALTER TABLE company_profiles ADD COLUMN created_at TEXT NOT NULL DEFAULT '1970-01-01T00:00:00Z';
ALTER TABLE company_profiles ADD COLUMN updated_at TEXT NOT NULL DEFAULT '1970-01-01T00:00:00Z';

ALTER TABLE numbering_policies ADD COLUMN format_version INTEGER NOT NULL DEFAULT 1 CHECK (format_version > 0);
