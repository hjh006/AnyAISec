ALTER TABLE plume.ai_security_runtime_sources ADD COLUMN last_observed_at timestamptz;

WITH observations AS (
    SELECT source_id, max(CASE
        WHEN record->>'observedAt' ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}([.][0-9]{1,9})?(Z|[+-][0-9]{2}:[0-9]{2})$'
            AND pg_input_is_valid(record->>'observedAt', 'timestamp with time zone')
        THEN (record->>'observedAt')::timestamptz
    END) AS observed_at
    FROM plume.ai_security_runtime_events
    GROUP BY source_id
)
UPDATE plume.ai_security_runtime_sources AS source
SET last_observed_at = observations.observed_at
FROM observations
WHERE source.id = observations.source_id AND observations.observed_at IS NOT NULL;
