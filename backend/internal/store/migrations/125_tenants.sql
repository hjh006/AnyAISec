-- One independent organization per existing workspace. The home workspace
-- remains its administrative boundary, including after a legacy bootstrap.
CREATE TABLE plume.tenants (
    id bigint PRIMARY KEY REFERENCES plume.workspaces(id) ON DELETE CASCADE,
    name text NOT NULL,
    revision bigint NOT NULL DEFAULT 1,
    plan text NOT NULL DEFAULT 'standard' CHECK (plan IN ('standard','enterprise','custom')),
    region text NOT NULL DEFAULT '',
    paused boolean NOT NULL DEFAULT false,
    suspended boolean NOT NULL DEFAULT false,
    workspace_limit integer NOT NULL DEFAULT 5 CHECK (workspace_limit BETWEEN 1 AND 500),
    node_limit integer NOT NULL DEFAULT 64 CHECK (node_limit BETWEEN 1 AND 10000),
    model_limit integer NOT NULL DEFAULT 4 CHECK (model_limit BETWEEN 1 AND 1000),
    observation_limit integer NOT NULL DEFAULT 0 CHECK (observation_limit BETWEEN 0 AND 1000000000),
    gateway_limit integer NOT NULL DEFAULT 0 CHECK (gateway_limit BETWEEN 0 AND 1000000000),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
INSERT INTO plume.tenants(id,name) SELECT id,name FROM plume.workspaces;
ALTER TABLE plume.workspaces ADD COLUMN tenant_id bigint;
UPDATE plume.workspaces SET tenant_id=id;
ALTER TABLE plume.workspaces ALTER COLUMN tenant_id SET NOT NULL,
    ADD CONSTRAINT workspace_tenant_fk FOREIGN KEY(tenant_id) REFERENCES plume.tenants(id) DEFERRABLE INITIALLY DEFERRED;
CREATE UNIQUE INDEX workspace_tenant_idx ON plume.workspaces(tenant_id,id);
CREATE FUNCTION plume.bind_workspace_tenant() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='UPDATE' AND NEW.tenant_id IS DISTINCT FROM OLD.tenant_id THEN
        RAISE EXCEPTION 'workspace organization cannot be changed in place' USING ERRCODE='23514';
    END IF;
    IF TG_WHEN='BEFORE' AND NEW.tenant_id IS NULL THEN NEW.tenant_id:=NEW.id; END IF;
    IF TG_WHEN='AFTER' AND NEW.tenant_id=NEW.id THEN
        INSERT INTO plume.tenants(id,name) VALUES(NEW.id,NEW.name);
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER bind_workspace_tenant BEFORE INSERT OR UPDATE OF tenant_id ON plume.workspaces
    FOR EACH ROW EXECUTE FUNCTION plume.bind_workspace_tenant();
CREATE TRIGGER create_home_tenant AFTER INSERT ON plume.workspaces
    FOR EACH ROW EXECUTE FUNCTION plume.bind_workspace_tenant();

-- At most two rolling UTC hour counters per organization. Only admitted,
-- non-replayed operations commit a debit in the caller's transaction.
CREATE TABLE plume.tenant_usage (
    tenant_id bigint NOT NULL REFERENCES plume.tenants(id) ON DELETE CASCADE,
    kind text NOT NULL CHECK(kind IN ('observation','gateway')),
    hour_at timestamptz NOT NULL,
    used bigint NOT NULL CHECK(used>0),
    PRIMARY KEY(tenant_id,kind)
);
CREATE TABLE plume.tenant_model_leases (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tenant_id bigint NOT NULL REFERENCES plume.tenants(id) ON DELETE CASCADE,
    workspace_id bigint NOT NULL,
    until_at timestamptz NOT NULL,
    FOREIGN KEY (tenant_id,workspace_id) REFERENCES plume.workspaces(tenant_id,id) ON DELETE CASCADE
);
CREATE INDEX tenant_model_lease_idx ON plume.tenant_model_leases(tenant_id,until_at);
