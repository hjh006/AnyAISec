-- Only dedicated bindings can carry a response across token rotation.
ALTER TABLE plume.ai_gateway_workload_bindings
    ADD COLUMN spear_scope text NOT NULL DEFAULT '' CHECK(spear_scope IN ('','dedicated','shared','critical','exercise')),
    ADD COLUMN spear_nonce uuid NOT NULL DEFAULT gen_random_uuid();
ALTER TABLE plume.spear_guards
    ADD COLUMN scope_type text NOT NULL DEFAULT '' CHECK(scope_type IN ('','dedicated','shared','critical','exercise')),
    ADD COLUMN application_id text,
    ADD COLUMN level smallint NOT NULL DEFAULT 0 CHECK(level BETWEEN 0 AND 5),
    ADD COLUMN response_until timestamptz,
    ADD COLUMN recovery_until timestamptz,
    ADD COLUMN ended_at timestamptz,
    ADD COLUMN restricted_at timestamptz;

-- A rate restriction has no credential hold. Preserve historical authorizations.
DO $$
DECLARE c record;
BEGIN
    FOR c IN SELECT conname FROM pg_constraint WHERE conrelid='plume.spear_guards'::regclass
        AND contype='c' AND
        ((pg_get_constraintdef(oid) LIKE '%executed_at IS NULL%' AND pg_get_constraintdef(oid) LIKE '%hold_id IS NULL%')
          OR (pg_get_constraintdef(oid) LIKE '%snapshot IS NOT NULL%' AND pg_get_constraintdef(oid) LIKE '%stopped_at IS NOT NULL%'))
    LOOP
        EXECUTE format('ALTER TABLE plume.spear_guards DROP CONSTRAINT %I',c.conname);
    END LOOP;
END $$;
ALTER TABLE plume.spear_guards
    ADD CONSTRAINT spear_execution_kind CHECK ((executed_at IS NOT NULL)=(hold_id IS NOT NULL OR level=1)
        AND (level<>1 OR hold_id IS NULL) AND (snapshot IS NOT NULL)=(executed_at IS NOT NULL OR stopped_at IS NOT NULL)),
    ADD CONSTRAINT spear_response_bounds CHECK (
        (level=0 AND response_until IS NULL AND recovery_until IS NULL AND ended_at IS NULL)
        OR (level>0 AND automatic AND next_run_at IS NULL AND executed_at IS NOT NULL
            AND application_id IS NOT NULL AND (scope_type='dedicated' OR (scope_type='' AND level=2))
            AND response_until IS NOT NULL AND response_until>executed_at
            AND response_until<=executed_at+interval '15 minutes'
            AND (recovery_until IS NULL OR (scope_type='dedicated' AND recovery_until>=response_until
                AND recovery_until<=response_until+interval '2 minutes'))
            AND (ended_at IS NULL OR ended_at>=executed_at)
            AND coalesce((snapshot->>'level')::int=level AND jsonb_array_length(snapshot->'gates')=10
                AND NOT jsonb_path_exists(snapshot,'$.gates[*] ? (@.passed != true || !exists(@.passed))'),false)));
DROP INDEX plume.spear_one_per_token;
CREATE UNIQUE INDEX spear_one_per_token ON plume.spear_guards(workspace_id,credential_id)
    WHERE automatic AND scope_type<>'dedicated';
CREATE UNIQUE INDEX spear_open_token ON plume.spear_guards(workspace_id,credential_id)
    WHERE automatic AND scope_type='dedicated' AND next_run_at IS NOT NULL;
CREATE INDEX spear_binding_active ON plume.spear_guards(workspace_id,binding_id,binding_revision,executed_at DESC)
    WHERE automatic AND executed_at IS NOT NULL;
CREATE INDEX spear_binding_evidence ON plume.ai_defense_evidence(workspace_id,credential_id,gateway_revision,observed_at)
    WHERE spear_request_ref IS NOT NULL;
CREATE INDEX spear_binding_tokens ON plume.ai_gateway_credentials(workspace_id,workload_binding_id,workload_binding_revision,id)
    WHERE workload_binding_id IS NOT NULL;
