-- Bounded keyset walks over all sources in one workspace.
CREATE INDEX ai_obs_workspace_page ON plume.ai_observations(workspace_id,id DESC);
CREATE INDEX ai_obs_workspace_inspection ON plume.ai_observations(workspace_id,(event->>'inspection'),id DESC);
CREATE INDEX ai_defense_evidence_case_ref ON plume.ai_defense_evidence(case_id,ref_id) WHERE ref_id>0;
