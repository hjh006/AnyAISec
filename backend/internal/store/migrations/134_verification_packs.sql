-- Approval is for the continuous plan only. Publication always requires
-- a separate evaluation and independent publication review.
CREATE UNIQUE INDEX ai_regression_pack_workspace_key ON plume.ai_security_regression_packs(workspace_id,id);
CREATE TABLE plume.ai_verification_pack_reviews (
    workspace_id bigint NOT NULL,
    pack_id bigint NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    digest text NOT NULL CHECK (digest ~ '^[a-f0-9]{64}$'),
    approved boolean NOT NULL,
    reviewer_id bigint NOT NULL REFERENCES plume.users(id),
    reviewed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY(workspace_id,pack_id,revision),
    FOREIGN KEY(workspace_id,pack_id) REFERENCES plume.ai_security_regression_packs(workspace_id,id) ON DELETE CASCADE
);
ALTER TABLE plume.ai_verification_plans
    ADD COLUMN pack_id bigint,
    ADD COLUMN pack_revision bigint,
    ADD COLUMN pack_digest text,
    ADD CONSTRAINT ai_verification_pack_complete CHECK (
        (pack_id IS NULL AND pack_revision IS NULL AND pack_digest IS NULL) OR
        (pack_id IS NOT NULL AND pack_revision IS NOT NULL AND pack_digest IS NOT NULL AND pack_digest ~ '^[a-f0-9]{64}$')
    ),
    ADD CONSTRAINT ai_verification_pack_pin FOREIGN KEY(workspace_id,pack_id,pack_revision)
        REFERENCES plume.ai_verification_pack_reviews(workspace_id,pack_id,revision);
CREATE INDEX verification_work_run ON plume.security_work_items(workspace_id,latest_run_id) WHERE state<>'closed';
