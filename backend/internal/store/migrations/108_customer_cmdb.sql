-- Source-specific customer jobs. No upstream URL, access token or raw name.
ALTER TABLE plume.automation_jobs
    DROP CONSTRAINT automation_jobs_provider_check,
    ADD CONSTRAINT automation_jobs_provider_check
        CHECK (provider IN ('postgresql','openmetadata','feishu','cmdb')),
    ADD CONSTRAINT automation_cmdb_alias
        CHECK (provider <> 'cmdb' OR source ~ '^source-[a-f0-9]{32}$');

ALTER TABLE plume.automation_runs
    ADD COLUMN cmdb_batch_id text CHECK (cmdb_batch_id ~ '^[a-f0-9]{32}$'),
    ADD COLUMN cmdb_updated_count integer NOT NULL DEFAULT 0 CHECK (cmdb_updated_count BETWEEN 0 AND existing_count),
    ADD COLUMN cmdb_conflict_count integer NOT NULL DEFAULT 0 CHECK (cmdb_conflict_count >= 0);

CREATE INDEX automation_cmdb_latest ON plume.automation_runs (job_id, observed_at DESC)
    WHERE cmdb_batch_id IS NOT NULL AND status='success';
