-- Workload issuers may bind a signed assertion to a client certificate.
-- Retain only the RFC 8705 thumbprint. Existing tokens remain unchanged.
ALTER TABLE plume.ai_gateway_workload_bindings
    ADD COLUMN require_mtls boolean NOT NULL DEFAULT false;

ALTER TABLE plume.ai_gateway_credentials
    ADD COLUMN mtls_thumbprint text,
    ADD CONSTRAINT gateway_workload_mtls_thumbprint CHECK (
        mtls_thumbprint IS NULL OR
        (workload_binding_id IS NOT NULL AND workload_binding_revision IS NOT NULL
         AND expires_at IS NOT NULL AND mtls_thumbprint ~ '^[a-zA-Z0-9_-]{43}$'));
