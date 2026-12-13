-- A previously approved archive may have a historical free-text basis.
-- Keep the integrity and disposition references without copying that text
-- into a new immutable tombstone when the archive rotates.
CREATE FUNCTION plume.project_archive_rotation_event() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.note = '归档已轮换';
    NEW.snapshot = NEW.snapshot - 'basis';
    RETURN NEW;
END;
$$;
CREATE TRIGGER project_archive_rotation_event
    BEFORE INSERT ON plume.report_archive_retention_events
    FOR EACH ROW WHEN (NEW.action = 'rotation_purged')
    EXECUTE FUNCTION plume.project_archive_rotation_event();
