-- Projection of the server-side lease, shared by every observed object.
-- Keep older rows nullable. Their existing assessment or file evidence
-- remains the authority for the exact rule versions used at the time.
ALTER TABLE plume.discovery_runs
    ADD COLUMN collection_started_at timestamptz,
    ADD COLUMN classification_rules jsonb
      CHECK (classification_rules IS NULL OR jsonb_typeof(classification_rules) = 'array');
