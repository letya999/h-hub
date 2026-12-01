CREATE TABLE channel_conversations (
    ordinal      bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    channel      text NOT NULL CHECK (channel IN ('mock', 'telegram')),
    peer         text NOT NULL,
    topic        text NOT NULL,
    conversation text NOT NULL,
    UNIQUE (channel, peer, topic, conversation)
);
CREATE INDEX channel_conversations_address
    ON channel_conversations (channel, peer, topic, ordinal DESC);
CREATE INDEX channel_conversations_id ON channel_conversations (conversation);
