-- Keep the comparison facts for the duration of workspace retention. Full
-- reports still rotate at 30. Never retain a request, a policy or a document.
CREATE TABLE plume.ai_verification_origins (
    workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
    run_id bigint NOT NULL,
    first_seen timestamptz NOT NULL,
    configuration_revision bigint NOT NULL,
    baseline_digest text NOT NULL,
    engine_version text NOT NULL,
    inspection_version text NOT NULL,
    PRIMARY KEY(workspace_id,run_id)
);
CREATE INDEX ai_verification_origin_expiry ON plume.ai_verification_origins(first_seen);
INSERT INTO plume.ai_verification_origins
SELECT r.workspace_id,r.id,r.created_at,coalesce((r.report->>'configurationRevision')::bigint,0),
    coalesce(r.report->>'baselineDigest',''),coalesce(r.report->>'engineVersion',''),
    coalesce(r.report->>'inspectionVersion','')
FROM plume.ai_verification_runs r JOIN plume.workspaces w ON w.id=r.workspace_id
WHERE r.created_at>now()-w.result_retention_days*interval '24 hours';

-- A workspace-local work item can reference an existing case or a typed,
-- server-resolved observation. Work identity never grants enforcement rights.
CREATE TABLE plume.security_work_items (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('policy','execution','behavior','event','data_case','finding','defense','supply','transfer','contract')),
    target_digest text NOT NULL CHECK(target_digest ~ '^[0-9a-f]{64}$'),
    source_id bigint NOT NULL DEFAULT 0 CHECK(source_id>=0),
    signal text NOT NULL CHECK(signal ~ '^[a-z][a-z0-9_]{0,79}$'),
    source_ref text NOT NULL DEFAULT '' CHECK(length(source_ref)<=80),
    case_id bigint,
    origin_run_id bigint,
    latest_run_id bigint,
    recovery_run_id bigint,
    priority smallint NOT NULL CHECK(priority BETWEEN 1 AND 3),
    state text NOT NULL DEFAULT 'open' CHECK(state IN ('open','assigned','submitted','closed')),
    owner_id bigint,
    submitted_by bigint,
    reviewed_by bigint,
    resolution text NOT NULL DEFAULT '' CHECK(resolution IN ('','remediated','verified_effect','no_effect','false_positive','accepted_change','corrected')),
    evidence_digest text NOT NULL DEFAULT '' CHECK(evidence_digest='' OR evidence_digest ~ '^[0-9a-f]{64}$'),
    revision bigint NOT NULL DEFAULT 1 CHECK(revision>0),
    opened_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    last_seen timestamptz NOT NULL DEFAULT transaction_timestamp(),
    changed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    due_at timestamptz NOT NULL,
    escalated_at timestamptz,
    closed_at timestamptz,
    UNIQUE(workspace_id,id),
    UNIQUE(workspace_id,case_id),
    FOREIGN KEY(workspace_id,case_id) REFERENCES plume.ai_defense_cases(workspace_id,id) ON DELETE CASCADE,
    CHECK ((state='closed')=(closed_at IS NOT NULL)),
    CHECK (state='open' OR owner_id IS NOT NULL),
    CHECK (state NOT IN ('submitted','closed') OR (submitted_by IS NOT NULL AND evidence_digest<>'' AND resolution<>'')),
    CHECK (state<>'closed' OR (reviewed_by IS NOT NULL AND reviewed_by<>submitted_by))
);
CREATE UNIQUE INDEX security_work_active ON plume.security_work_items(workspace_id,kind,target_digest) WHERE state<>'closed';
CREATE INDEX security_work_history ON plume.security_work_items(workspace_id,kind,target_digest,id DESC);
CREATE INDEX security_work_due ON plume.security_work_items(due_at,id) WHERE state<>'closed' AND escalated_at IS NULL;
CREATE INDEX security_work_queue ON plume.security_work_items(workspace_id,state,priority,due_at,id);
CREATE INDEX security_work_expiry ON plume.security_work_items(opened_at,id);
CREATE TABLE plume.security_work_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id bigint NOT NULL,
    work_id bigint NOT NULL,
    actor_id bigint NOT NULL DEFAULT 0,
    action text NOT NULL CHECK (action IN ('opened','claim','assign','submit','approve','return','escalate','retested','regressed')),
    revision bigint NOT NULL,
    assigned_to bigint,
    resolution text NOT NULL DEFAULT '',
    evidence_digest text NOT NULL DEFAULT '' CHECK(evidence_digest='' OR evidence_digest ~ '^[0-9a-f]{64}$'),
    at timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE(workspace_id,work_id,revision),
    FOREIGN KEY(workspace_id,work_id) REFERENCES plume.security_work_items(workspace_id,id) ON DELETE CASCADE
);
