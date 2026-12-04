-- contract-of: v0.0.17
CREATE TABLE connector_intake (
    request TEXT PRIMARY KEY REFERENCES connector_forms(request) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL,
    browser_ticket BLOB,
    browser_session BLOB,
    pair_failures INTEGER NOT NULL DEFAULT 0,
    form_key BLOB
);
INSERT INTO connector_intake(request,expires_at,browser_ticket,browser_session,pair_failures,form_key)
SELECT f.request,f.expires_at,f.browser_ticket,f.browser_session,f.pair_failures,f.form_key
FROM connector_forms f JOIN fsm_machines m ON m.kind='connector-form' AND m.id=f.request
WHERE m.state NOT IN ('ready','expired','rejected');

ALTER TABLE connector_forms ADD COLUMN browser_receipt BLOB;
UPDATE connector_forms SET browser_receipt=browser_session
WHERE form_loopback=0 AND EXISTS (SELECT 1 FROM fsm_machines m
    WHERE m.kind='connector-form' AND m.id=connector_forms.request AND m.state='ready');

ALTER TABLE connector_forms DROP COLUMN browser_ticket;
ALTER TABLE connector_forms DROP COLUMN browser_session;
ALTER TABLE connector_forms DROP COLUMN pair_failures;
ALTER TABLE connector_forms DROP COLUMN form_key;
