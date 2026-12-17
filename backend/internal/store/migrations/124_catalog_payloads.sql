-- Keep receipt identities, timestamps, uniqueness and every incoming FK in place.
-- Old rows remain inline until an operator explicitly compacts a bounded page.
ALTER TABLE plume.catalog_classification_assessments RENAME TO catalog_assessment_receipts;
CREATE TABLE plume.catalog_assessment_payloads (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
    asset_id bigint NOT NULL,
    source_id bigint NOT NULL,
    source_revision bigint NOT NULL,
    classification_revision bigint NOT NULL,
    fact_digest text NOT NULL,
    fingerprint bytea NOT NULL,
    body jsonb NOT NULL CHECK (jsonb_typeof(body)='object'),
    UNIQUE (workspace_id, id),
    UNIQUE (workspace_id, asset_id, source_id, source_revision, classification_revision, fingerprint)
);
ALTER TABLE plume.catalog_assessment_receipts
    ADD COLUMN payload_id bigint,
    ADD CONSTRAINT catalog_receipt_payload_fk FOREIGN KEY (workspace_id,payload_id)
        REFERENCES plume.catalog_assessment_payloads(workspace_id,id) DEFERRABLE INITIALLY DEFERRED;
CREATE INDEX catalog_receipt_payload_idx ON plume.catalog_assessment_receipts(workspace_id,payload_id)
    WHERE payload_id IS NOT NULL;

-- Both the preceding and the current application version read the same JSONB.
CREATE VIEW plume.catalog_classification_assessments WITH (security_invoker=true) AS
SELECT r.id,r.workspace_id,r.source_id,r.source_revision,r.run_id,r.asset_id,
       r.classification_revision,r.fact_digest,
       CASE WHEN r.payload_id IS NULL THEN r.assessment ELSE p.body || r.assessment END AS assessment,
       r.created_at
FROM plume.catalog_assessment_receipts r LEFT JOIN plume.catalog_assessment_payloads p
  ON (p.workspace_id,p.id)=(r.workspace_id,r.payload_id);
ALTER VIEW plume.catalog_classification_assessments ALTER COLUMN created_at SET DEFAULT clock_timestamp();

CREATE FUNCTION plume.write_assessment_receipt() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    per_run constant text[] := ARRAY['id','runId','observedAt','collectionStartedAt','previousCheckId','factDigest'];
    stable jsonb;
    header jsonb;
    fp bytea;
    ref bigint;
BEGIN
    IF TG_OP='DELETE' THEN
        DELETE FROM plume.catalog_assessment_receipts WHERE workspace_id=OLD.workspace_id AND id=OLD.id;
        IF NOT FOUND THEN RETURN NULL; END IF;
        RETURN OLD;
    END IF;
    IF jsonb_typeof(NEW.assessment) IS DISTINCT FROM 'object' THEN
        RAISE EXCEPTION 'invalid assessment' USING ERRCODE='23514';
    END IF;
    IF TG_OP='UPDATE' THEN
        IF (NEW.id,NEW.workspace_id,NEW.source_id,NEW.run_id,NEW.asset_id,NEW.created_at)
           IS DISTINCT FROM (OLD.id,OLD.workspace_id,OLD.source_id,OLD.run_id,OLD.asset_id,OLD.created_at) THEN
            RAISE EXCEPTION 'immutable receipt identity' USING ERRCODE='23514';
        END IF;
        PERFORM 1 FROM plume.catalog_assessment_receipts
        WHERE workspace_id=OLD.workspace_id AND id=OLD.id FOR UPDATE;
        IF NOT FOUND THEN RETURN NULL; END IF;
        -- Reject a stale history projection instead of replacing a concurrent revision.
        IF NOT EXISTS (SELECT FROM plume.catalog_classification_assessments a
            WHERE a.workspace_id=OLD.workspace_id AND a.id=OLD.id AND a.assessment=OLD.assessment
            AND (a.source_revision,a.classification_revision,a.fact_digest)=(OLD.source_revision,OLD.classification_revision,OLD.fact_digest)) THEN
            RAISE EXCEPTION 'assessment changed' USING ERRCODE='40001';
        END IF;
    ELSIF NEW.id IS NOT NULL OR NOT EXISTS (
        SELECT FROM plume.discovery_runs r JOIN plume.assets a ON a.workspace_id=r.workspace_id
        WHERE r.id=NEW.run_id AND r.workspace_id=NEW.workspace_id AND r.source_id=NEW.source_id AND a.id=NEW.asset_id
    ) THEN
        RAISE EXCEPTION 'invalid receipt scope' USING ERRCODE='23514';
    END IF;

    stable := NEW.assessment - per_run;
    SELECT coalesce(jsonb_object_agg(key,value),'{}'::jsonb) INTO header
      FROM jsonb_each(NEW.assessment) WHERE key=ANY(per_run);
    fp := sha256(convert_to(jsonb_build_array(NEW.fact_digest,stable)::text,'UTF8'));
    INSERT INTO plume.catalog_assessment_payloads
      (workspace_id,asset_id,source_id,source_revision,classification_revision,fact_digest,fingerprint,body)
    VALUES (NEW.workspace_id,NEW.asset_id,NEW.source_id,NEW.source_revision,NEW.classification_revision,NEW.fact_digest,fp,stable)
    ON CONFLICT (workspace_id,asset_id,source_id,source_revision,classification_revision,fingerprint) DO NOTHING
    RETURNING id INTO ref;
    IF NOT FOUND THEN
        SELECT p.id INTO ref FROM plume.catalog_assessment_payloads p
        WHERE (p.workspace_id,p.asset_id,p.source_id,p.source_revision,p.classification_revision,p.fingerprint)
             =(NEW.workspace_id,NEW.asset_id,NEW.source_id,NEW.source_revision,NEW.classification_revision,fp)
          AND p.body=stable AND p.fact_digest=NEW.fact_digest FOR KEY SHARE;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'assessment content mismatch or concurrent change' USING ERRCODE='40001';
        END IF;
    END IF;
    IF TG_OP='INSERT' THEN
        INSERT INTO plume.catalog_assessment_receipts
            (workspace_id,source_id,source_revision,run_id,asset_id,classification_revision,fact_digest,assessment,created_at,payload_id)
        VALUES (NEW.workspace_id,NEW.source_id,NEW.source_revision,NEW.run_id,NEW.asset_id,NEW.classification_revision,
                NEW.fact_digest,header,NEW.created_at,ref) RETURNING id INTO NEW.id;
    ELSE
        UPDATE plume.catalog_assessment_receipts SET assessment=header,payload_id=ref,
            source_revision=NEW.source_revision,classification_revision=NEW.classification_revision,fact_digest=NEW.fact_digest
        WHERE workspace_id=OLD.workspace_id AND id=OLD.id;
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER write_assessment_receipt INSTEAD OF INSERT OR UPDATE OR DELETE
    ON plume.catalog_classification_assessments FOR EACH ROW EXECUTE FUNCTION plume.write_assessment_receipt();

-- Removing a source, or projecting an old assessment, must not strand customer data.
CREATE FUNCTION plume.release_assessment_payload() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.payload_id IS NOT NULL AND (TG_OP='DELETE' OR OLD.payload_id IS DISTINCT FROM NEW.payload_id) THEN
        DELETE FROM plume.catalog_assessment_payloads p WHERE p.workspace_id=OLD.workspace_id AND p.id=OLD.payload_id
          AND NOT EXISTS (SELECT FROM plume.catalog_assessment_receipts r
                           WHERE r.workspace_id=p.workspace_id AND r.payload_id=p.id);
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER release_assessment_payload AFTER UPDATE OF payload_id OR DELETE
    ON plume.catalog_assessment_receipts FOR EACH ROW EXECUTE FUNCTION plume.release_assessment_payload();
