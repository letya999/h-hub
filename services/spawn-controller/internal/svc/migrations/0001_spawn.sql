CREATE TABLE activations (
    id text NOT NULL,
    space text NOT NULL,
    seq integer NOT NULL,
    digest text NOT NULL,
    revisions jsonb NOT NULL,
    effect text NOT NULL,
    author text NOT NULL,
    created timestamp with time zone NOT NULL,
    CONSTRAINT activations_pkey PRIMARY KEY (id),
    CONSTRAINT activations_space_seq_key UNIQUE (space, seq)
);

CREATE TABLE effective_specs (
    space text NOT NULL,
    digest text NOT NULL,
    spec jsonb NOT NULL,
    explain jsonb NOT NULL,
    created timestamp with time zone NOT NULL,
    CONSTRAINT effective_specs_pkey PRIMARY KEY (space, digest)
);

CREATE TABLE image_pins (
    reference text NOT NULL,
    image_id text NOT NULL,
    CONSTRAINT image_pins_pkey PRIMARY KEY (reference)
);

CREATE TABLE intents (
    id text NOT NULL,
    runtime text NOT NULL,
    space text NOT NULL,
    digest text NOT NULL,
    image text NOT NULL,
    kind text DEFAULT 'runtime'::text NOT NULL,
    created timestamp with time zone DEFAULT now() NOT NULL,
    owner text DEFAULT ''::text NOT NULL,
    profile text DEFAULT ''::text NOT NULL,
    lease text DEFAULT ''::text NOT NULL,
    stop_reason text DEFAULT ''::text NOT NULL,
    worker_slot integer,
    worker_scope text DEFAULT ''::text NOT NULL,
    worker_profile jsonb,
    CONSTRAINT intents_worker_slot_check CHECK ((worker_slot > 0)),
    CONSTRAINT intents_pkey PRIMARY KEY (id)
);

CREATE TABLE layer_revisions (
    id text NOT NULL,
    space text NOT NULL,
    role text NOT NULL,
    seq integer NOT NULL,
    docs jsonb NOT NULL,
    author text NOT NULL,
    created timestamp with time zone NOT NULL,
    CONSTRAINT layer_revisions_pkey PRIMARY KEY (id),
    CONSTRAINT layer_revisions_space_role_seq_key UNIQUE (space, role, seq)
);

CREATE TABLE runtimes (
    id text NOT NULL,
    space text NOT NULL,
    digest text NOT NULL,
    container text DEFAULT ''::text NOT NULL,
    endpoint text DEFAULT ''::text NOT NULL,
    created timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT runtimes_pkey PRIMARY KEY (id)
);

CREATE TABLE spaces (
    id text NOT NULL,
    owner text NOT NULL,
    name text NOT NULL,
    template text NOT NULL,
    spec jsonb NOT NULL,
    digest text NOT NULL,
    created timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT spaces_owner_name_key UNIQUE (owner, name),
    CONSTRAINT spaces_pkey PRIMARY KEY (id)
);

CREATE UNIQUE INDEX worker_generation ON intents USING btree (runtime) WHERE (kind = 'worker'::text);

CREATE UNIQUE INDEX worker_socket_slot ON intents USING btree (worker_slot) WHERE ((kind = 'worker'::text) AND (worker_slot IS NOT NULL));

ALTER TABLE ONLY activations
    ADD CONSTRAINT activations_space_fkey FOREIGN KEY (space) REFERENCES spaces(id);

ALTER TABLE ONLY effective_specs
    ADD CONSTRAINT effective_specs_space_fkey FOREIGN KEY (space) REFERENCES spaces(id);

ALTER TABLE ONLY layer_revisions
    ADD CONSTRAINT layer_revisions_space_fkey FOREIGN KEY (space) REFERENCES spaces(id);

ALTER TABLE ONLY runtimes
    ADD CONSTRAINT runtimes_space_fkey FOREIGN KEY (space) REFERENCES spaces(id);

CREATE UNIQUE INDEX restart_request_receipt ON fsm.outbox (machine_id, payload)
    WHERE kind = 'space' AND topic = 'restart-idle';
