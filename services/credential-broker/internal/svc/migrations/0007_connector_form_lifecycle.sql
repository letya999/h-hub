-- contract-of: v0.0.17
-- Preserve every intake added since the published schema.
INSERT INTO fsm_machines (kind, id, state, deadline_at, deadline_event, deadline_actor, actor)
SELECT 'connector-form', request, state,
       CASE WHEN state IN ('open','pending') THEN expires_at END,
       CASE WHEN state IN ('open','pending') THEN 'expire' END,
       CASE WHEN state IN ('open','pending') THEN 'broker' END,
       'migration'
FROM (
    SELECT request, expires_at,
           CASE WHEN closed_at IS NOT NULL THEN 'rejected'
                WHEN verified_at IS NOT NULL THEN 'ready'
                WHEN submitted_at IS NOT NULL THEN 'pending'
                ELSE 'open' END AS state
    FROM connector_forms
);
INSERT INTO fsm_history (kind, id, from_state, event, to_state, actor)
SELECT kind, id, '', 'migrate', state, actor FROM fsm_machines WHERE kind='connector-form';

CREATE TABLE connector_forms_next (
    request TEXT PRIMARY KEY,
    owner TEXT NOT NULL,
    space TEXT NOT NULL,
    recipe TEXT NOT NULL,
    repository TEXT NOT NULL,
    telegram_user INTEGER NOT NULL,
    telegram_bot INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    fields TEXT NOT NULL,
    browser_ticket BLOB,
    sealed BLOB,
    oauth_profile BLOB,
    oauth_login BLOB,
    oauth_state_hash TEXT
);
INSERT INTO connector_forms_next
SELECT request,owner,space,recipe,repository,telegram_user,telegram_bot,expires_at,fields,
       browser_ticket,sealed,oauth_profile,oauth_login,oauth_state_hash
FROM connector_forms;
DROP TABLE connector_forms;
ALTER TABLE connector_forms_next RENAME TO connector_forms;
CREATE UNIQUE INDEX connector_oauth_state ON connector_forms (oauth_state_hash)
    WHERE oauth_state_hash IS NOT NULL;
