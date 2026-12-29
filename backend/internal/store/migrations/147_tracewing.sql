-- Tracewing stores a server-built, bounded projection, never source requests.
-- Keep the evidence snapshot distinct from review decisions and retest facts.
CREATE TABLE plume.tracewing_investigations (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
    finding_key text NOT NULL CHECK(finding_key ~ '^[a-f0-9]{64}$'),
    automatic boolean NOT NULL,
    actor_id bigint REFERENCES plume.users(id),
    snapshot jsonb NOT NULL CHECK(jsonb_typeof(snapshot)='object' AND snapshot->'finding'->>'key'=finding_key
        AND octet_length(snapshot::text)<=65536),
    revision bigint NOT NULL DEFAULT 1 CHECK (revision>0),
    status text NOT NULL DEFAULT 'open' CHECK(status IN ('open','review','closed')),
    verification jsonb CHECK(jsonb_typeof(verification)='object' AND octet_length(verification::text)<=2048),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK(automatic=(actor_id IS NULL)),
    CHECK(status='open' OR verification IS NOT NULL),
    UNIQUE(workspace_id,finding_key)
);
CREATE INDEX tracewing_investigations_recent ON plume.tracewing_investigations(workspace_id,updated_at DESC,id DESC);
CREATE INDEX tracewing_investigations_cleanup ON plume.tracewing_investigations(created_at);
CREATE TABLE plume.tracewing_plans (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id bigint UNIQUE NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
    actor_id bigint NOT NULL REFERENCES plume.users(id),
    revision bigint NOT NULL DEFAULT 1,
    next_run_at timestamptz,
    last_run_at timestamptz,
    worker_failures int NOT NULL DEFAULT 0,
    worker_retry_at timestamptz
);
CREATE INDEX tracewing_plans_due ON plume.tracewing_plans(next_run_at,id) WHERE next_run_at IS NOT NULL;
