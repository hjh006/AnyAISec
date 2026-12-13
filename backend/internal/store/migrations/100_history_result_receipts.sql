-- Each existing archive may be converted once, by the schema owner. No API
-- role needs INSERT on this table. Receipts outlive normal archive rotation.
CREATE TABLE plume.history_result_receipts (
    workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('report','flow','scenario','assessment','assessment_event','activity_change')),
    record_id bigint NOT NULL CHECK (record_id > 0),
    source_digest text NOT NULL CHECK(source_digest ~ '^[0-9a-f]{64}$'),
    result_digest text NOT NULL CHECK(result_digest ~ '^[0-9a-f]{64}$'),
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY(workspace_id,kind,record_id)
);
REVOKE ALL ON plume.history_result_receipts FROM PUBLIC;
CREATE TRIGGER history_receipt_no_update BEFORE UPDATE ON plume.history_result_receipts
FOR EACH ROW EXECUTE FUNCTION plume.report_archive_event_immutable();
CREATE TRIGGER history_receipt_no_delete BEFORE DELETE ON plume.history_result_receipts
FOR EACH ROW EXECUTE FUNCTION plume.governance_history_delete_guard();

-- A receipt alone is never an authorization for future writes. An archive
-- conversion must be committed in the same transaction as its exact pair
-- of hashes. Retention decisions, summary and original generation time stay fixed.
CREATE OR REPLACE FUNCTION plume.protect_report_archive() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ws bigint; source_actor bigint;
BEGIN
    IF TG_OP='INSERT' THEN
        SELECT j.workspace_id,j.actor_id INTO ws,source_actor FROM plume.automation_runs r JOIN plume.automation_jobs j ON j.id=r.job_id WHERE r.id=NEW.automation_run_id;
        NEW.retention_contributors=ARRAY[source_actor];
        NEW.retention_updated_by=source_actor;
        IF NEW.report IS NOT NULL THEN
            NEW.content_digest=encode(sha256(convert_to(NEW.report::text,'UTF8')),'hex');
            NEW.summary_digest=encode(sha256(convert_to(NEW.summary::text,'UTF8')),'hex');
            NEW.content_bytes=octet_length(convert_to(NEW.report::text,'UTF8'));
        END IF;
        RETURN NEW;
    ELSIF TG_OP='UPDATE' THEN
        IF ROW(OLD.automation_run_id,OLD.generated_at,OLD.status,OLD.code,OLD.summary,OLD.report,OLD.content_digest,OLD.summary_digest,OLD.content_bytes)
           IS DISTINCT FROM ROW(NEW.automation_run_id,NEW.generated_at,NEW.status,NEW.code,NEW.summary,NEW.report,NEW.content_digest,NEW.summary_digest,NEW.content_bytes) THEN
            IF OLD.status='ready' AND NOT OLD.legal_hold AND OLD.retention_state <> 'retained'
               AND (OLD.retain_until IS NULL OR OLD.retain_until <= transaction_timestamp())
               AND (to_jsonb(OLD) - ARRAY['report','content_digest','content_bytes']) =
                   (to_jsonb(NEW) - ARRAY['report','content_digest','content_bytes'])
               AND OLD.content_digest=encode(sha256(convert_to(OLD.report::text,'UTF8')),'hex')
               AND OLD.content_bytes=octet_length(convert_to(OLD.report::text,'UTF8'))
               AND OLD.summary_digest=encode(sha256(convert_to(OLD.summary::text,'UTF8')),'hex')
               AND NEW.content_digest=encode(sha256(convert_to(NEW.report::text,'UTF8')),'hex')
               AND NEW.content_bytes=octet_length(convert_to(NEW.report::text,'UTF8'))
               AND NEW.report->'counts'=OLD.report->'counts'
               AND NEW.report->'generatedAt'=OLD.report->'generatedAt'
               AND NEW.report#>>'{workspace,name}'='工作区'
               AND EXISTS (
                   SELECT FROM plume.history_result_receipts h
                   JOIN plume.automation_runs r ON r.id=h.record_id
                   JOIN plume.automation_jobs j ON j.id=r.job_id AND j.workspace_id=h.workspace_id
                   WHERE h.kind='report' AND h.record_id=OLD.automation_run_id
                     AND h.source_digest=OLD.content_digest AND h.result_digest=NEW.content_digest
                     AND h.recorded_at >= transaction_timestamp()
                     AND h.xmin::text::bigint = (pg_current_xact_id()::text::bigint % 4294967296)
                     AND current_user=pg_get_userbyid((SELECT relowner FROM pg_class WHERE oid=TG_RELID))
               ) THEN
                RETURN NEW;
            END IF;
            RAISE EXCEPTION 'report archive content and digest are immutable' USING ERRCODE='23514',CONSTRAINT='report_archive_content_guard';
        END IF;
        RETURN NEW;
    ELSE
        IF OLD.retention_state<>'rotation_allowed' OR OLD.legal_hold OR (OLD.retain_until IS NOT NULL AND OLD.retain_until>clock_timestamp()) THEN
            RAISE EXCEPTION 'report archive requires retention review, hold release or expiry before deletion' USING ERRCODE='23514',CONSTRAINT='report_archive_retention_guard';
        END IF;
        SELECT j.workspace_id INTO ws FROM plume.automation_runs r JOIN plume.automation_jobs j ON j.id=r.job_id WHERE r.id=OLD.automation_run_id;
        IF ws IS NULL THEN
            -- Prevent run/job cascade from silently removing the decision trail.
            RAISE EXCEPTION 'remove eligible report archives before deleting their run or job' USING ERRCODE='23514',CONSTRAINT='report_archive_retention_guard';
        END IF;
        INSERT INTO plume.report_archive_retention_events(workspace_id,archive_id,action,note,snapshot)
        VALUES(ws,OLD.automation_run_id,'rotation_purged',OLD.retention_basis,jsonb_build_object('contentDigest',OLD.content_digest,'summaryDigest',OLD.summary_digest,'generatedAt',OLD.generated_at,'retentionRevision',OLD.retention_revision,'basis',OLD.retention_basis,'retainUntil',OLD.retain_until,'legalHold',OLD.legal_hold,'decisionActor',OLD.retention_updated_by));
        RETURN OLD;
    END IF;
END;
$$;
