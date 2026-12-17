-- Optional local comparison evidence, written only with the first receipt
-- of an observation. Retried batches never rewrite earlier evidence.
-- Stored with the observation so its seven-day removal is atomic.
ALTER TABLE plume.ai_observations ADD COLUMN value_links jsonb
    CHECK (jsonb_typeof(value_links)='array' AND jsonb_array_length(value_links) BETWEEN 1 AND 8);
