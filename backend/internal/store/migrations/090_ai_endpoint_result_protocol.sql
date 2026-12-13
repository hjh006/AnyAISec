-- A legacy skill name can have the same spelling as a private result ID.
-- Keep the original protocol in both keys so upgrades cannot inherit reviews.
ALTER TABLE plume.ai_endpoint_inventory ADD COLUMN result_protocol smallint NOT NULL DEFAULT 0 CHECK (result_protocol IN (0,1));
ALTER TABLE plume.ai_endpoint_reviews ADD COLUMN result_protocol smallint NOT NULL DEFAULT 0 CHECK (result_protocol IN (0,1));
ALTER TABLE plume.ai_endpoint_reviews DROP CONSTRAINT ai_endpoint_reviews_source_id_device_ref_fkey;
ALTER TABLE plume.ai_endpoint_inventory DROP CONSTRAINT ai_endpoint_inventory_pkey,
    ADD PRIMARY KEY (source_id,device_ref,result_protocol);
ALTER TABLE plume.ai_endpoint_reviews DROP CONSTRAINT ai_endpoint_reviews_pkey,
    ADD PRIMARY KEY (source_id,device_ref,result_protocol,kind,item_key),
    ADD FOREIGN KEY (source_id,device_ref,result_protocol)
        REFERENCES plume.ai_endpoint_inventory (source_id,device_ref,result_protocol) ON DELETE CASCADE;

CREATE VIEW plume.current_ai_endpoint_inventory AS
    SELECT i.* FROM plume.ai_endpoint_inventory i
    WHERE i.result_protocol=1 OR NOT EXISTS (
        SELECT 1 FROM plume.ai_endpoint_inventory latest
        WHERE latest.source_id=i.source_id AND latest.device_ref=i.device_ref AND latest.result_protocol=1
    );
