CREATE TABLE recipe_catalog (
    registry   text NOT NULL,
    name       text NOT NULL,
    version    text NOT NULL,
    digest     text NOT NULL,
    recipe     jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (registry, name, version)
);

CREATE TABLE connectors (
    id           text PRIMARY KEY,
    owner        text NOT NULL,
    space        text NOT NULL,
    target       text NOT NULL,
    recipe_key   text NOT NULL,
    request_id   text NOT NULL DEFAULT '',
    inventory    text NOT NULL DEFAULT '',
    inventory_tools jsonb NOT NULL DEFAULT '{}',
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE connector_slots (
    owner     text NOT NULL,
    space     text NOT NULL,
    target    text NOT NULL,
    connector text NOT NULL REFERENCES connectors(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (owner, space, target)
);

CREATE TABLE connector_resources (
    connector text NOT NULL REFERENCES connectors(id) ON DELETE CASCADE,
    kind      text NOT NULL,
    ref       text NOT NULL,
    generation text NOT NULL DEFAULT '',
    lease     text NOT NULL DEFAULT '',
    cleared_at timestamptz,
    PRIMARY KEY (connector, kind, ref)
);

CREATE TABLE connector_journal (
    connector text NOT NULL REFERENCES connectors(id) ON DELETE CASCADE,
    seq       bigint GENERATED ALWAYS AS IDENTITY,
    entry     text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (connector, seq)
);

CREATE TABLE connector_zero_receipts (
    connector text PRIMARY KEY REFERENCES connectors(id) ON DELETE CASCADE,
    payload   jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
