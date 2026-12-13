CREATE TABLE plume.structured_results (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
    source_id bigint REFERENCES plume.ai_security_runtime_sources(id) ON DELETE CASCADE,
    event_id text NOT NULL CHECK (event_id ~ '^[0-9a-f]{32}$'),
    reservation_id text REFERENCES plume.ai_gateway_reservations(id) ON DELETE CASCADE,
    result jsonb NOT NULL,
    received_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE UNIQUE INDEX structured_results_event ON plume.structured_results(workspace_id, COALESCE(source_id,0), event_id);
CREATE INDEX structured_results_page ON plume.structured_results(workspace_id, id);
