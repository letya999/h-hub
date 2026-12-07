CREATE TABLE memory_candidates (
    revision text NOT NULL,
    topic text NOT NULL,
    summary text NOT NULL,
    source_quote_hash text NOT NULL,
    CONSTRAINT memory_candidates_pkey PRIMARY KEY (revision)
);

CREATE TABLE memory_erasures (
    owner text NOT NULL,
    space text NOT NULL,
    run_hash text NOT NULL,
    line_hash text NOT NULL,
    operation text NOT NULL,
    CONSTRAINT memory_erasures_pkey PRIMARY KEY (owner, space, run_hash, line_hash)
);

CREATE TABLE memory_extractions (
    id text NOT NULL,
    owner text NOT NULL,
    space text NOT NULL,
    run text NOT NULL,
    outcome text DEFAULT ''::text NOT NULL,
    accepted smallint DEFAULT 0 NOT NULL,
    CONSTRAINT memory_extractions_pkey PRIMARY KEY (id)
);

CREATE TABLE memory_facts (
    id text NOT NULL,
    sequence bigint GENERATED ALWAYS AS IDENTITY (SEQUENCE NAME memory_revisions_sequence_seq),
    owner text NOT NULL,
    space text NOT NULL,
    entry text NOT NULL,
    hash text NOT NULL,
    job text NOT NULL,
    run text NOT NULL,
    kind text NOT NULL,
    vault_commit text DEFAULT ''::text NOT NULL,
    file_path text DEFAULT ''::text NOT NULL,
    expires_at timestamp with time zone,
    recorded_at timestamp with time zone DEFAULT now() NOT NULL,
    source_conversation text DEFAULT ''::text NOT NULL,
    CONSTRAINT memory_revisions_pkey PRIMARY KEY (id)
);

CREATE TABLE memory_intents (
    id text NOT NULL,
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
    deadline timestamp with time zone NOT NULL,
    approval text,
    file_path text DEFAULT ''::text NOT NULL,
    summary text DEFAULT ''::text NOT NULL,
    limits jsonb DEFAULT '{}'::jsonb NOT NULL,
    candidate_proof jsonb DEFAULT '{}'::jsonb NOT NULL,
    destination text DEFAULT ''::text NOT NULL,
    source_conversation text DEFAULT ''::text NOT NULL,
    purge_source text DEFAULT ''::text NOT NULL,
    CONSTRAINT memory_proposals_approval_key UNIQUE (approval),
    CONSTRAINT memory_proposals_pkey PRIMARY KEY (id)
);

CREATE TABLE memory_path_use (
    owner text NOT NULL,
    space text NOT NULL,
    run text NOT NULL,
    path text NOT NULL,
    recorded_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT memory_path_use_pkey PRIMARY KEY (owner, space, run, path)
);

CREATE TABLE memory_run_recall (
    owner text NOT NULL,
    space text NOT NULL,
    run text NOT NULL,
    refs jsonb NOT NULL,
    recorded_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT memory_run_recall_pkey PRIMARY KEY (owner, space, run)
);

CREATE TABLE memory_scopes (
    owner text NOT NULL,
    space text NOT NULL,
    revision text DEFAULT ''::text NOT NULL,
    head_commit text DEFAULT ''::text NOT NULL,
    CONSTRAINT vault_heads_pkey PRIMARY KEY (owner, space)
);

CREATE INDEX memory_proposals_scope ON memory_intents USING btree (owner, space);

CREATE INDEX memory_revisions_scope ON memory_facts USING btree (owner, space, entry, sequence DESC);

ALTER TABLE ONLY memory_candidates
    ADD CONSTRAINT memory_candidates_revision_fkey FOREIGN KEY (revision) REFERENCES memory_facts(id);

ALTER TABLE ONLY memory_path_use
    ADD CONSTRAINT memory_path_use_owner_space_run_fkey FOREIGN KEY (owner, space, run) REFERENCES memory_run_recall(owner, space, run) ON DELETE CASCADE;
