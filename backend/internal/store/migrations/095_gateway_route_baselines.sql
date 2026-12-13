CREATE TABLE plume.runtime_gateway_route_baselines (
    source_id bigint NOT NULL REFERENCES plume.runtime_security_sources(id) ON DELETE CASCADE,
    revision bigint NOT NULL CHECK (revision > 0),
    workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
    actor_id bigint NOT NULL REFERENCES plume.users(id),
    active boolean NOT NULL,
    key_ref text NOT NULL CHECK (key_ref ~ '^[0-9a-f]{32}$'),
    operations jsonb NOT NULL CHECK (jsonb_typeof(operations) = 'object'),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY(source_id,revision)
);
CREATE INDEX runtime_gateway_route_baselines_workspace_idx ON plume.runtime_gateway_route_baselines(workspace_id,source_id,revision DESC);

-- One witness per known literal route and one source-wide ambiguity timestamp.
-- Only the current revision needs observations. Retained contract revisions are immutable.
CREATE TABLE plume.runtime_gateway_baseline_witnesses (
    source_id bigint NOT NULL,
    revision bigint NOT NULL,
    method text NOT NULL,
    route_key text NOT NULL,
    contract_route_ref text NOT NULL CHECK (contract_route_ref='' OR contract_route_ref ~ '^[0-9a-f]{32}$'),
    seen_at timestamptz NOT NULL,
    PRIMARY KEY(source_id,revision,method,route_key),
    FOREIGN KEY(source_id,revision) REFERENCES plume.runtime_gateway_route_baselines(source_id,revision) ON DELETE CASCADE
);
