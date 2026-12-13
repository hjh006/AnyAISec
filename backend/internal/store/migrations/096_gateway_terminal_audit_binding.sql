-- Link new terminal audit summaries to the exact receipt in this workspace.
-- Older receipts keep their original immutable event payload and binding.
ALTER TABLE plume.ai_gateway_runtime_events ADD COLUMN audit_sequence bigint;
CREATE UNIQUE INDEX ai_gateway_runtime_event_audit_sequence
    ON plume.ai_gateway_runtime_events(workspace_id,audit_sequence) WHERE audit_sequence IS NOT NULL;
