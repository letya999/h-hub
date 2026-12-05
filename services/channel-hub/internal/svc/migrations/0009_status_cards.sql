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
