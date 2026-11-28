CREATE TABLE skill_revisions (
    space text NOT NULL,
    name text NOT NULL,
    origin text NOT NULL,
    revision text NOT NULL,
    metadata jsonb NOT NULL,
    content jsonb NOT NULL,
    search tsvector NOT NULL,
    PRIMARY KEY (space, name, origin, revision)
);

CREATE TABLE skill_selections (
    space text NOT NULL,
    name text NOT NULL,
    origin text NOT NULL,
    revision text NOT NULL,
    PRIMARY KEY (space, name, origin),
    FOREIGN KEY (space, name, origin, revision)
        REFERENCES skill_revisions(space, name, origin, revision)
);

CREATE INDEX skill_text ON skill_revisions USING gin(search);

CREATE TABLE skill_imports (
    space text PRIMARY KEY,
    sources jsonb NOT NULL
);

CREATE TABLE skill_sources (
    space text PRIMARY KEY,
    harness boolean NOT NULL
);

CREATE TABLE skill_choices (
    space text NOT NULL,
    name text NOT NULL,
    origin text NOT NULL,
    PRIMARY KEY (space, name)
);

CREATE TABLE skill_change_receipts (
    space text NOT NULL,
    key text NOT NULL,
    digest text NOT NULL,
    response jsonb NOT NULL,
    PRIMARY KEY (space, key)
);

CREATE VIEW visible_skill_revisions AS
SELECT DISTINCT ON (r.space,r.name) r.*
FROM skill_selections s JOIN skill_revisions r USING (space,name,origin,revision)
LEFT JOIN skill_sources h ON h.space=r.space
LEFT JOIN skill_choices c ON c.space=r.space AND c.name=r.name
WHERE (r.origin NOT LIKE 'harness-%' OR coalesce(h.harness,false))
  AND (c.origin IS NULL OR c.origin=r.origin
        OR (c.origin LIKE 'harness-%' AND NOT coalesce(h.harness,false)))
ORDER BY r.space,r.name,CASE r.origin WHEN 'own' THEN 0 WHEN 'platform' THEN 1 ELSE 2 END,r.origin;
