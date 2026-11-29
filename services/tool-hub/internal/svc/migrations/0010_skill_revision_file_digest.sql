ALTER TABLE skill_revisions
    ADD COLUMN file_digest text CHECK (file_digest IS NULL OR file_digest = revision);
