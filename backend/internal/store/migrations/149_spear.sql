-- A guard is a single incident authorization. A hold is one-way linked so
-- an old decision cannot turn back into an armed guard during retention.
CREATE TABLE plume.spear_guards (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
    case_id bigint NOT NULL,
    credential_id bigint NOT NULL CHECK(credential_id>0),
    gateway_revision bigint NOT NULL CHECK(gateway_revision>0),
    catalog_digest text NOT NULL CHECK(catalog_digest ~ '^[0-9a-f]{64}$'),
    tenant_revision bigint NOT NULL,
    requested_by bigint NOT NULL REFERENCES plume.users(id),
    approved_by bigint REFERENCES plume.users(id),
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    armed_at timestamptz,
    stopped_at timestamptz,
    executed_at timestamptz,
    hold_id bigint UNIQUE,
    snapshot jsonb,
    next_run_at timestamptz,
    worker_failures int NOT NULL DEFAULT 0,
    worker_retry_at timestamptz,
    FOREIGN KEY(workspace_id,case_id) REFERENCES plume.ai_defense_cases(workspace_id,id) ON DELETE CASCADE,
    CHECK(expires_at>created_at AND expires_at<=created_at+interval '10 minutes'),
    CHECK(approved_by IS DISTINCT FROM requested_by AND (approved_by IS NULL)=(armed_at IS NULL)),
    CHECK(armed_at IS NULL OR (armed_at>=created_at AND armed_at<expires_at)),
    CHECK((executed_at IS NULL)=(hold_id IS NULL)),
    CHECK(executed_at IS NULL OR (armed_at IS NOT NULL AND executed_at>=armed_at AND executed_at<expires_at AND stopped_at IS NULL)),
    CHECK((snapshot IS NOT NULL)=(hold_id IS NOT NULL OR stopped_at IS NOT NULL)),
    CHECK(snapshot IS NULL OR (jsonb_typeof(snapshot)='object' AND jsonb_array_length(snapshot->'gates')=10)),
    CHECK(next_run_at IS NULL OR (armed_at IS NOT NULL AND hold_id IS NULL AND stopped_at IS NULL))
);
CREATE INDEX spear_recent ON plume.spear_guards(workspace_id,id DESC);
CREATE INDEX spear_budget ON plume.spear_guards(workspace_id,executed_at DESC) WHERE executed_at IS NOT NULL;
CREATE INDEX spear_due ON plume.spear_guards(next_run_at,id) WHERE next_run_at IS NOT NULL;
CREATE INDEX spear_cleanup ON plume.spear_guards(created_at);
CREATE INDEX spear_admissions ON plume.ai_gateway_reservations(workspace_id,credential_id,created_at DESC);
CREATE INDEX spear_task_leases ON plume.ai_gateway_task_execution_leases(workspace_id,credential_id);
