-- Latest customer verification per asset, method and approved event source.
-- The pinned digest, observed file digest and storage location stay local.
CREATE TABLE plume.artifact_checks (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id bigint NOT NULL,
    source_id bigint NOT NULL,
    asset_id bigint NOT NULL CHECK (asset_id >= 0),
    artifact_kind text NOT NULL CHECK (artifact_kind IN ('model_weights','dataset')),
    method text NOT NULL CHECK (method IN ('local_sha256','scanner_report')),
    status text NOT NULL,
    checked_at timestamptz NOT NULL,
    last_scan_at timestamptz,
    last_findings integer CHECK (last_findings BETWEEN 0 AND 32),
    interval_seconds integer NOT NULL CHECK (interval_seconds BETWEEN 30 AND 86400),
    receipt text NOT NULL CHECK (receipt ~ '^[a-f0-9]{64}$'),
    CHECK ((last_scan_at IS NULL) = (last_findings IS NULL)),
    CHECK (method <> 'local_sha256' OR asset_id > 0),
    CHECK (status='error' OR (last_scan_at IS NOT NULL AND (
        (method='local_sha256' AND ((status='matched' AND last_findings=0) OR (status='mismatch' AND last_findings=1)))
        OR (method='scanner_report' AND ((status='no_findings' AND last_findings=0) OR (status='findings' AND last_findings>0)))
    ))),
    UNIQUE(source_id,asset_id,artifact_kind,method),
    FOREIGN KEY(workspace_id,source_id) REFERENCES plume.operations_sources(workspace_id,id) ON DELETE CASCADE
);
CREATE INDEX artifact_checks_by_workspace ON plume.artifact_checks(workspace_id,id);
