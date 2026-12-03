ALTER TABLE memory_proposals ADD COLUMN limits jsonb NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE memory_revisions ADD COLUMN expires_at timestamptz;
