ALTER TABLE plume.data_flow_observations ADD COLUMN runtime_audit_id bigint CHECK (runtime_audit_id > 0);

-- Historic observations are already stored inline. New observations keep one
-- authoritative audit payload and a small fallback when its retention ends.
CREATE VIEW plume.data_flow_observation_facts AS
    SELECT e.id,e.workspace_id,e.source_id,e.batch_id,e.ordinal,e.observed_at,
        COALESCE(a.observation,e.observation) AS observation
    FROM plume.data_flow_observations e
    LEFT JOIN plume.runtime_request_audit a ON a.id=e.runtime_audit_id
        AND a.source_id=e.source_id AND a.observed_at=e.observed_at;
