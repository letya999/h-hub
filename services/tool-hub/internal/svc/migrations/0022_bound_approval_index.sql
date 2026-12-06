-- contract-of: v0.0.17
DROP INDEX unused_tool_approval;
CREATE INDEX unused_tool_approval ON owner_requests(space, job)
    WHERE action_key <> '' AND action_used_at IS NULL;
