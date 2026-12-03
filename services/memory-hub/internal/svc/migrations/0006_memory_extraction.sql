CREATE TABLE memory_extractions (
    id text PRIMARY KEY,
    owner text NOT NULL,
    space text NOT NULL,
    run text NOT NULL,
    outcome text NOT NULL DEFAULT '',
    accepted smallint NOT NULL DEFAULT 0
);

CREATE TABLE memory_candidates (
    revision text PRIMARY KEY REFERENCES memory_revisions(id),
    topic text NOT NULL,
    summary text NOT NULL,
    source_quote_hash text NOT NULL
);

ALTER TABLE memory_proposals ADD COLUMN candidate_proof jsonb NOT NULL DEFAULT '{}'::jsonb;
