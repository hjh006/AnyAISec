-- New work is a separate review. No write to the approved evidence snapshot.
ALTER TABLE plume.assessments
    ADD COLUMN auto_reassessment boolean NOT NULL DEFAULT true,
    ADD COLUMN reassessment_days smallint NOT NULL DEFAULT 7 CHECK (reassessment_days BETWEEN 1 AND 365);
ALTER TABLE plume.assessment_reassessment_tasks
    ADD COLUMN successor_id bigint UNIQUE REFERENCES plume.assessments(id) ON DELETE SET NULL,
    ADD CONSTRAINT assessment_forward_only CHECK (successor_id > assessment_id);
UPDATE plume.assessments SET next_refresh_at=least(next_refresh_at,now())
    WHERE status='approved' AND reassessment_pending AND stale AND next_refresh_at IS NOT NULL;
