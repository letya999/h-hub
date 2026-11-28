ALTER TABLE deliveries ADD COLUMN progress boolean NOT NULL DEFAULT false;

-- Progress was enqueued in the same transaction as the wait transition.
UPDATE deliveries AS d SET progress = true
FROM fsm.history AS h
WHERE d.channel = 'telegram' AND d.kind = 'status'
  AND h.kind = 'intake' AND h.id = d.intake_id AND h.event = 'wait' AND h.at = d.created_at;
