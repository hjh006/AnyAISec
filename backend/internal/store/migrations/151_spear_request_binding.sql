-- Only request-bound denials can corroborate a new automatic hold.
-- A prior signed event has no trusted request identity to backfill.
ALTER TABLE plume.ai_defense_evidence
    ADD COLUMN spear_request_ref text,
    ADD CONSTRAINT spear_request_binding CHECK (spear_request_ref IS NULL OR
        (spear_node_id IS NOT NULL AND spear_request_ref ~ '^[0-9a-f]{64}$'));
CREATE UNIQUE INDEX spear_first_request ON plume.ai_defense_evidence
    (workspace_id,credential_id,spear_request_ref) WHERE spear_request_ref IS NOT NULL;
