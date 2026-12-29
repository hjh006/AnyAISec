-- Signed customer projections only. Keep the complete comparison inputs,
-- never the originating BOM, component names, release strings or CVE list.
CREATE TABLE plume.ai_component_inventories(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
 actor_id bigint NOT NULL REFERENCES plume.users(id),
 publisher_key bytea NOT NULL CHECK(octet_length(publisher_key)=32),
 target_ref text NOT NULL CHECK(target_ref ~ '^~[A-Za-z0-9_-]{38}$'),
 catalog_digest text NOT NULL CHECK(catalog_digest ~ '^[a-f0-9]{64}$'),
 digest text NOT NULL CHECK(digest ~ '^[a-f0-9]{64}$'),
 observed_at timestamptz NOT NULL,
 received_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 result jsonb NOT NULL CHECK(jsonb_typeof(result)='object' AND octet_length(result::text)<=524288),
 UNIQUE(workspace_id,target_ref,observed_at),
 UNIQUE(workspace_id,digest)
);
CREATE INDEX component_result_history ON plume.ai_component_inventories(workspace_id,target_ref,id DESC);
CREATE INDEX component_result_expiry ON plume.ai_component_inventories(observed_at,id);
