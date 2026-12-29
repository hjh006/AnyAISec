CREATE TABLE plume.transfer_domains (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
 key_ref text NOT NULL CHECK(key_ref ~ '^[a-f0-9]{64}$'),
 source_ids bigint[] NOT NULL CHECK(cardinality(source_ids) BETWEEN 1 AND 32),
 actor_id bigint NOT NULL REFERENCES plume.users(id),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 expires_at timestamptz NOT NULL CHECK(expires_at>created_at AND expires_at<=created_at+interval '2160 hours'),
 revoked_at timestamptz,
 revoked_by bigint REFERENCES plume.users(id),
 CHECK((revoked_at IS NULL)=(revoked_by IS NULL)),
 UNIQUE(workspace_id,id),
 UNIQUE(workspace_id,key_ref)
);
CREATE INDEX transfer_domain_workspace ON plume.transfer_domains(workspace_id,id DESC);
CREATE TABLE plume.transfer_observations (
 workspace_id bigint NOT NULL,
 domain_id bigint NOT NULL,
 event_id bigint PRIMARY KEY REFERENCES plume.operations_security_events(id) ON DELETE CASCADE,
 correlation text NOT NULL CHECK(correlation ~ '^[a-f0-9]{64}$'),
 content_ref text NOT NULL CHECK(content_ref ~ '^[a-f0-9]{64}$'),
 observed_at timestamptz NOT NULL,
 FOREIGN KEY(workspace_id,domain_id) REFERENCES plume.transfer_domains(workspace_id,id) ON DELETE CASCADE
);
CREATE INDEX transfer_trace_members ON plume.transfer_observations(workspace_id,domain_id,correlation,event_id DESC);
CREATE INDEX transfer_trace_recent ON plume.transfer_observations(workspace_id,event_id DESC);
CREATE INDEX transfer_trace_expiry ON plume.transfer_observations(observed_at,event_id);
