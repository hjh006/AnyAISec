-- User-approved service locations are review inputs only. They never
-- grant access or expand the routing policy for a model or tool.
ALTER TABLE plume.ai_security_monitors
  ADD COLUMN service_markets text[] NOT NULL DEFAULT '{}'::text[]
  CHECK (cardinality(service_markets) <= 249 AND
    (cardinality(service_markets)=0 OR (array_ndims(service_markets)=1
      AND array_position(service_markets,NULL) IS NULL
      AND array_to_string(service_markets,',') ~ '^[A-Z]{2}(,[A-Z]{2})*$')));
