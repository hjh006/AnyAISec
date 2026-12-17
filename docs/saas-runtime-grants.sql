-- Run once per release as the migration owner, after migrate.
-- psql -X -v runtime_role=scarlet_service -f docs/saas-runtime-grants.sql
-- Provision a dedicated restricted LOGIN separately. Never put a password here.
\set ON_ERROR_STOP on
BEGIN;
SELECT set_config('plume.grant_role', :'runtime_role', true);
DO $$
DECLARE target text := current_setting('plume.grant_role');
BEGIN
    IF current_user=target OR NOT EXISTS (
        SELECT FROM pg_roles WHERE rolname=target AND rolcanlogin AND NOT
          (rolsuper OR rolbypassrls OR rolcreaterole OR rolcreatedb OR rolreplication)
    ) THEN
        RAISE EXCEPTION 'Use a dedicated, unprivileged runtime login';
    END IF;
    IF has_schema_privilege(target,'plume','CREATE') OR EXISTS (
        SELECT FROM pg_class c WHERE c.relnamespace='plume'::regnamespace
        AND pg_has_role(target,c.relowner,'SET')
    ) THEN
        RAISE EXCEPTION 'A schema or object owner cannot serve traffic';
    END IF;
END $$;
GRANT USAGE ON SCHEMA plume TO :"runtime_role";
GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA plume TO :"runtime_role";
GRANT USAGE,SELECT ON ALL SEQUENCES IN SCHEMA plume TO :"runtime_role";
-- Entitlements, structural changes and root provisioning belong to the operator.
REVOKE ALL PRIVILEGES ON plume.schema_migrations,plume.tenants,plume.workspaces FROM :"runtime_role";
GRANT SELECT ON plume.schema_migrations,plume.tenants,plume.workspaces TO :"runtime_role";
GRANT UPDATE(name,paused,revision,updated_at) ON plume.tenants TO :"runtime_role";
GRANT INSERT(slug,name,tenant_id),
    UPDATE(result_retention_days,classification_standard_id,legacy_gateway_allowed,gateway_access_revision)
    ON plume.workspaces TO :"runtime_role";
COMMIT;
