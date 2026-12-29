-- Reviewed inventory association. No runtime component consumes it as a grant.
CREATE TABLE plume.ai_data_links (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 workspace_id bigint NOT NULL,
 activity_id bigint NOT NULL,
 asset_id bigint NOT NULL,
 binding_revision bigint NOT NULL CHECK (binding_revision>0),
 activity_revision bigint NOT NULL CHECK (activity_revision>0),
 classification_revision bigint NOT NULL CHECK (classification_revision>0),
 catalog_digest text NOT NULL CHECK(catalog_digest ~ '^[a-f0-9]{64}$'),
 doc_ref text NOT NULL CHECK(doc_ref ~ '^document-~[A-Za-z0-9_-]{38}$'),
 evidence_digest text NOT NULL CHECK(evidence_digest ~ '^[a-f0-9]{64}$'),
 state text NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','approved','rejected','revoked')),
 actor_id bigint NOT NULL REFERENCES plume.users(id),
 proposed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 expires_at timestamptz NOT NULL CHECK(expires_at>proposed_at AND expires_at<=proposed_at+interval '720 hours'),
 reviewer_id bigint REFERENCES plume.users(id),
 reviewed_at timestamptz,
 revoked_by bigint REFERENCES plume.users(id),
 revoked_at timestamptz,
 FOREIGN KEY(workspace_id,asset_id,activity_id) REFERENCES plume.activities(workspace_id,asset_id,id) ON DELETE CASCADE,
 CHECK(actor_id IS DISTINCT FROM reviewer_id),
 CHECK((reviewer_id IS NOT NULL)=(reviewed_at IS NOT NULL)),
 CHECK((state='pending' AND reviewed_at IS NULL) OR (state IN ('approved','rejected') AND reviewed_at IS NOT NULL) OR state='revoked'),
 CHECK((state='revoked')=(revoked_at IS NOT NULL) AND (revoked_at IS NOT NULL)=(revoked_by IS NOT NULL))
);
CREATE INDEX ai_data_links_history ON plume.ai_data_links(workspace_id,activity_id,id DESC);
CREATE INDEX ai_data_links_active ON plume.ai_data_links(workspace_id,id DESC) WHERE state='approved';
CREATE INDEX ai_data_links_cleanup ON plume.ai_data_links(proposed_at,id);


ALTER TABLE plume.security_work_items DROP CONSTRAINT security_work_items_kind_check,
 ADD CONSTRAINT security_work_items_kind_check CHECK (kind IN ('policy','execution','behavior','event','data_case','finding','defense','supply','transfer','contract','data_link')) NOT VALID;
ALTER TABLE plume.security_work_items VALIDATE CONSTRAINT security_work_items_kind_check;
