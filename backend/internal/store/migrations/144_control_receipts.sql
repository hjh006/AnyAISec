-- Preserve each accepted result separately. Never manufacture a missing
-- historical apply from a later rollback, or persist the agent's lease token.
CREATE TABLE plume.control_receipt_history (
    workspace_id bigint NOT NULL,
    action_id bigint NOT NULL,
    revision bigint NOT NULL CHECK(revision > 0),
    result jsonb NOT NULL CHECK(jsonb_typeof(result)='object' AND result->>'phase' IN ('apply','rollback')),
    receipt_digest text NOT NULL CHECK(receipt_digest ~ '^[a-f0-9]{64}$'),
    received_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY(workspace_id,action_id,revision),
    FOREIGN KEY(workspace_id,action_id) REFERENCES plume.control_actions(workspace_id,id) ON DELETE CASCADE
);
