CREATE TABLE memory_run_recall (
    owner text NOT NULL,
    space text NOT NULL,
    run text NOT NULL,
    refs jsonb NOT NULL,
    recorded_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (owner,space,run)
);
CREATE TABLE memory_path_use (
    owner text NOT NULL,
    space text NOT NULL,
    run text NOT NULL,
    path text NOT NULL,
    recorded_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (owner,space,run,path),
    FOREIGN KEY (owner,space,run) REFERENCES memory_run_recall(owner,space,run) ON DELETE CASCADE
);
