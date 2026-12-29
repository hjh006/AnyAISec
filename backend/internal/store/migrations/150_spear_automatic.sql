-- Only signed, pre-admission denials from a current registered gateway
-- acquire provenance. Historical receipts remain deliberately unbound.
ALTER TABLE plume.ai_defense_evidence
    ADD COLUMN spear_node_id bigint,
    ADD COLUMN spear_node_revision bigint,
    ADD CONSTRAINT spear_receipt_origin CHECK (
        (spear_node_id IS NULL AND spear_node_revision IS NULL)
        OR (spear_node_id IS NOT NULL AND spear_node_revision IS NOT NULL
            AND spear_node_id>0 AND spear_node_revision>0 AND origin='gateway'
            AND ref_id>0 AND credential_id>0 AND gateway_revision>0
            AND outcome='blocked' AND signal IN ('injection','tool_abuse')));

-- Never convert a historical request or approval into automatic authority.
-- Existing holds retain their original expiry and emergency release.
UPDATE plume.spear_guards SET next_run_at=NULL WHERE next_run_at IS NOT NULL;
ALTER TABLE plume.spear_guards
    ADD COLUMN automatic boolean NOT NULL DEFAULT false,
    ADD COLUMN first_ref bigint,
    ADD COLUMN binding_id bigint,
    ADD COLUMN binding_revision bigint,
    ADD COLUMN access_revision bigint,
    ALTER COLUMN requested_by DROP NOT NULL;

-- Replace only the three unnamed v149 checks governing human approval,
-- execution and scheduling. Constraint numbering varies by PostgreSQL version.
DO $$
DECLARE c record;
BEGIN
    FOR c IN SELECT conname FROM pg_constraint
        WHERE conrelid='plume.spear_guards'::regclass AND contype='c'
          AND (pg_get_constraintdef(oid) LIKE '%approved_by%'
               OR pg_get_constraintdef(oid) LIKE '%next_run_at%'
               OR (pg_get_constraintdef(oid) LIKE '%executed_at%' AND pg_get_constraintdef(oid) LIKE '%armed_at%'))
    LOOP
        EXECUTE format('ALTER TABLE plume.spear_guards DROP CONSTRAINT %I',c.conname);
    END LOOP;
END $$;
ALTER TABLE plume.spear_guards
    ADD CONSTRAINT spear_identity CHECK (
        (automatic AND requested_by IS NULL AND approved_by IS NULL AND armed_at IS NULL
         AND coalesce(first_ref,0)>0 AND coalesce(binding_id,0)>0
         AND coalesce(binding_revision,0)>0 AND coalesce(access_revision,0)>0)
        OR (NOT automatic AND requested_by IS NOT NULL AND approved_by IS DISTINCT FROM requested_by
         AND (approved_by IS NULL)=(armed_at IS NULL) AND first_ref IS NULL
         AND binding_id IS NULL AND binding_revision IS NULL AND access_revision IS NULL)),
    ADD CONSTRAINT spear_deadlines CHECK (executed_at IS NULL OR
        (executed_at>=created_at AND executed_at<expires_at AND stopped_at IS NULL
         AND (automatic OR (armed_at IS NOT NULL AND executed_at>=armed_at)))),
    ADD CONSTRAINT spear_dispatch CHECK (next_run_at IS NULL OR
        (automatic AND hold_id IS NULL AND stopped_at IS NULL)),
    ADD CONSTRAINT spear_automatic_snapshot CHECK (
        NOT automatic OR hold_id IS NULL OR coalesce(
           jsonb_typeof(snapshot->'gates')='array' AND jsonb_array_length(snapshot->'gates')=10
           AND NOT jsonb_path_exists(snapshot,'$.gates[*] ? (@.passed != true || !exists(@.passed))'),false));
CREATE UNIQUE INDEX spear_one_per_token ON plume.spear_guards(workspace_id,credential_id) WHERE automatic;
CREATE INDEX spear_active_workload ON plume.ai_gateway_credentials(workspace_id,workload_binding_id,expires_at)
 WHERE enabled AND revoked_at IS NULL AND workload_binding_id IS NOT NULL;
