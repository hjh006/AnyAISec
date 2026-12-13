-- Preserve the chosen cadence for existing assessments. New assessments
-- also follow incoming results unless the owner chooses interval-only mode.
ALTER TABLE plume.assessments ADD COLUMN refresh_mode text NOT NULL DEFAULT 'interval'
  CHECK (refresh_mode IN ('automatic','interval'));
ALTER TABLE plume.assessments ALTER COLUMN refresh_mode SET DEFAULT 'automatic';
CREATE INDEX assessments_automatic_activity_idx ON plume.assessments(workspace_id,activity_id)
  WHERE refresh_mode='automatic';
