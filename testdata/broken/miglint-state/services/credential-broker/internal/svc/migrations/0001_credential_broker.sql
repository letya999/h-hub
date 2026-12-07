CREATE TABLE fsm_machines (
    kind text NOT NULL,
    id text NOT NULL,
    state text NOT NULL,
    PRIMARY KEY (kind, id)
);

/*
CREATE TABLE fsm_machines (
*/
CREATE TABLE jobs (
    id integer PRIMARY KEY,
    state text NOT NULL,
    owner text NOT NULL
);
