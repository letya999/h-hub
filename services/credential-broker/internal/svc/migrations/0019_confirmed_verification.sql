-- contract-of: v0.0.17
-- Preserve the post-release audit rows while expanding the verification values.
CREATE TABLE outcomes_next (
    decision TEXT NOT NULL REFERENCES issue_decisions(id),
    result TEXT NOT NULL CHECK(result IN ('succeeded','rejected','uncertain')),
    actor TEXT NOT NULL,
    observed_at INTEGER NOT NULL,
    verification TEXT NOT NULL DEFAULT ''
        CHECK(verification IN ('','confirmed','unavailable','review-required','needs-field','insufficient-rights')),
    PRIMARY KEY(decision,result)
);
INSERT INTO outcomes_next (decision,result,actor,observed_at,verification)
SELECT decision,result,actor,observed_at,verification FROM outcomes;
DROP TABLE outcomes;
ALTER TABLE outcomes_next RENAME TO outcomes;
