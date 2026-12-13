-- Wake on expiry of the last healthy observation. Ordinary heartbeats only
-- move the health deadline when a worker verifies that a node is still online.
ALTER TABLE plume.ai_security_monitors
  ADD COLUMN node_deadline timestamptz,
  ADD CONSTRAINT ai_monitor_automatic_deadline CHECK(node_deadline IS NULL OR mode='automatic');
CREATE INDEX ai_monitor_next_wakeup_idx ON plume.ai_security_monitors
  (least(next_check_at,node_deadline),id) WHERE mode<>'manual';
UPDATE plume.ai_security_monitors SET next_check_at=now()
  WHERE mode='automatic' AND last_check IS NOT NULL;
