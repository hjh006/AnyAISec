-- Legacy tokens remain available until a workspace owner explicitly retires them.
ALTER TABLE plume.workspaces ADD COLUMN legacy_gateway_allowed boolean NOT NULL DEFAULT true,
    ADD COLUMN gateway_access_revision bigint NOT NULL DEFAULT 1;
CREATE TABLE plume.node_registrations (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
    name text NOT NULL,
    purpose text NOT NULL CHECK (purpose IN ('gateway','audit')),
    revision bigint NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    expires_at timestamptz NOT NULL,
    rotated_at timestamptz,
    revoked_at timestamptz,
    last_used_at timestamptz,
    current_used_at timestamptz,
    heartbeat_ref text,
    UNIQUE (workspace_id,id)
);
CREATE UNIQUE INDEX node_registration_name_idx ON plume.node_registrations(workspace_id,lower(name))
    WHERE revoked_at IS NULL;
CREATE UNIQUE INDEX node_registration_ref_idx ON plume.node_registrations(workspace_id,heartbeat_ref)
    WHERE revoked_at IS NULL AND heartbeat_ref IS NOT NULL;
CREATE INDEX node_registration_expiry_idx ON plume.node_registrations(workspace_id,expires_at)
    WHERE revoked_at IS NULL;
CREATE TABLE plume.node_secrets (
    workspace_id bigint NOT NULL,
    node_id bigint NOT NULL,
    revision bigint NOT NULL,
    token_digest text NOT NULL UNIQUE CHECK(token_digest ~ '^[a-f0-9]{64}$'),
    valid_until timestamptz NOT NULL,
    PRIMARY KEY(workspace_id,node_id,revision),
    FOREIGN KEY(workspace_id,node_id) REFERENCES plume.node_registrations(workspace_id,id) ON DELETE CASCADE
);
-- The context is set only after resolving the session or the registered slug,
-- and is always transaction-local. A missing context matches no credentials.
ALTER TABLE plume.node_secrets ENABLE ROW LEVEL SECURITY;
ALTER TABLE plume.node_secrets FORCE ROW LEVEL SECURITY;
CREATE POLICY node_secret_workspace ON plume.node_secrets
    USING (workspace_id=nullif(current_setting('plume.node_workspace',true),'')::bigint)
    WITH CHECK (workspace_id=nullif(current_setting('plume.node_workspace',true),'')::bigint);
