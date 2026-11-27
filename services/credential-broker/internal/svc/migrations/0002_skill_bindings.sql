CREATE TABLE skill_bindings (
    owner TEXT NOT NULL,
    space TEXT NOT NULL,
    skill TEXT NOT NULL,
    revision TEXT NOT NULL,
    script TEXT NOT NULL,
    slot TEXT NOT NULL,
    ref TEXT NOT NULL REFERENCES credentials(ref),
    PRIMARY KEY(owner, space, skill, revision, script, slot)
);
