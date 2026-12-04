ALTER TABLE outcomes ADD COLUMN verification TEXT NOT NULL DEFAULT ''
    CHECK(verification IN ('','unavailable','review-required','needs-field','insufficient-rights'));
