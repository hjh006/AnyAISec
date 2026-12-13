-- Periodic checks evaluate already published controls and result metadata.
-- Keep only the latest aggregate snapshot. No customer request or catalog
-- copy, source identifier, report attachment or approval is written here.
CREATE TABLE plume.ai_security_monitors (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id bigint NOT NULL UNIQUE REFERENCES plume.workspaces(id) ON DELETE CASCADE,
    revision bigint NOT NULL DEFAULT 0 CHECK(revision>=0),
    mode text NOT NULL DEFAULT 'automatic' CHECK(mode IN ('automatic','interval','manual')),
    interval_minutes integer NOT NULL DEFAULT 15 CHECK(interval_minutes BETWEEN 5 AND 1440),
    renewal_days integer NOT NULL DEFAULT 30 CHECK(renewal_days BETWEEN 1 AND 90),
    next_check_at timestamptz,
    last_check jsonb CHECK (jsonb_typeof(last_check)='object' AND octet_length(last_check::text)<=32768),
    worker_failures integer NOT NULL DEFAULT 0 CHECK(worker_failures>=0),
    worker_retry_at timestamptz,
    CHECK (mode<>'manual' OR next_check_at IS NULL)
);
CREATE INDEX ai_security_monitors_due_idx ON plume.ai_security_monitors(next_check_at,id) WHERE next_check_at IS NOT NULL;
INSERT INTO plume.ai_security_monitors(workspace_id,next_check_at)
SELECT workspace_id,now() FROM plume.ai_security_configurations WHERE published_revision>0;
