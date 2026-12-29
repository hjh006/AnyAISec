-- One coalescing request per enabled plan. The existing worker owns both
-- scheduled runs and remediation retests under the same workspace lock.
ALTER TABLE plume.ai_verification_plans ADD COLUMN retest_requested_at timestamptz;
CREATE INDEX ai_verification_retest_due_idx
    ON plume.ai_verification_plans(retest_requested_at,id)
    WHERE next_run_at IS NOT NULL AND retest_requested_at IS NOT NULL;
