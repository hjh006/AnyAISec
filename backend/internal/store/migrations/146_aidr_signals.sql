-- A dedicated token scope cannot submit ordinary security events, claim
-- commands or impersonate another integration channel.
ALTER TABLE plume.operations_sources
 DROP CONSTRAINT operations_sources_kind_check,
 ADD CONSTRAINT operations_sources_kind_check CHECK (
  kind IN ('security_events','postgres_control') OR
  (kind='aidr' AND COALESCE(scope->>'source','') IN ('endpoint','edr','xdr','siem','identity'))
 );

CREATE TABLE plume.aidr_signals (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 workspace_id bigint NOT NULL,
 source_id bigint NOT NULL,
 event_ref text NOT NULL CHECK(event_ref ~ '^[a-f0-9]{64}$'),
 entity_ref text NOT NULL CHECK(entity_ref ~ '^[a-f0-9]{64}$'),
 source text NOT NULL CHECK(source IN ('browser','coding','desktop','edr','xdr','siem','identity')),
 kind text NOT NULL CHECK(kind IN ('ai_usage','policy_block','process_start','process_stop','endpoint_alert','correlated_alert','identity_risk')),
 severity text NOT NULL CHECK(severity IN ('P1','P2','P3')),
 product text NOT NULL CHECK(product ~ '^[a-z0-9_-]{1,48}$'),
 observed_at timestamptz NOT NULL,
 received_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 FOREIGN KEY(workspace_id,source_id) REFERENCES plume.operations_sources(workspace_id,id) ON DELETE CASCADE,
 UNIQUE(workspace_id,source_id,event_ref)
);
CREATE INDEX aidr_signal_window ON plume.aidr_signals(workspace_id,observed_at DESC,id DESC);
CREATE INDEX aidr_signal_expiry ON plume.aidr_signals(observed_at,id);
