ALTER TABLE plume.workspaces ADD COLUMN result_retention_days integer NOT NULL DEFAULT 7 CHECK (result_retention_days BETWEEN 7 AND 365);
ALTER TABLE plume.structured_results ADD COLUMN observed_at timestamptz;
UPDATE plume.structured_results SET observed_at=(result->>'observedAt')::timestamptz;
ALTER TABLE plume.structured_results ALTER COLUMN observed_at SET NOT NULL;
-- Only imported historical events predate the source mirror owned by this protocol.
ALTER TABLE plume.structured_results ADD COLUMN historical_source_replay boolean NOT NULL DEFAULT false;
CREATE INDEX structured_results_expiration ON plume.structured_results(workspace_id,observed_at,id);
