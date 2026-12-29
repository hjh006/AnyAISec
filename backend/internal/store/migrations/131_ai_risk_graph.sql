-- Bound recent task lookup even when an application has no observed steps.
CREATE INDEX ai_gateway_tasks_workspace_recent
    ON plume.ai_gateway_tasks(workspace_id,created_at DESC,id DESC);
