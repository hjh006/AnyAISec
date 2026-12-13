-- A collection job and its results outlive a retired connection. Reparent
-- only the two credential-dependent references. All job IDs remain stable.
ALTER TABLE plume.postgres_asset_inspections
    DROP CONSTRAINT postgres_asset_inspections_job_id_fkey,
    ADD CONSTRAINT postgres_asset_inspections_job_id_fkey FOREIGN KEY (job_id)
        REFERENCES plume.automation_jobs(id) ON DELETE CASCADE;
ALTER TABLE plume.postgres_check_bindings
    DROP CONSTRAINT postgres_check_bindings_job_id_fkey,
    ADD CONSTRAINT postgres_check_bindings_job_id_fkey FOREIGN KEY (job_id)
        REFERENCES plume.automation_jobs(id) ON DELETE CASCADE;
ALTER TABLE plume.automation_jobs ADD COLUMN customer_bound_at timestamptz;
