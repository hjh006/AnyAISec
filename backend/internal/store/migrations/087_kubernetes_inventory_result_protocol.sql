ALTER TABLE plume.ai_agent_kubernetes_sources
    ADD COLUMN result_protocol smallint NOT NULL DEFAULT 1
    CHECK (result_protocol IN (1, 2));
