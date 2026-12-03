ALTER TABLE memory_proposals ADD COLUMN file_path text NOT NULL DEFAULT '', ADD COLUMN summary text NOT NULL DEFAULT '';
ALTER TABLE memory_revisions ADD COLUMN file_path text NOT NULL DEFAULT '';
