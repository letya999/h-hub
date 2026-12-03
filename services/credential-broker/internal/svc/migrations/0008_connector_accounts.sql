-- contract-of: v0.0.17
-- Move intake material to the account that supplies its bound recipients.
CREATE TABLE connector_accounts (
    id TEXT PRIMARY KEY,
    owner TEXT NOT NULL,
    space TEXT NOT NULL,
    provider TEXT NOT NULL,
    purpose TEXT NOT NULL,
    source TEXT NOT NULL,
    active_version TEXT
);
CREATE TABLE connector_versions (
    id TEXT PRIMARY KEY,
    account TEXT NOT NULL REFERENCES connector_accounts(id),
    source_item TEXT NOT NULL,
    seal_context TEXT NOT NULL,
    material BLOB
);
CREATE TABLE connector_bindings (
    request TEXT PRIMARY KEY REFERENCES connector_forms(request),
    account TEXT NOT NULL REFERENCES connector_accounts(id),
    candidate_version TEXT NOT NULL REFERENCES connector_versions(id)
);
CREATE INDEX connector_bindings_account ON connector_bindings(account);
CREATE INDEX connector_account_scope ON connector_accounts(owner,space,provider,purpose);

CREATE TEMP TABLE migrate_connector_material AS
SELECT f.request, f.owner, f.space, f.recipe, f.repository, f.expires_at, f.sealed, m.state,
       'account-' || lower(hex(randomblob(16))) AS account,
       'version-' || lower(hex(randomblob(16))) AS version
FROM connector_forms f JOIN fsm_machines m ON m.kind='connector-form' AND m.id=f.request
WHERE f.sealed IS NOT NULL AND m.state IN ('pending','ready');

INSERT INTO connector_accounts (id,owner,space,provider,purpose,source,active_version)
SELECT account,owner,space,recipe,repository,'sqlcipher',CASE WHEN state='ready' THEN version END
FROM migrate_connector_material;
INSERT INTO connector_versions (id,account,source_item,seal_context,material)
SELECT version,account,version,request,sealed FROM migrate_connector_material;
INSERT INTO connector_bindings (request,account,candidate_version)
SELECT request,account,version FROM migrate_connector_material;

INSERT INTO fsm_machines (kind,id,state,deadline_at,deadline_event,deadline_actor,actor)
SELECT 'credential-version',version,CASE WHEN state='ready' THEN 'published' ELSE 'staged' END,
       CASE WHEN state='pending' THEN expires_at END,CASE WHEN state='pending' THEN 'expire' END,
       CASE WHEN state='pending' THEN 'broker' END,'migration' FROM migrate_connector_material;
INSERT INTO fsm_machines (kind,id,state,deadline_at,deadline_event,deadline_actor,actor)
SELECT 'credential-binding',request,CASE WHEN state='ready' THEN 'active' ELSE 'pending' END,
       CASE WHEN state='pending' THEN expires_at END,CASE WHEN state='pending' THEN 'expire' END,
       CASE WHEN state='pending' THEN 'broker' END,'migration' FROM migrate_connector_material;
INSERT INTO fsm_history (kind,id,from_state,event,to_state,actor)
SELECT kind,id,'','migrate',state,actor FROM fsm_machines WHERE kind IN ('credential-version','credential-binding');

DROP TABLE migrate_connector_material;
ALTER TABLE connector_forms DROP COLUMN sealed;
