INSERT INTO fsm_outbox (kind, machine_id, topic)
SELECT 'credential-version', v.id, 'delete-keyring-draft'
  FROM connector_versions v JOIN connector_accounts a ON a.id=v.account
  JOIN fsm_machines m ON m.kind='credential-version' AND m.id=v.id AND m.state='discarded'
 WHERE v.source_mode='managed' AND v.source_item=v.id AND a.source<>'sqlcipher';
