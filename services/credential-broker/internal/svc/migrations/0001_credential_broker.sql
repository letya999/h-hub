CREATE TABLE audit_events(
  seq    INTEGER PRIMARY KEY AUTOINCREMENT,
  at     TEXT NOT NULL DEFAULT (datetime('now')),
  actor  TEXT NOT NULL,
  event  TEXT NOT NULL,
  ref    TEXT NOT NULL DEFAULT '',
  detail TEXT NOT NULL DEFAULT ''
);

CREATE TABLE connector_accounts (
    id TEXT PRIMARY KEY,
    owner TEXT NOT NULL,
    space TEXT NOT NULL,
    provider TEXT NOT NULL,
    purpose TEXT NOT NULL,
    source TEXT NOT NULL,
    active_version TEXT
, provider_account TEXT NOT NULL DEFAULT '', provider_label TEXT NOT NULL DEFAULT '');

CREATE TABLE connector_bindings (
    request TEXT PRIMARY KEY REFERENCES connector_forms(request),
    account TEXT NOT NULL REFERENCES connector_accounts(id),
    candidate_version TEXT NOT NULL REFERENCES connector_versions(id)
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

CREATE TABLE "connector_forms" (
    request TEXT PRIMARY KEY,
    owner TEXT NOT NULL,
    space TEXT NOT NULL,
    recipe TEXT NOT NULL,
    credential_scope TEXT NOT NULL,
    expires_at INTEGER NOT NULL,
    fields TEXT NOT NULL,
    oauth_profile BLOB,
    binding_plan TEXT NOT NULL DEFAULT '', form_definition TEXT NOT NULL DEFAULT '', form_loopback INTEGER NOT NULL DEFAULT 0, recovery_disposition TEXT NOT NULL DEFAULT '', oauth_return_hash TEXT, oauth_return_proof TEXT, attempt_revision INTEGER NOT NULL DEFAULT 0, needed_field TEXT NOT NULL DEFAULT '', received_fields TEXT NOT NULL DEFAULT '', verification_reason TEXT NOT NULL DEFAULT '', browser_receipt BLOB, principal TEXT NOT NULL DEFAULT '');

CREATE TABLE connector_intake (
    request TEXT PRIMARY KEY REFERENCES connector_forms(request) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL,
    browser_ticket BLOB,
    browser_session BLOB,
    pair_failures INTEGER NOT NULL DEFAULT 0,
    form_key BLOB
, method TEXT NOT NULL DEFAULT ''
    CHECK(method IN ('','paste','authorization-code','device')));

CREATE TABLE connector_paste_attempts (
    id TEXT PRIMARY KEY,
    request TEXT NOT NULL UNIQUE REFERENCES connector_intake(request) ON DELETE CASCADE
);

CREATE TABLE connector_versions (
    id TEXT PRIMARY KEY,
    account TEXT NOT NULL REFERENCES connector_accounts(id),
    source_item TEXT NOT NULL,
    seal_context TEXT NOT NULL,
    material BLOB
, source_mode TEXT NOT NULL DEFAULT 'managed'
    CHECK(source_mode IN ('managed','external-managed')));

CREATE TABLE credentials(
  ref        TEXT PRIMARY KEY,
  name       TEXT NOT NULL,
  type       TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT (datetime('now'))
);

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

CREATE TABLE issue_decisions (
    id TEXT PRIMARY KEY,
    binding TEXT NOT NULL REFERENCES connector_bindings(request),
    version TEXT NOT NULL REFERENCES connector_versions(id),
    consumer TEXT NOT NULL,
    recipient TEXT NOT NULL,
    operation TEXT NOT NULL,
    route TEXT NOT NULL,
    passport TEXT NOT NULL,
    capability TEXT NOT NULL,
    mode TEXT NOT NULL,
    authorized_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);

CREATE TABLE meta(
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE "outcomes" (
    decision TEXT NOT NULL REFERENCES issue_decisions(id),
    result TEXT NOT NULL CHECK(result IN ('succeeded','rejected','uncertain')),
    actor TEXT NOT NULL,
    observed_at INTEGER NOT NULL,
    verification TEXT NOT NULL DEFAULT ''
        CHECK(verification IN ('','authenticated','confirmed','unavailable','review-required','needs-field','insufficient-rights')),
    PRIMARY KEY(decision,result)
);

CREATE TABLE skill_bindings (
    owner TEXT NOT NULL,
    space TEXT NOT NULL,
    skill TEXT NOT NULL,
    revision TEXT NOT NULL,
    script TEXT NOT NULL,
    slot TEXT NOT NULL,
    ref TEXT NOT NULL REFERENCES credentials(ref), version INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY(owner, space, skill, revision, script, slot)
);

CREATE TABLE versions(
  ref        TEXT NOT NULL REFERENCES credentials(ref),
  version    INTEGER NOT NULL,
  sealed     BLOB NOT NULL,
  kid        TEXT NOT NULL,
  deleted_at TEXT,
  created_at TEXT NOT NULL DEFAULT (datetime('now')),
  PRIMARY KEY (ref, version)
);

CREATE INDEX connector_account_scope ON connector_accounts(owner,space,provider,purpose);

CREATE INDEX connector_bindings_account ON connector_bindings(account);

CREATE INDEX connector_device_attempts_due ON connector_device_attempts(next_poll) WHERE next_poll IS NOT NULL;

CREATE INDEX connector_oauth_return ON connector_forms(oauth_return_hash);

CREATE INDEX fsm_machines_due ON fsm_machines (kind, deadline_at) WHERE deadline_at IS NOT NULL;

INSERT INTO meta(key,value) VALUES ('schema_version','0');
