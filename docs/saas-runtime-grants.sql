-- Run once per release as the migration owner, after migrate.
-- psql -X -v runtime_role=scarlet_service -v service_role=api -f docs/saas-runtime-grants.sql
-- Use a distinct unprivileged login for each profile (api, worker, ingest).
-- The default all profile is for a combined server.
-- Provision a dedicated restricted LOGIN separately. Never put a password here.
\set ON_ERROR_STOP on
\if :{?service_role}
\else
\set service_role all
\endif
SET plume.grant_service TO :'service_role';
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
-- BEGIN scoped service resources
-- Keep the embedded relation list identical to backend/internal/store/runtime_resources.sql.
DO $$
DECLARE
    target text := current_setting('plume.grant_role');
    service text := coalesce(nullif(current_setting('plume.grant_service',true),''),'all');
    item record;
    actions text;
    grants text;
    sequence_name regclass;
BEGIN
    IF service NOT IN ('api','worker','ingest','all') THEN
        RAISE EXCEPTION 'Unknown service profile';
    END IF;
    FOR item IN
-- Each row defines one post-126 relation. The API also accepts machine routes.
-- s/i/u/d are table privileges. c is UPDATE on the one named column for
-- a bounded write or the column-level UPDATE grant needed by SELECT FOR SHARE.
SELECT * FROM (VALUES
    -- name                                 identity api      worker  ingest   column
    ('ai_verification_plans',               true,    'siu',   'su',    'sc',   'receipt_due_at'),
    ('ai_verification_runs',                true,    'siud',  'siud',  's',    ''),
    ('ai_verification_origins',             false,   'si',    'sicd',  '',     'run_id'),
    ('ai_verification_pack_reviews',        false,   'si',    's',     '',     ''),
    ('security_work_items',                 true,    'siud',  'siud',  'siud', ''),
    ('security_work_events',                true,    'si',    'si',    'si',   ''),
    ('ai_verification_work',                false,   'si',    'si',    '',     ''),
    ('classification_model_releases',       true,    'sic',   '',      'sc',   'id'),
    ('classification_model_reviews',        false,   'si',    '',      's',    ''),
    ('classification_model_rollouts',       true,    'siu',   '',      'su',   ''),
    ('ai_behavior_labels',                  true,    'siu',   's',     '',     ''),
    ('ai_verification_graphs',              false,   'si',    'si',    '',     ''),
    ('ai_verification_exports',             true,    'si',    '',      '',     ''),
    ('ai_data_links',                       true,    'siu',   'scd',   '',     'id'),
    ('ai_component_inventories',            true,    'sid',   'scd',   '',     'id'),
    ('transfer_domains',                    true,    'siu',   'scd',   'sc',   'id'),
    ('transfer_observations',               false,   'si',    'scd',   'si',   'event_id'),
    ('control_receipt_history',             false,   'si',    '',      'si',   ''),
    ('endpoint_replay_ack',                 false,   'si',    '',      'si',   ''),
    ('endpoint_browser_trials',             true,    'sid',   'sd',    '',     ''),
    ('aidr_signals',                        true,    's',     'scd',   'si',   'id'),
    ('tracewing_plans',                     true,    'siu',   'su',    '',     ''),
    ('tracewing_investigations',            true,    'siu',   'sicd',  '',     'id'),
    ('spear_guards',                        true,    'su',    'sud',   'sic',  'restricted_at'),
    ('spear_endpoint_receipts',             false,   's',     'siu',   '',     '')
) AS profile(name,has_id,api,worker,ingest,update_column)
    LOOP
        actions := CASE service
            WHEN 'api' THEN item.api || item.ingest
            WHEN 'worker' THEN item.worker
            WHEN 'ingest' THEN item.ingest
            ELSE item.api || item.worker || item.ingest END;
        EXECUTE format('REVOKE ALL ON TABLE plume.%I FROM %I',item.name,target);
        IF item.has_id THEN
            sequence_name := pg_get_serial_sequence(format('plume.%I',item.name),'id')::regclass;
            EXECUTE format('REVOKE ALL ON SEQUENCE %s FROM %I',sequence_name,target);
            IF strpos(actions,'i') > 0 THEN
                EXECUTE format('GRANT USAGE ON SEQUENCE %s TO %I',sequence_name,target);
            END IF;
        END IF;
        grants := concat_ws(',',
            CASE WHEN strpos(actions,'s')>0 THEN 'SELECT' END,
            CASE WHEN strpos(actions,'i')>0 THEN 'INSERT' END,
            CASE WHEN strpos(actions,'u')>0 THEN 'UPDATE'
                 WHEN strpos(actions,'c')>0 THEN format('UPDATE(%I)',item.update_column) END,
            CASE WHEN strpos(actions,'d')>0 THEN 'DELETE' END);
        IF grants <> '' THEN
            EXECUTE format('GRANT %s ON TABLE plume.%I TO %I',grants,item.name,target);
        END IF;
    END LOOP;
END $$;
-- END scoped service resources
-- Entitlements, structural changes and root provisioning belong to the operator.
REVOKE ALL PRIVILEGES ON plume.schema_migrations,plume.tenants,plume.workspaces FROM :"runtime_role";
GRANT SELECT ON plume.schema_migrations,plume.tenants,plume.workspaces TO :"runtime_role";
GRANT UPDATE(name,paused,revision,updated_at) ON plume.tenants TO :"runtime_role";
GRANT INSERT(slug,name,tenant_id),
    UPDATE(result_retention_days,classification_standard_id,legacy_gateway_allowed,gateway_access_revision)
    ON plume.workspaces TO :"runtime_role";
COMMIT;
