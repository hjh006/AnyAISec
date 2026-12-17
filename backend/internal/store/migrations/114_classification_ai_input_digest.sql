-- Retain the identity of the exact, projected signals, not the model prompt.
-- Historical suggestions without an input digest are display-only.
ALTER TABLE plume.classification_ai_suggestions
    ADD COLUMN input_digest text NOT NULL DEFAULT ''
    CHECK (input_digest = '' OR input_digest ~ '^[a-f0-9]{64}$');
