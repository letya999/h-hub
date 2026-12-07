CREATE TABLE IF NOT EXISTS nonces (
    sub   text NOT NULL,
    nonce text NOT NULL,
    exp   timestamptz NOT NULL,
    PRIMARY KEY (sub, nonce)
);

CREATE TABLE IF NOT EXISTS operator_audit (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner       text NOT NULL,
    audience    text NOT NULL,
    operation   text NOT NULL,
    at          timestamptz NOT NULL DEFAULT now(),
    space       text NOT NULL DEFAULT ''
);

CREATE TABLE principals (
    id text PRIMARY KEY,
    space text NOT NULL UNIQUE
);
CREATE TABLE link_codes (
    hash bytea PRIMARY KEY,
    owner text NOT NULL REFERENCES principals(id),
    sealed bytea NOT NULL,
    expires_at timestamptz NOT NULL
);
CREATE UNIQUE INDEX link_codes_one_pending ON link_codes(owner);
CREATE TABLE channel_links (
    channel text NOT NULL,
    external_id text NOT NULL,
    owner text NOT NULL REFERENCES principals(id),
    PRIMARY KEY(channel, external_id)
);

CREATE TABLE signing_keys (
    purpose text PRIMARY KEY,
    kid text NOT NULL,
    sealed bytea NOT NULL,
    pub bytea NOT NULL
);

CREATE INDEX link_codes_expiry ON link_codes(expires_at);
