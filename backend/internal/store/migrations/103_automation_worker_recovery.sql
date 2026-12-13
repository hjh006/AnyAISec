-- A retry has its own deadline. In particular, a failed monthly archive
-- must never move the reporting period, or appear to be a completed report.
ALTER TABLE plume.assessments
    ADD COLUMN worker_failures integer NOT NULL DEFAULT 0 CHECK (worker_failures >= 0),
    ADD COLUMN worker_retry_at timestamptz;
ALTER TABLE plume.operations_report_schedules
    ADD COLUMN worker_failures integer NOT NULL DEFAULT 0 CHECK (worker_failures >= 0),
    ADD COLUMN worker_retry_at timestamptz;
ALTER TABLE plume.discovery_sources
    ADD COLUMN worker_failures integer NOT NULL DEFAULT 0 CHECK (worker_failures >= 0),
    ADD COLUMN worker_retry_at timestamptz;
