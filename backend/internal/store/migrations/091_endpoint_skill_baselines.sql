CREATE TABLE plume.ai_endpoint_skill_baselines (
    workspace_id bigint NOT NULL,
    source_id bigint NOT NULL,
    device_ref text NOT NULL CHECK (device_ref ~ '^[0-9a-f]{64}$'),
    runtime text NOT NULL CHECK (runtime IN ('agents','claude','codex','cursor','gemini','opencode')),
    skill_ref text NOT NULL CHECK (skill_ref ~ '^skill-[0-9a-f]{32}$'),
    expected_marker_ref text NOT NULL,
    statement_ref text NOT NULL,
    catalog_digest text NOT NULL,
    published_revision bigint NOT NULL,
    active boolean NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (source_id,device_ref,runtime,skill_ref),
    FOREIGN KEY (workspace_id,source_id) REFERENCES plume.operations_sources(workspace_id,id) ON DELETE CASCADE,
    CHECK ((active AND expected_marker_ref ~ '^[0-9a-f]{64}$' AND statement_ref ~ '^[0-9a-f]{64}$'
        AND catalog_digest ~ '^[0-9a-f]{64}$' AND published_revision > 0)
        OR (NOT active AND expected_marker_ref='' AND statement_ref='' AND catalog_digest='' AND published_revision=0))
);

CREATE INDEX ai_endpoint_skill_baselines_published_idx ON plume.ai_endpoint_skill_baselines
    (workspace_id,published_revision,catalog_digest,source_id,device_ref) WHERE active;
