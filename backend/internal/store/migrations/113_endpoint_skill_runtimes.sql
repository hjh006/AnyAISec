-- Keep the existing baseline key and expand only the approved runtime IDs.
ALTER TABLE plume.ai_endpoint_skill_baselines
    DROP CONSTRAINT ai_endpoint_skill_baselines_runtime_check,
    ADD CONSTRAINT ai_endpoint_skill_baselines_runtime_check CHECK (runtime IN (
        'agents','claude','codex','cursor','gemini','opencode','openclaw','copilot',
        'windsurf','antigravity','kiro','qwen','qoder','qoder-cn','trae','trae-cn',
        'codebuddy','tongyi-lingma','continue','roo-code','kilocode','augment','tabnine','factory',
        'goose','hermes','openhands','deepagents','mistral-vibe','iflow','junie','minimax'
    ));
