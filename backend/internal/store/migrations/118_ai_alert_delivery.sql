-- Each consumer acknowledges only its own copy of a case snapshot. No
-- privileges to acknowledge or close the operator's case or to change policy.
CREATE TABLE plume.ai_alert_readers (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
 actor_id bigint NOT NULL REFERENCES plume.users(id),
 name text NOT NULL,
 max_priority smallint NOT NULL CHECK(max_priority BETWEEN 1 AND 3),
 token_digest text NOT NULL UNIQUE CHECK(token_digest ~ '^[a-f0-9]{64}$'),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 revoked_at timestamptz,
 last_read_at timestamptz,
 last_ack_at timestamptz,
 UNIQUE(workspace_id,id)
);
CREATE UNIQUE INDEX ai_alert_reader_name ON plume.ai_alert_readers(workspace_id,lower(name)) WHERE revoked_at IS NULL;
CREATE TABLE plume.ai_alert_delivery (
 workspace_id bigint NOT NULL,
 reader_id bigint NOT NULL,
 case_id bigint NOT NULL,
 delivered_revision bigint NOT NULL DEFAULT 0,
 confirmed_revision bigint NOT NULL DEFAULT 0 CHECK(confirmed_revision<=delivered_revision),
 PRIMARY KEY(reader_id,case_id),
 FOREIGN KEY(workspace_id,reader_id) REFERENCES plume.ai_alert_readers(workspace_id,id) ON DELETE CASCADE,
 FOREIGN KEY(workspace_id,case_id) REFERENCES plume.ai_defense_cases(workspace_id,id) ON DELETE CASCADE
);
CREATE INDEX ai_alert_delivery_case ON plume.ai_alert_delivery(workspace_id,case_id);
