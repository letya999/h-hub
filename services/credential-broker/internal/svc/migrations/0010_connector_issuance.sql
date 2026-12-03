CREATE TABLE issue_decisions (
    id TEXT PRIMARY KEY,
    binding TEXT NOT NULL REFERENCES connector_bindings(request),
    version TEXT NOT NULL REFERENCES connector_versions(id),
    consumer TEXT NOT NULL,
    recipient TEXT NOT NULL,
    operation TEXT NOT NULL,
    route TEXT NOT NULL,
    passport TEXT NOT NULL,
    capability TEXT NOT NULL,
    mode TEXT NOT NULL,
    authorized_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);

CREATE TABLE outcomes (
    decision TEXT NOT NULL REFERENCES issue_decisions(id),
    result TEXT NOT NULL CHECK(result IN ('succeeded','rejected','uncertain')),
    actor TEXT NOT NULL,
    observed_at INTEGER NOT NULL,
    PRIMARY KEY(decision,result)
);
