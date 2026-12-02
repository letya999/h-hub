CREATE TABLE connector_forms (
    request TEXT PRIMARY KEY,
    owner TEXT NOT NULL,
    space TEXT NOT NULL,
    recipe TEXT NOT NULL,
    repository TEXT NOT NULL,
    telegram_user INTEGER NOT NULL,
    telegram_bot INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    submitted_at INTEGER,
    verified_at INTEGER,
    closed_at INTEGER,
    browser_ticket BLOB,
    sealed BLOB,
    CHECK ((submitted_at IS NOT NULL AND closed_at IS NULL) = (sealed IS NOT NULL)),
    CHECK (verified_at IS NULL OR submitted_at IS NOT NULL)
);
