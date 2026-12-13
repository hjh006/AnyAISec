-- Passive listeners can be online without any matching business activity.
-- Never use a health sample to extend event freshness, leases, or evidence.
ALTER TABLE plume.runtime_security_sources
    ADD COLUMN listener_at timestamptz,
    ADD COLUMN listener_blocked boolean NOT NULL DEFAULT false,
    ADD COLUMN require_activity boolean NOT NULL DEFAULT false;
ALTER TABLE plume.operations_sources
    ADD COLUMN listener_at timestamptz,
    ADD COLUMN listener_blocked boolean NOT NULL DEFAULT false,
    ADD COLUMN require_activity boolean NOT NULL DEFAULT false;
