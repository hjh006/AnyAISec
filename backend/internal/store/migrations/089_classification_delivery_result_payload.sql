-- Keep the original commitment for pre-upgrade deliveries. A new lease freezes
-- a separate result and its digest before the payload is released to a receiver.
ALTER TABLE plume.classification_deliveries
    ADD COLUMN result_payload jsonb,
    ADD COLUMN result_payload_digest text,
    ADD CHECK ((result_payload IS NULL AND result_payload_digest IS NULL)
           OR (result_payload IS NOT NULL AND result_payload_digest IS NOT NULL
               AND result_payload_digest ~ '^[0-9a-f]{64}$'));
