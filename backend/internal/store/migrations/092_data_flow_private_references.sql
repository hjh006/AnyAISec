ALTER TABLE plume.workspaces ADD COLUMN data_flow_result_key bytea NOT NULL
    DEFAULT (uuid_send(gen_random_uuid()) || uuid_send(gen_random_uuid()))
    CHECK (octet_length(data_flow_result_key)=32);
ALTER TABLE plume.data_flow_snapshots ADD COLUMN result_protocol smallint NOT NULL DEFAULT 0 CHECK (result_protocol IN (0,1));
