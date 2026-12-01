CREATE TABLE vault_heads (
    owner text NOT NULL,
    space text NOT NULL,
    revision text NOT NULL DEFAULT '',
    PRIMARY KEY (owner, space)
);

CREATE TABLE memory_proposals (
    id text PRIMARY KEY,
    owner text NOT NULL,
    space text NOT NULL,
    job text NOT NULL,
    run text NOT NULL,
    kind text NOT NULL,
    entry text NOT NULL,
    body text NOT NULL,
    base text NOT NULL,
    before_revision text NOT NULL,
    hash text NOT NULL,
    deadline timestamptz NOT NULL,
    approval text UNIQUE
);

CREATE INDEX memory_proposals_scope ON memory_proposals(owner, space);

CREATE TABLE memory_revisions (
    id text PRIMARY KEY,
    sequence bigint GENERATED ALWAYS AS IDENTITY,
    owner text NOT NULL,
    space text NOT NULL,
    entry text NOT NULL,
    hash text NOT NULL,
    job text NOT NULL,
    run text NOT NULL,
    kind text NOT NULL,
    length int NOT NULL
);

CREATE INDEX memory_revisions_scope ON memory_revisions(owner, space, entry, sequence DESC);

CREATE TABLE memory_terms (
    revision text NOT NULL REFERENCES memory_revisions(id),
    term text NOT NULL,
    frequency int NOT NULL,
    PRIMARY KEY (revision, term)
);
