-- New reports freeze a compact, authenticated list entry alongside the archive.
-- Historical archives keep their original bytes and use the verified read path.
ALTER TABLE plume.operations_investigation_reports
    ADD COLUMN list_summary jsonb,
    ADD COLUMN list_signature bytea,
    ADD CONSTRAINT operations_report_summary_pair CHECK (
        (list_summary IS NULL AND list_signature IS NULL) OR
        (list_summary IS NOT NULL AND jsonb_typeof(list_summary)='object' AND
         list_signature IS NOT NULL AND octet_length(list_signature)=32)
    );

CREATE FUNCTION plume.invalidate_operations_report_summary() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.list_summary := NULL;
    NEW.list_signature := NULL;
    RETURN NEW;
END
$$;
CREATE TRIGGER operations_report_archive_changed
    BEFORE UPDATE OF snapshot,snapshot_digest ON plume.operations_investigation_reports
    FOR EACH ROW EXECUTE FUNCTION plume.invalidate_operations_report_summary();
