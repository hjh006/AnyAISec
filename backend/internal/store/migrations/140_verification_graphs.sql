-- No backfill. A later configuration cannot be used as historical evidence.
CREATE TABLE plume.ai_verification_graphs (
  workspace_id bigint NOT NULL,
  run_id bigint NOT NULL,
  snapshot jsonb NOT NULL CHECK(jsonb_typeof(snapshot)='object' AND octet_length(snapshot::text)<=1048576),
  digest text NOT NULL CHECK(digest ~ '^[a-f0-9]{64}$'),
  PRIMARY KEY(workspace_id,run_id),
  FOREIGN KEY(workspace_id,run_id) REFERENCES plume.ai_verification_runs(workspace_id,id) ON DELETE CASCADE
);
CREATE TABLE plume.ai_verification_exports (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  workspace_id bigint NOT NULL,
  run_id bigint NOT NULL,
  actor_id bigint NOT NULL REFERENCES plume.users(id),
  prepared_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  format text NOT NULL CHECK(format IN ('markdown','graph_json')),
  report_digest text NOT NULL CHECK(report_digest ~ '^[a-f0-9]{64}$'),
  graph_digest text NOT NULL CHECK(graph_digest='' OR graph_digest ~ '^[a-f0-9]{64}$'),
  file_digest text NOT NULL CHECK(file_digest ~ '^[a-f0-9]{64}$'),
  byte_count int NOT NULL CHECK(byte_count BETWEEN 1 AND 1048576),
  FOREIGN KEY(workspace_id,run_id) REFERENCES plume.ai_verification_runs(workspace_id,id) ON DELETE CASCADE
);
CREATE INDEX ai_verification_export_history ON plume.ai_verification_exports(workspace_id,run_id,id DESC);
