-- Immutable result-only releases linked to independently published human
-- conclusions. Each target has a monotonically increasing assignment history.
CREATE TABLE plume.classification_model_releases (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
 publication_id bigint NOT NULL,
 family_ref text NOT NULL CHECK(family_ref ~ '^[0-9a-f]{64}$'),
 version_ref text NOT NULL CHECK(version_ref ~ '^[0-9a-f]{64}$'),
 model_digest text NOT NULL CHECK(model_digest ~ '^[0-9a-f]{64}$'),
 projection jsonb NOT NULL CHECK(jsonb_typeof(projection)='object' AND octet_length(projection::text)<=4096),
 created_by bigint NOT NULL REFERENCES plume.users(id),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 UNIQUE(workspace_id,id),
 UNIQUE(workspace_id,family_ref,version_ref),
 FOREIGN KEY(workspace_id,publication_id) REFERENCES plume.classification_publications(workspace_id,id)
);
CREATE INDEX classification_model_versions ON plume.classification_model_releases(workspace_id,id DESC);
CREATE TABLE plume.classification_model_reviews (
 workspace_id bigint NOT NULL,
 release_id bigint NOT NULL,
 revision bigint NOT NULL CHECK(revision IN (1,2)),
 decision text NOT NULL CHECK ((revision=1 AND decision IN('approved','rejected')) OR (revision=2 AND decision='revoked')),
 reviewer_id bigint NOT NULL REFERENCES plume.users(id),
 reviewed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(workspace_id,release_id,revision),
 FOREIGN KEY(workspace_id,release_id) REFERENCES plume.classification_model_releases(workspace_id,id) ON DELETE CASCADE
);
CREATE TABLE plume.classification_model_rollouts (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
 release_id bigint NOT NULL,
 target_id bigint NOT NULL,
 target_revision bigint NOT NULL CHECK(target_revision>0),
 delivery_id bigint NOT NULL REFERENCES plume.classification_deliveries(id),
 node_ref text NOT NULL CHECK(node_ref ~ '^[0-9a-f]{64}$'),
 generation bigint NOT NULL CHECK(generation>0),
 action text NOT NULL CHECK(action IN('adopt','rollback')),
 requested_by bigint NOT NULL REFERENCES plume.users(id),
 requested_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 status text NOT NULL DEFAULT 'requested' CHECK(status IN('requested','adopted','failed','unknown')),
 received_at timestamptz,
 receipt_digest text NOT NULL DEFAULT '' CHECK(receipt_digest='' OR receipt_digest ~ '^[0-9a-f]{64}$'),
 CHECK((status='requested')=(received_at IS NULL AND receipt_digest='')),
 UNIQUE(workspace_id,target_id,generation),
 FOREIGN KEY(workspace_id,release_id) REFERENCES plume.classification_model_releases(workspace_id,id),
 FOREIGN KEY(workspace_id,target_id) REFERENCES plume.classification_delivery_targets(workspace_id,id)
);
CREATE INDEX classification_rollout_history ON plume.classification_model_rollouts(workspace_id,id DESC);
