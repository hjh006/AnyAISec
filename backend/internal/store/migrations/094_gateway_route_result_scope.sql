ALTER TABLE plume.runtime_security_routes ADD COLUMN gateway_result_verified boolean NOT NULL DEFAULT false;
ALTER TABLE plume.runtime_detection_samples ADD COLUMN gateway_result_verified boolean NOT NULL DEFAULT false;
ALTER TABLE plume.runtime_request_audit ADD COLUMN gateway_result_verified boolean NOT NULL DEFAULT false;
