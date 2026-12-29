-- Optional so an existing, route-only baseline keeps its original meaning.
ALTER TABLE plume.runtime_gateway_route_baselines ADD COLUMN review jsonb
 CHECK (review IS NULL OR (jsonb_typeof(review)='object' AND octet_length(review::text)<=196608));
