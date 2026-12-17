-- A review stays a human decision even when it adopts a recommendation.
ALTER TABLE plume.asset_classification_history
    ADD COLUMN recommendation_source text NOT NULL DEFAULT ''
        CHECK (recommendation_source IN ('','local','ai')),
    ADD COLUMN recommendation_digest text NOT NULL DEFAULT ''
        CHECK (recommendation_digest = '' OR recommendation_digest ~ '^[a-f0-9]{64}$'),
    ADD COLUMN suggestion_id bigint CHECK (suggestion_id > 0),
    ADD CONSTRAINT classification_review_source_consistency CHECK (
        (recommendation_source = '' AND recommendation_digest = '' AND suggestion_id IS NULL)
        OR (origin = 'manual' AND recommendation_source <> '' AND recommendation_digest <> ''
            AND (recommendation_source = 'ai') = (suggestion_id IS NOT NULL))
    );
