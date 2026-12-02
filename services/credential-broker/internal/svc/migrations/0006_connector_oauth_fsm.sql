ALTER TABLE connector_forms ADD COLUMN oauth_profile BLOB;
ALTER TABLE connector_forms ADD COLUMN oauth_login BLOB;
ALTER TABLE connector_forms ADD COLUMN oauth_state_hash TEXT;
CREATE UNIQUE INDEX connector_oauth_state ON connector_forms (oauth_state_hash)
    WHERE oauth_state_hash IS NOT NULL;

CREATE TABLE fsm_machines (
    kind TEXT NOT NULL,
    id TEXT NOT NULL,
    state TEXT NOT NULL,
    deadline_at INTEGER,
    deadline_event TEXT,
    deadline_actor TEXT,
    actor TEXT NOT NULL,
    version INTEGER NOT NULL DEFAULT 1,
    updated_at INTEGER NOT NULL DEFAULT (unixepoch()),
    PRIMARY KEY (kind, id)
);
CREATE INDEX fsm_machines_due ON fsm_machines (kind, deadline_at) WHERE deadline_at IS NOT NULL;

CREATE TABLE fsm_history (
    seq INTEGER PRIMARY KEY,
    kind TEXT NOT NULL,
    id TEXT NOT NULL,
    from_state TEXT NOT NULL,
    event TEXT NOT NULL,
    to_state TEXT NOT NULL,
    actor TEXT NOT NULL,
    at INTEGER NOT NULL DEFAULT (unixepoch())
);

CREATE TABLE fsm_outbox (
    seq INTEGER PRIMARY KEY,
    kind TEXT NOT NULL,
    machine_id TEXT NOT NULL,
    topic TEXT NOT NULL,
    payload BLOB,
    done_at INTEGER,
    due_at INTEGER NOT NULL DEFAULT (unixepoch()),
    created_at INTEGER NOT NULL DEFAULT (unixepoch())
);
