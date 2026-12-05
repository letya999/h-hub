ALTER TABLE recipe_catalog
    ADD COLUMN reviewed_by text,
    ADD COLUMN reviewed_at timestamptz,
    ADD COLUMN supersedes text,
    ADD COLUMN source_key text NOT NULL DEFAULT '',
    ADD COLUMN provenance text NOT NULL DEFAULT '',
    ADD COLUMN source_revision text NOT NULL DEFAULT '',
    ADD COLUMN differences jsonb NOT NULL DEFAULT '[]',
    ADD COLUMN recipe_ref text GENERATED ALWAYS AS (registry || ':' || name || '@' || version) STORED;

UPDATE recipe_catalog r SET source_key = registry || ':' || name,
    provenance = COALESCE(NULLIF(recipe->>'source',''), registry || ':' || name || '@' || version);

WITH approved AS (
    SELECT DISTINCT ON (c.recipe_key) c.recipe_key,c.owner,c.created_at
    FROM connectors c JOIN fsm.machines m ON m.kind='connector' AND m.id=c.id
    WHERE m.state IN ('live','review-stale','deleting','gone') OR (m.state='pending' AND c.request_id<>'')
    ORDER BY c.recipe_key,c.created_at,c.id
)
UPDATE recipe_catalog r SET reviewed_by=a.owner, reviewed_at=a.created_at
FROM approved a WHERE a.recipe_key=r.registry || ':' || r.name || '@' || r.version;

CREATE UNIQUE INDEX recipe_catalog_ref ON recipe_catalog(recipe_ref);
CREATE INDEX recipe_catalog_source ON recipe_catalog(source_key);

INSERT INTO fsm.machines(kind,id,state,actor,deadline_at,deadline_event,deadline_actor)
SELECT 'connector-recipe',recipe_ref,CASE WHEN reviewed_by IS NULL THEN 'draft' ELSE 'published' END,'migration',
    CASE WHEN reviewed_by IS NULL THEN now()+interval '30 days' END,
    CASE WHEN reviewed_by IS NULL THEN 'review-due' END,
    CASE WHEN reviewed_by IS NULL THEN 'connector-reviewer' END
FROM recipe_catalog;

INSERT INTO fsm.history(kind,id,from_state,event,to_state,actor)
SELECT kind,id,'','create',state,actor FROM fsm.machines WHERE kind='connector-recipe';
