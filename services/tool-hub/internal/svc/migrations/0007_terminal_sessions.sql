CREATE TABLE terminal_sessions (
    id         text PRIMARY KEY,
    owner      text NOT NULL,
    space      text NOT NULL,
    worker     text NOT NULL,
    generation text NOT NULL,
    digest     text NOT NULL,
    cursor     bigint NOT NULL,
    open       boolean NOT NULL DEFAULT true,
    created    timestamptz NOT NULL DEFAULT now()
);
