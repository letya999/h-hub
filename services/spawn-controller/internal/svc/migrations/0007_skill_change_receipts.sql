CREATE TABLE skill_change_receipts (
    space text NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    key text NOT NULL,
    digest text NOT NULL,
    response jsonb NOT NULL,
    PRIMARY KEY(space,key)
);
