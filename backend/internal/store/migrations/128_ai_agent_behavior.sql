-- Read a bounded window of admitted steps across all task trees in one tenant.
CREATE INDEX ai_gateway_task_steps_workspace_recent
    ON plume.ai_gateway_task_steps(workspace_id, created_at DESC, id DESC);
