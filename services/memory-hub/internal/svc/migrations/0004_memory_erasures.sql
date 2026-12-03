CREATE TABLE memory_erasures (
    owner text NOT NULL,
    space text NOT NULL,
    run_hash text NOT NULL,
    line_hash text NOT NULL,
    operation text NOT NULL,
    PRIMARY KEY (owner, space, run_hash, line_hash)
);
