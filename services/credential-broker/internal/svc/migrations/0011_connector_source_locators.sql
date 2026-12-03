ALTER TABLE connector_versions ADD COLUMN source_mode TEXT NOT NULL DEFAULT 'managed'
    CHECK(source_mode IN ('managed','external-managed'));
