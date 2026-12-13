CREATE INDEX structured_results_gateway_receipts
    ON plume.structured_results(workspace_id, received_at)
    WHERE source_id IS NULL;
CREATE INDEX structured_results_gateway_attempts
    ON plume.structured_results(workspace_id, (result->>'attemptId'))
    WHERE source_id IS NULL AND result ? 'attemptId';
