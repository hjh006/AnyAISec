-- Preserve the first outcome and track the latest authorized recheck apart
-- from it. Replaying a prior attestation cannot extend a node's coverage.
ALTER TABLE plume.classification_model_rollouts
 ADD COLUMN last_check_at timestamptz,
 ADD COLUMN last_outcome text NOT NULL DEFAULT '' CHECK(last_outcome IN ('','adopted','failed','unknown'));
