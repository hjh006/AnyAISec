-- An evaluation is globally identified and belongs to exactly one workspace.
-- A fresh review never rewrites the immutable evaluation or its legacy JSON.
CREATE TABLE plume.ai_security_publication_reviews (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    evaluation_id bigint NOT NULL REFERENCES plume.ai_security_evaluations(id) ON DELETE CASCADE,
    actor_id bigint NOT NULL REFERENCES plume.users(id),
    configuration_revision bigint NOT NULL CHECK (configuration_revision > 0),
    pack_digest text NOT NULL CHECK (pack_digest ~ '^[0-9a-f]{64}$'),
    engine_version text NOT NULL,
    rechecked_at timestamptz NOT NULL,
    UNIQUE (evaluation_id, actor_id)
);
