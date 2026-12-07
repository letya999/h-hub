CREATE TABLE connector_attempts (
    id bigint GENERATED ALWAYS AS IDENTITY,
    approval text NOT NULL,
    digest text NOT NULL,
    connector text,
    expires_at timestamp with time zone NOT NULL,
    CONSTRAINT connector_attempts_pkey PRIMARY KEY (id)
);

CREATE TABLE connector_journal (
    connector text NOT NULL,
    seq bigint GENERATED ALWAYS AS IDENTITY,
    entry text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT connector_journal_pkey PRIMARY KEY (connector, seq)
);

CREATE TABLE connector_resources (
    connector text NOT NULL,
    kind text NOT NULL,
    ref text NOT NULL,
    generation text DEFAULT ''::text NOT NULL,
    lease text DEFAULT ''::text NOT NULL,
    cleared_at timestamp with time zone,
    CONSTRAINT connector_resources_pkey PRIMARY KEY (connector, kind, ref)
);

CREATE TABLE connector_slots (
    owner text NOT NULL,
    space text NOT NULL,
    target text NOT NULL,
    connector text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT connector_slots_pkey PRIMARY KEY (owner, space, target)
);

CREATE TABLE connector_zero_receipts (
    connector text NOT NULL,
    payload jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT connector_zero_receipts_pkey PRIMARY KEY (connector)
);

CREATE TABLE connectors (
    id text NOT NULL,
    owner text NOT NULL,
    space text NOT NULL,
    target text NOT NULL,
    recipe_key text NOT NULL,
    request_id text DEFAULT ''::text NOT NULL,
    inventory text DEFAULT ''::text NOT NULL,
    inventory_tools jsonb DEFAULT '{}'::jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    inventory_schemas jsonb,
    credential_scope text DEFAULT ''::text NOT NULL,
    credential_fields text DEFAULT ''::text NOT NULL,
    draft jsonb,
    CONSTRAINT connectors_pkey PRIMARY KEY (id)
);

CREATE TABLE memory_run_taint (
    run text NOT NULL,
    CONSTRAINT memory_run_taint_pkey PRIMARY KEY (run)
);

CREATE TABLE owner_requests (
    id text NOT NULL,
    owner text NOT NULL,
    space text NOT NULL,
    channel text DEFAULT ''::text NOT NULL,
    external_id text DEFAULT ''::text NOT NULL,
    chat_id text DEFAULT ''::text NOT NULL,
    topic text DEFAULT ''::text NOT NULL,
    conversation text DEFAULT ''::text NOT NULL,
    job text DEFAULT ''::text NOT NULL,
    run text DEFAULT ''::text NOT NULL,
    kind text NOT NULL,
    prompt text NOT NULL,
    options jsonb DEFAULT '[]'::jsonb NOT NULL,
    answer text DEFAULT ''::text NOT NULL,
    answered_by text DEFAULT ''::text NOT NULL,
    delivery_id text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    action_key text DEFAULT ''::text NOT NULL,
    action_used_at timestamp with time zone,
    action_result text DEFAULT ''::text NOT NULL,
    CONSTRAINT owner_requests_pkey PRIMARY KEY (id)
);

CREATE TABLE projection_cache (
    digest text NOT NULL,
    space text NOT NULL,
    projection jsonb NOT NULL,
    created timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT projection_cache_pkey PRIMARY KEY (digest)
);

CREATE TABLE receipts (
    seq bigint NOT NULL,
    space text NOT NULL,
    run text NOT NULL,
    job text NOT NULL,
    req_digest text NOT NULL,
    spec_digest text NOT NULL,
    toolset text NOT NULL,
    tool text NOT NULL,
    caps jsonb NOT NULL,
    allowed boolean NOT NULL,
    reason text DEFAULT ''::text NOT NULL,
    created timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT receipts_pkey PRIMARY KEY (seq)
);

CREATE SEQUENCE receipts_seq_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE receipts_seq_seq OWNED BY receipts.seq;

CREATE TABLE recipe_catalog (
    registry text NOT NULL,
    name text NOT NULL,
    version text NOT NULL,
    digest text NOT NULL,
    recipe jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    reviewed_by text,
    reviewed_at timestamp with time zone,
    supersedes text,
    source_key text DEFAULT ''::text NOT NULL,
    provenance text DEFAULT ''::text NOT NULL,
    source_revision text DEFAULT ''::text NOT NULL,
    differences jsonb DEFAULT '[]'::jsonb NOT NULL,
    recipe_ref text GENERATED ALWAYS AS (((((registry || ':'::text) || name) || '@'::text) || version)) STORED,
    CONSTRAINT recipe_catalog_pkey PRIMARY KEY (registry, name, version)
);

CREATE TABLE skill_change_receipts (
    space text NOT NULL,
    key text NOT NULL,
    digest text NOT NULL,
    response jsonb NOT NULL,
    CONSTRAINT skill_change_receipts_pkey PRIMARY KEY (space, key)
);

CREATE TABLE skill_choices (
    space text NOT NULL,
    name text NOT NULL,
    origin text NOT NULL,
    CONSTRAINT skill_choices_pkey PRIMARY KEY (space, name)
);

CREATE TABLE skill_imports (
    space text NOT NULL,
    sources jsonb NOT NULL,
    CONSTRAINT skill_imports_pkey PRIMARY KEY (space)
);

CREATE TABLE skill_registry_cutover (
    singleton boolean NOT NULL,
    CONSTRAINT skill_registry_cutover_singleton_check CHECK (singleton),
    CONSTRAINT skill_registry_cutover_pkey PRIMARY KEY (singleton)
);

CREATE TABLE skill_revisions (
    space text NOT NULL,
    name text NOT NULL,
    origin text NOT NULL,
    revision text NOT NULL,
    metadata jsonb NOT NULL,
    content jsonb NOT NULL,
    search tsvector NOT NULL,
    file_digest text,
    CONSTRAINT skill_revisions_check CHECK (((file_digest IS NULL) OR (file_digest = revision))),
    CONSTRAINT skill_revisions_pkey PRIMARY KEY (space, name, origin, revision)
);

CREATE TABLE skill_selections (
    space text NOT NULL,
    name text NOT NULL,
    origin text NOT NULL,
    revision text NOT NULL,
    CONSTRAINT skill_selections_pkey PRIMARY KEY (space, name, origin)
);

CREATE TABLE skill_session_catalogs (
    session_key text NOT NULL,
    revision text NOT NULL,
    payload jsonb NOT NULL,
    CONSTRAINT skill_session_catalogs_pkey PRIMARY KEY (session_key)
);

CREATE TABLE skill_sources (
    space text NOT NULL,
    harness boolean NOT NULL,
    CONSTRAINT skill_sources_pkey PRIMARY KEY (space)
);

CREATE TABLE terminal_calls (
    id text NOT NULL,
    digest text NOT NULL,
    result jsonb,
    created timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT terminal_calls_pkey PRIMARY KEY (id)
);

CREATE TABLE terminal_sessions (
    id text NOT NULL,
    owner text NOT NULL,
    space text NOT NULL,
    worker text NOT NULL,
    generation text NOT NULL,
    digest text NOT NULL,
    cursor bigint NOT NULL,
    open boolean DEFAULT true NOT NULL,
    created timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT terminal_sessions_pkey PRIMARY KEY (id)
);

CREATE VIEW visible_skill_revisions AS
 SELECT DISTINCT ON (r.space, r.name) r.space,
    r.name,
    r.origin,
    r.revision,
    r.metadata,
    r.content,
    r.search
   FROM (((skill_selections s
     JOIN skill_revisions r USING (space, name, origin, revision))
     LEFT JOIN skill_sources h ON ((h.space = r.space)))
     LEFT JOIN skill_choices c ON (((c.space = r.space) AND (c.name = r.name))))
  WHERE (((r.origin !~~ 'harness-%'::text) OR COALESCE(h.harness, false)) AND ((c.origin IS NULL) OR (c.origin = r.origin) OR ((c.origin ~~ 'harness-%'::text) AND (NOT COALESCE(h.harness, false)))))
  ORDER BY r.space, r.name,
        CASE r.origin
            WHEN 'own'::text THEN 0
            WHEN 'platform'::text THEN 1
            ELSE 2
        END, r.origin;

ALTER TABLE ONLY receipts ALTER COLUMN seq SET DEFAULT nextval('receipts_seq_seq'::regclass);

CREATE INDEX connector_attempts_approval ON connector_attempts USING btree (approval, id DESC);

CREATE INDEX connector_attempts_connector ON connector_attempts USING btree (connector, id DESC);

CREATE UNIQUE INDEX recipe_catalog_ref ON recipe_catalog USING btree (recipe_ref);

CREATE INDEX recipe_catalog_source ON recipe_catalog USING btree (source_key);

CREATE INDEX skill_text ON skill_revisions USING gin (search);

CREATE INDEX unused_tool_approval ON owner_requests USING btree (space, job) WHERE ((action_key <> ''::text) AND (action_used_at IS NULL));

ALTER TABLE ONLY connector_attempts
    ADD CONSTRAINT connector_attempts_connector_fkey FOREIGN KEY (connector) REFERENCES connectors(id) ON DELETE CASCADE;

ALTER TABLE ONLY connector_journal
    ADD CONSTRAINT connector_journal_connector_fkey FOREIGN KEY (connector) REFERENCES connectors(id) ON DELETE CASCADE;

ALTER TABLE ONLY connector_resources
    ADD CONSTRAINT connector_resources_connector_fkey FOREIGN KEY (connector) REFERENCES connectors(id) ON DELETE CASCADE;

ALTER TABLE ONLY connector_slots
    ADD CONSTRAINT connector_slots_connector_fkey FOREIGN KEY (connector) REFERENCES connectors(id) ON DELETE CASCADE;

ALTER TABLE ONLY connector_zero_receipts
    ADD CONSTRAINT connector_zero_receipts_connector_fkey FOREIGN KEY (connector) REFERENCES connectors(id) ON DELETE CASCADE;

ALTER TABLE ONLY skill_selections
    ADD CONSTRAINT skill_selections_space_name_origin_revision_fkey FOREIGN KEY (space, name, origin, revision) REFERENCES skill_revisions(space, name, origin, revision);
