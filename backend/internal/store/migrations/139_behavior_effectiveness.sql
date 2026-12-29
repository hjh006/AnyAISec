-- Labels cannot create facts. Physical pruning follows the underlying result,
-- and every read uses the workspace's shorter logical retention window.
CREATE TABLE plume.ai_behavior_labels (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
 receipt_id bigint NOT NULL REFERENCES plume.structured_results(id) ON DELETE CASCADE,
 rule text NOT NULL CHECK(rule IN ('repeated_denials','sensitive_then_tool','blocked_tool_output','tool_burst','multi_root_denials','post_rebind_tool','frequency_drift','context_then_tool')),
 expected boolean NOT NULL,
 actor_id bigint NOT NULL REFERENCES plume.users(id),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 reviewer_id bigint REFERENCES plume.users(id),
 status text NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','approved','rejected')),
 reviewed_at timestamptz,
 CHECK (reviewer_id IS DISTINCT FROM actor_id),
 CHECK ((status='pending')=(reviewer_id IS NULL AND reviewed_at IS NULL))
);
CREATE UNIQUE INDEX behavior_open_label ON plume.ai_behavior_labels(workspace_id,receipt_id,rule) WHERE status='pending';
CREATE INDEX behavior_label_history ON plume.ai_behavior_labels(workspace_id,id DESC);
CREATE INDEX behavior_label_receipt ON plume.ai_behavior_labels(receipt_id);
CREATE INDEX behavior_rebind ON plume.ai_gateway_task_lease_changes(workspace_id,task_id,after_digest,created_at) WHERE mode='rebind';
