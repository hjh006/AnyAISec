-- Join retained reports to their work without changing the signed snapshot.
-- A rotated report never deletes a longer-lived open disposition.
CREATE UNIQUE INDEX ai_verification_ws_run ON plume.ai_verification_runs(workspace_id,id);
CREATE TABLE plume.ai_verification_work (
    workspace_id bigint NOT NULL,
    run_id bigint NOT NULL,
    work_id bigint NOT NULL,
    PRIMARY KEY(workspace_id,run_id,work_id),
    FOREIGN KEY(workspace_id,run_id) REFERENCES plume.ai_verification_runs(workspace_id,id) ON DELETE CASCADE,
    FOREIGN KEY(workspace_id,work_id) REFERENCES plume.security_work_items(workspace_id,id) ON DELETE CASCADE
);
CREATE INDEX ai_verification_work_lookup ON plume.ai_verification_work(workspace_id,work_id);
-- Worst-case size is tested with full source, case and attempt references.
-- Keep an explicit bound after expanding the evidence matrix.
ALTER TABLE plume.ai_verification_runs
    DROP CONSTRAINT ai_verification_runs_report_check,
    ADD CONSTRAINT ai_verification_runs_report_check CHECK (
      jsonb_typeof(report)='object' AND octet_length(report::text)<=262144
    ) NOT VALID;
ALTER TABLE plume.ai_verification_runs VALIDATE CONSTRAINT ai_verification_runs_report_check;
