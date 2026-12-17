-- Reference the actual gateway denial which crossed the threshold. A manual
-- action belongs to a case, not a single arbitrary item in its history.
ALTER TABLE plume.ai_defense_holds ADD COLUMN trigger_ref bigint;
CREATE INDEX ai_hold_history_by_credential ON plume.ai_defense_holds(workspace_id,credential_id,id DESC);
CREATE INDEX ai_defense_case_changes ON plume.ai_defense_evidence(workspace_id,received_at DESC);
