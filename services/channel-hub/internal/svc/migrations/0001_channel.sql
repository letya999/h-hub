CREATE TABLE inbound_updates (
    id text PRIMARY KEY,
    channel text NOT NULL,
    update_id text NOT NULL,
    external_id text NOT NULL,
    body text NOT NULL,
    job_id text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(channel, update_id),
    kind text NOT NULL DEFAULT 'text',
    chat_id text NOT NULL DEFAULT '',
    topic text NOT NULL DEFAULT '',
    payload text NOT NULL DEFAULT ''
);
CREATE TABLE deliveries (
    id text PRIMARY KEY,
    external_id text NOT NULL,
    kind text NOT NULL,
    body text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    channel text NOT NULL DEFAULT 'mock',
    chat_id text NOT NULL DEFAULT '',
    topic text NOT NULL DEFAULT '',
    intake_id text NOT NULL DEFAULT '',
    telegram_message_id bigint,
    progress boolean NOT NULL DEFAULT false
);
CREATE TABLE mock_outbox (
    seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    delivery_id text NOT NULL UNIQUE REFERENCES deliveries(id),
    external_id text NOT NULL,
    kind text NOT NULL,
    body text NOT NULL,
    sent_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE mock_threads (
    external_id text PRIMARY KEY,
    conversation_id text NOT NULL
);

-- Telegram adapter storage: conversation keys (chat, topic), the
-- durable getUpdates offset, the provider message_id registry for
-- status edits and secret deletes, and the delivery routing columns.
CREATE TABLE tg_threads (
    chat_id text NOT NULL,
    topic text NOT NULL DEFAULT '',
    conversation_id text NOT NULL,
    PRIMARY KEY (chat_id, topic)
);
CREATE TABLE tg_offsets (
    channel text PRIMARY KEY,
    next_offset bigint NOT NULL
);
CREATE TABLE tg_status (
    intake_id text PRIMARY KEY,
    message_id bigint NOT NULL,
    phase text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- request_links: the delivery half of an owner-request pair
-- (phase 10). The link records where a request was delivered and
-- until when a reply routes back; open is derived from timestamps
-- (answered_at IS NULL AND deadline_at > now()), never a flag —
-- retraction only brings the deadline forward (rule 16).
CREATE TABLE request_links (
    request_id  text        PRIMARY KEY,
    delivery_id text        NOT NULL REFERENCES deliveries(id),
    channel     text        NOT NULL,
    external_id text        NOT NULL DEFAULT '',
    chat_id     text        NOT NULL DEFAULT '',
    topic       text        NOT NULL DEFAULT '',
    owner       text        NOT NULL,
    options     jsonb       NOT NULL DEFAULT '[]',
    deadline_at timestamptz NOT NULL,
    answered_at timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    browser_request text NOT NULL DEFAULT '',
    browser_space text NOT NULL DEFAULT ''
);

CREATE UNIQUE INDEX telegram_request_receipt ON deliveries(chat_id, telegram_message_id)
    WHERE channel='telegram' AND kind='request' AND telegram_message_id IS NOT NULL;

CREATE TABLE credential_principals (
    principal text PRIMARY KEY,
    owner text NOT NULL,
    space text NOT NULL,
    channel text NOT NULL,
    peer text NOT NULL,
    UNIQUE(owner, space, channel, peer)
);

CREATE TABLE status_cards (
    channel text NOT NULL,
    operation text NOT NULL,
    external_id text NOT NULL DEFAULT '',
    delivery_id text NOT NULL DEFAULT '',
    revision bigint NOT NULL DEFAULT 0,
    snapshot jsonb NOT NULL,
    step text NOT NULL DEFAULT '',
    notified boolean NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (channel, operation)
);
