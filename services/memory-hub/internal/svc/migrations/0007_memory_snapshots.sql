-- contract-of: v0.0.17
ALTER TABLE vault_heads RENAME TO memory_scopes;
ALTER TABLE memory_proposals RENAME TO memory_intents;
ALTER TABLE memory_revisions RENAME TO memory_facts;
ALTER TABLE memory_scopes ADD COLUMN head_commit text NOT NULL DEFAULT '';
UPDATE memory_scopes s SET head_commit=f.vault_commit FROM memory_facts f
    WHERE f.owner=s.owner AND f.space=s.space AND f.id=s.revision;
ALTER TABLE memory_facts DROP COLUMN length;
ALTER TABLE memory_facts ADD COLUMN recorded_at timestamptz NOT NULL DEFAULT 'epoch';
ALTER TABLE memory_facts ALTER COLUMN recorded_at SET DEFAULT now();
DROP TABLE memory_terms;
