-- Customer-side discovery. Leave existing intervals, credentials and in-flight
-- claims intact. An empty schedule takes the product defaults.
ALTER TABLE plume.discovery_sources
  ADD COLUMN schedule jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(schedule) = 'object'),
  ADD COLUMN consecutive_failures integer NOT NULL DEFAULT 0 CHECK (consecutive_failures >= 0),
  ADD COLUMN file_offset integer NOT NULL DEFAULT 0 CHECK (file_offset BETWEEN 0 AND 9900),
  ADD COLUMN last_contact_at timestamptz,
  ADD COLUMN rules_pending boolean NOT NULL DEFAULT false,
  ADD COLUMN lease_trigger text NOT NULL DEFAULT 'scheduled'
    CHECK (lease_trigger IN ('scheduled','manual','retry','rules_changed'));

ALTER TABLE plume.discovery_runs
  ADD COLUMN trigger_kind text NOT NULL DEFAULT 'legacy'
    CHECK (trigger_kind IN ('legacy','scheduled','manual','retry','rules_changed')),
  ADD COLUMN changes jsonb CHECK (jsonb_typeof(changes) = 'object');

CREATE INDEX discovery_expired_leases_idx ON plume.discovery_sources(lease_until,id)
  WHERE enabled AND lease_id IS NOT NULL;
CREATE INDEX discovery_last_success_idx ON plume.discovery_runs(source_id,source_revision,id DESC)
  INCLUDE (observed_at) WHERE mode='collect' AND status='success';
CREATE INDEX catalog_source_revision_idx ON plume.catalog_entries(workspace_id,source_id,source_revision,run_id);
