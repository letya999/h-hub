CREATE TABLE credential_principals (
    principal text PRIMARY KEY,
    owner text NOT NULL,
    space text NOT NULL,
    channel text NOT NULL,
    peer text NOT NULL,
    UNIQUE(owner, space, channel, peer)
);
