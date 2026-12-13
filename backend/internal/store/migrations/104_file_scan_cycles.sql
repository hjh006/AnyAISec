-- A cycle starts with a first page and contains only successful file batches
-- for one source revision. Legacy rows stay single observations.
ALTER TABLE plume.discovery_runs ADD COLUMN file_cycle_id bigint
    CHECK (file_cycle_id IS NULL OR (file_cycle_id > 0 AND file_cycle_id <= id AND status='success' AND mode='collect'));
CREATE INDEX discovery_file_cycle_idx ON plume.discovery_runs(workspace_id,source_id,source_revision,id DESC)
    INCLUDE (file_cycle_id) WHERE file_cycle_id IS NOT NULL;
