-- contract-of: v0.0.15
-- Existing data needs the offline cutover. Empty installations can start directly.
DO $$
BEGIN
    IF current_setting('hhub.skill_registry_cutover', true) IS DISTINCT FROM 'verified' AND (
        EXISTS (SELECT FROM skill_revisions)
        OR EXISTS (SELECT FROM skill_selections)
        OR EXISTS (SELECT FROM skill_imports)
        OR EXISTS (SELECT FROM skill_sources)
        OR EXISTS (SELECT FROM skill_choices)
        OR EXISTS (SELECT FROM skill_change_receipts)
        OR EXISTS (SELECT FROM fsm.outbox WHERE kind='space' AND topic='project-skill' AND done_at IS NULL)
    ) THEN
        RAISE EXCEPTION 'stop spawn-controller and tool-hub, then run just skill-cutover before removing the source registry';
    END IF;
END $$;

UPDATE fsm.outbox SET done_at = now()
WHERE kind = 'space' AND topic = 'project-skill' AND done_at IS NULL;
DROP VIEW visible_skill_revisions;
DROP TABLE skill_selections, skill_choices, skill_change_receipts, skill_sources, skill_imports, skill_revisions;
