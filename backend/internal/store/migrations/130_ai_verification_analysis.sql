-- Preserve the analysis from the original transaction. Existing runs have
-- no analysis and must never be reinterpreted using today's catalog.
ALTER TABLE plume.ai_verification_runs ADD COLUMN analysis jsonb
    CHECK(jsonb_typeof(analysis)='object' AND octet_length(analysis::text)<=131072);
