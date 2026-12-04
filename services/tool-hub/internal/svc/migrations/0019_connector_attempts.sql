CREATE TABLE connector_attempts (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    approval text NOT NULL,
    digest text NOT NULL,
    connector text REFERENCES connectors(id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);
CREATE INDEX connector_attempts_approval ON connector_attempts (approval,id DESC);
CREATE INDEX connector_attempts_connector ON connector_attempts (connector,id DESC);
