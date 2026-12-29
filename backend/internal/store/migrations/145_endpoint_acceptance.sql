-- A delivery fact is separate from the immutable event body and can
-- therefore acknowledge a lost response without changing event identity.
CREATE TABLE plume.endpoint_replay_ack (
 event_id bigint PRIMARY KEY REFERENCES plume.operations_security_events(id) ON DELETE CASCADE,
 acknowledged_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX operations_endpoint_matrix_idx ON plume.operations_security_events(workspace_id,source_id,id DESC)
 WHERE metadata->'dataContext'->'endpoint' IS NOT NULL;
CREATE TABLE plume.endpoint_browser_trials (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 workspace_id bigint NOT NULL,
 source_id bigint NOT NULL,
 actor_id bigint NOT NULL REFERENCES plume.users(id),
 checked_at timestamptz NOT NULL,
 digest text NOT NULL CHECK(digest ~ '^[a-f0-9]{64}$'),
 report jsonb NOT NULL CHECK(jsonb_typeof(report)='object' AND octet_length(report::text)<=4096),
 received_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 UNIQUE(workspace_id,source_id,digest),
 FOREIGN KEY(workspace_id,source_id) REFERENCES plume.operations_sources(workspace_id,id) ON DELETE CASCADE
);
CREATE INDEX endpoint_trial_time_idx ON plume.endpoint_browser_trials(workspace_id,source_id,checked_at DESC,id DESC);
