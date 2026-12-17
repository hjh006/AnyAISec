-- No messages, document bodies, trace identifiers or payloads. Count attempts,
-- including retries. An undecodable envelope has no knowable event count.
CREATE TABLE plume.ai_observer_quality (
 workspace_id bigint NOT NULL,
 source_id bigint NOT NULL,
 bucket timestamptz NOT NULL,
 batches bigint NOT NULL DEFAULT 0,
 accepted bigint NOT NULL DEFAULT 0,
 duplicates bigint NOT NULL DEFAULT 0,
 invalid bigint NOT NULL DEFAULT 0,
 unsupported bigint NOT NULL DEFAULT 0,
 outside_window bigint NOT NULL DEFAULT 0,
 rejected bigint NOT NULL DEFAULT 0,
 unreadable bigint NOT NULL DEFAULT 0,
 checked bigint NOT NULL DEFAULT 0,
 limited bigint NOT NULL DEFAULT 0,
 failed bigint NOT NULL DEFAULT 0,
 PRIMARY KEY (workspace_id,source_id,bucket),
 FOREIGN KEY(workspace_id,source_id) REFERENCES plume.ai_observer_sources(workspace_id,id) ON DELETE CASCADE
);
CREATE INDEX ai_quality_expiry ON plume.ai_observer_quality(bucket);
-- A bounded ring per source complements the aggregate, even under retries.
CREATE TABLE plume.ai_observer_batch_log (
 workspace_id bigint NOT NULL,
 source_id bigint NOT NULL,
 slot smallint NOT NULL CHECK(slot BETWEEN 0 AND 63),
 id bigint GENERATED ALWAYS AS IDENTITY,
 received_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 summary jsonb NOT NULL CHECK(jsonb_typeof(summary)='object'),
 PRIMARY KEY(workspace_id,source_id,slot),
 FOREIGN KEY(workspace_id,source_id) REFERENCES plume.ai_observer_sources(workspace_id,id) ON DELETE CASCADE
);
CREATE INDEX ai_batch_latest ON plume.ai_observer_batch_log(workspace_id,id DESC);
CREATE INDEX ai_batch_expiry ON plume.ai_observer_batch_log(received_at);
ALTER TABLE plume.ai_observer_sources ADD COLUMN quality_sequence bigint NOT NULL DEFAULT 0;

-- A hold is the durable action. Each proof is written at most once and belongs
-- to the exact hold, never inferred from another credential or a generic 401.
ALTER TABLE plume.ai_defense_holds ADD COLUMN enforced_at timestamptz,
 ADD COLUMN restored_at timestamptz,
 ADD COLUMN restore_receipt_id bigint,
 ADD COLUMN review_at timestamptz,
 ADD COLUMN review_result text CHECK(review_result IN ('held','clear','unavailable'));
CREATE INDEX ai_hold_recent ON plume.ai_defense_holds(workspace_id,id DESC);
CREATE INDEX ai_hold_proof ON plume.ai_defense_holds(workspace_id,credential_id,id DESC)
 WHERE restored_at IS NULL;
CREATE TABLE plume.ai_defense_policy_history (
 workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
 revision bigint NOT NULL,
 gateway_revision bigint NOT NULL,
 published_at timestamptz NOT NULL,
 settings jsonb NOT NULL,
 PRIMARY KEY(workspace_id,revision)
);
INSERT INTO plume.ai_defense_policy_history
 SELECT workspace_id,revision,gateway_revision,updated_at,settings-'credentials' FROM plume.ai_defense_policies;
CREATE INDEX ai_defense_policy_expiry ON plume.ai_defense_policy_history(published_at);

-- A human attribution changes the investigation view only. The server checks
-- both source and destination versions again when displaying or editing it.
CREATE TABLE plume.ai_defense_attributions (
 workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
 candidate_key text NOT NULL CHECK(candidate_key ~ '^[a-f0-9]{64}$'),
 source_digest text NOT NULL,
 application_id text NOT NULL,
 catalog_digest text NOT NULL,
 actor_id bigint NOT NULL REFERENCES plume.users(id),
 revision bigint NOT NULL CHECK (revision>0),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(workspace_id,candidate_key)
);
CREATE INDEX ai_defense_attributions_age ON plume.ai_defense_attributions(updated_at);
