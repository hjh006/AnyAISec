-- Read-time expiry uses the same observed-time boundary as physical cleanup.
CREATE VIEW plume.retained_structured_results AS
SELECT r.*
FROM plume.structured_results r
JOIN plume.workspaces w ON w.id = r.workspace_id
WHERE r.observed_at > statement_timestamp() - w.result_retention_days * interval '24 hours';

-- An upgraded source can replay an old receipt without owning its lifetime.
-- Only the mirror that the result-retention worker would remove expires here.
CREATE VIEW plume.retained_ai_runtime_events AS
SELECT e.*
FROM plume.ai_security_runtime_events e
JOIN plume.ai_security_runtime_sources s ON s.id = e.source_id
JOIN plume.workspaces w ON w.id = s.workspace_id
WHERE NOT EXISTS (
    SELECT FROM plume.structured_results r
    WHERE r.workspace_id = s.workspace_id
      AND COALESCE(r.source_id, 0) = s.id AND r.event_id = e.event_id
      AND NOT r.historical_source_replay
      AND r.result->>'kind' IN ('model', 'tool', 'rag', 'output', 'unknown')
      AND r.observed_at <= statement_timestamp() - w.result_retention_days * interval '24 hours'
);
