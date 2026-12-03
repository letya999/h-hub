ALTER TABLE connector_forms ADD COLUMN form_definition TEXT NOT NULL DEFAULT '';
ALTER TABLE connector_forms ADD COLUMN form_key BLOB;
ALTER TABLE connector_forms ADD COLUMN form_loopback INTEGER NOT NULL DEFAULT 0;
