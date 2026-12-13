CREATE INDEX classification_deliveries_lease_idx
    ON plume.classification_deliveries (target_id, lease_id)
    WHERE lease_id <> '';
