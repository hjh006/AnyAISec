-- Separate coalescing slot for observations. It must not delay owner or
-- policy initiated retests, and new receipts must not clear worker backoff.
ALTER TABLE plume.ai_verification_plans
 ADD COLUMN receipt_due_at timestamptz,
 ADD COLUMN receipt_last_run_at timestamptz,
 ADD COLUMN missing_evidence boolean NOT NULL DEFAULT false;
CREATE INDEX verification_receipt_due_idx ON plume.ai_verification_plans(receipt_due_at,id)
 WHERE next_run_at IS NOT NULL AND receipt_due_at IS NOT NULL;
CREATE INDEX result_source_attempt_idx ON plume.structured_results(workspace_id,source_id,(result->>'attemptId'))
 WHERE source_id IS NOT NULL AND result ? 'attemptId' AND NOT historical_source_replay;
