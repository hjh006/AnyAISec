CREATE INDEX runtime_security_batches_source_payload
    ON plume.runtime_security_batches (source_id, payload_digest);
