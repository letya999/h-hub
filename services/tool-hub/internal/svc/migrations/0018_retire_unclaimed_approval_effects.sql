-- An unfinished pre-claim effect has no execution deadline or retry record.
-- Keep the recorded human answer and ask for a fresh approval.
UPDATE owner_requests r SET action_result='channel.owner-action-failed'
WHERE r.action_result='' AND EXISTS (
    SELECT 1 FROM fsm.outbox o WHERE o.kind='owner_request' AND o.machine_id=r.id
    AND o.topic='apply-approved-action' AND o.done_at IS NULL
);

UPDATE fsm.outbox SET done_at=now()
WHERE kind='owner_request' AND topic='apply-approved-action' AND done_at IS NULL;
