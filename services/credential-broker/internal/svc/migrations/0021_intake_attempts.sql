-- contract-of: v0.0.17
ALTER TABLE connector_intake ADD COLUMN method TEXT NOT NULL DEFAULT ''
    CHECK(method IN ('','paste','authorization-code','device'));

CREATE TABLE connector_paste_attempts (
    id TEXT PRIMARY KEY,
    request TEXT NOT NULL UNIQUE REFERENCES connector_intake(request) ON DELETE CASCADE
);
CREATE TABLE connector_code_attempts (
    id TEXT PRIMARY KEY,
    request TEXT NOT NULL UNIQUE REFERENCES connector_intake(request) ON DELETE CASCADE,
    login BLOB,
    state_hash TEXT UNIQUE
);
CREATE TABLE connector_device_attempts (
    id TEXT PRIMARY KEY,
    request TEXT NOT NULL UNIQUE REFERENCES connector_intake(request) ON DELETE CASCADE,
    login BLOB,
    next_poll INTEGER
);
CREATE INDEX connector_device_attempts_due ON connector_device_attempts(next_poll) WHERE next_poll IS NOT NULL;

DROP INDEX connector_oauth_state;
DROP INDEX connector_device_due;
ALTER TABLE connector_forms DROP COLUMN oauth_login;
ALTER TABLE connector_forms DROP COLUMN oauth_state_hash;
ALTER TABLE connector_forms DROP COLUMN device_login;
ALTER TABLE connector_forms DROP COLUMN device_next_poll;
DELETE FROM fsm_machines WHERE kind='connector-oauth' AND NOT EXISTS (
    SELECT 1 FROM fsm_machines parent WHERE parent.kind='connector-form'
    AND parent.id=fsm_machines.id AND parent.state='ready'
);
