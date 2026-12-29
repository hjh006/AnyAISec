-- An analyst's disposition is separate from the immutable evidence and
-- technical retest. Existing decisions must never be inferred as fixes.
ALTER TABLE plume.tracewing_investigations
    ADD COLUMN resolution text NOT NULL DEFAULT '',
    ADD CONSTRAINT tracewing_resolution_state CHECK (
        (status <> 'closed' AND resolution = '') OR
        (status = 'closed' AND resolution IN ('accepted_risk','false_positive','verified'))
    ),
    ADD CONSTRAINT tracewing_resolution_verified CHECK (
        resolution <> 'verified' OR (
            (verification->>'followUp') IS NOT DISTINCT FROM 'no_longer_detected' AND
            (verification->>'result') IS NOT DISTINCT FROM 'passed'
        )
    );
