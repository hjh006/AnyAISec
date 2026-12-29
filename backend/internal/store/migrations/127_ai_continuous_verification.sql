-- One lock per workspace serializes manual and scheduled verification. NULL
-- next_run_at means disabled. No catalog or customer payload is copied here.
CREATE TABLE plume.ai_verification_plans (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id bigint NOT NULL UNIQUE REFERENCES plume.workspaces(id) ON DELETE CASCADE,
    revision bigint NOT NULL DEFAULT 0 CHECK(revision>=0),
    interval_hours integer NOT NULL DEFAULT 24 CHECK(interval_hours IN (1,6,24)),
    next_run_at timestamptz,
    last_run_at timestamptz,
    worker_failures integer NOT NULL DEFAULT 0 CHECK(worker_failures>=0),
    worker_retry_at timestamptz
);
CREATE INDEX ai_verification_due_idx ON plume.ai_verification_plans(next_run_at,id)
    WHERE next_run_at IS NOT NULL;

-- These snapshots are deliberately independent of the release gate. They
-- cannot be supplied as evaluations for publishing a catalog.
CREATE TABLE plume.ai_verification_runs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id bigint NOT NULL REFERENCES plume.ai_verification_plans(workspace_id) ON DELETE CASCADE,
    actor_id bigint REFERENCES plume.users(id),
    created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    report jsonb NOT NULL CHECK(jsonb_typeof(report)='object' AND octet_length(report::text)<=131072)
);
CREATE INDEX ai_verification_history_idx ON plume.ai_verification_runs(workspace_id,id DESC);
