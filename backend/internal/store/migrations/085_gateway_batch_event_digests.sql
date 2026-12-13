ALTER TABLE plume.runtime_security_batches
    ADD COLUMN gateway_event_set text,
    ADD COLUMN gateway_event_payload text,
    ADD CONSTRAINT runtime_gateway_event_digests CHECK (
        (gateway_event_set IS NULL AND gateway_event_payload IS NULL) OR
        (gateway_event_set IS NOT NULL AND gateway_event_payload IS NOT NULL AND
         gateway_event_set ~ '^[0-9a-f]{64}$' AND gateway_event_payload ~ '^[0-9a-f]{64}$')
    );

CREATE UNIQUE INDEX runtime_security_batches_gateway_event_set
    ON plume.runtime_security_batches (source_id, gateway_event_set)
    WHERE gateway_event_set IS NOT NULL;
