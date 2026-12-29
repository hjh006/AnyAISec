-- A receipt belongs to exactly one automatic guard. Never reuse a lease
-- for a different device or extend it by replaying an acknowledgement.
CREATE UNIQUE INDEX spear_endpoint_scope ON plume.spear_guards(workspace_id,id);
CREATE TABLE plume.spear_endpoint_receipts (
    workspace_id bigint NOT NULL,
    guard_id bigint PRIMARY KEY,
    source_id bigint NOT NULL CHECK(source_id>0),
    device_ref text NOT NULL CHECK(device_ref ~ '^[a-f0-9]{64}$'),
    route_digest text NOT NULL CHECK(route_digest ~ '^[a-f0-9]{64}$'),
    revision bigint NOT NULL CHECK(revision>0),
    action text NOT NULL CHECK(action IN ('isolate','release')),
    status text NOT NULL CHECK(status IN ('pending','unconfirmed','isolated','released')),
    claimed_at timestamptz NOT NULL,
    lease_until timestamptz NOT NULL,
    received_at timestamptz,
    FOREIGN KEY(workspace_id,guard_id) REFERENCES plume.spear_guards(workspace_id,id) ON DELETE CASCADE,
    CHECK(lease_until<=claimed_at+interval '15 seconds'),
    CHECK(action='release' OR lease_until>claimed_at),
    CHECK((status='pending')=(received_at IS NULL)),
    CHECK(status<>'released' OR action='release'),
    CHECK(status<>'isolated' OR action='isolate')
);
CREATE INDEX spear_endpoint_live ON plume.spear_endpoint_receipts(workspace_id,source_id,lease_until)
    WHERE status<>'released';
CREATE INDEX spear_endpoint_device ON plume.endpoint_devices(device_ref);
