-- Dedicated single-workspace observation keys. No grant to query the platform,
-- to name a gateway credential or to execute a response.
CREATE TABLE plume.ai_observer_sources (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
    actor_id bigint NOT NULL REFERENCES plume.users(id),
    name text NOT NULL,
    kind text NOT NULL DEFAULT 'ai_observer' CHECK(kind='ai_observer'),
    mode text NOT NULL CHECK(mode IN ('listen','import')),
    token_digest text NOT NULL UNIQUE CHECK(token_digest ~ '^[0-9a-f]{64}$'),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    revoked_at timestamptz,
    listener_at timestamptz,
    listener_blocked boolean NOT NULL DEFAULT false,
    require_activity boolean NOT NULL DEFAULT false,
    event_count bigint NOT NULL DEFAULT 0,
    bucket_hour timestamptz,
    bucket_count integer NOT NULL DEFAULT 0,
    last_observed_at timestamptz,
    last_received_at timestamptz,
    UNIQUE(workspace_id,id)
);
CREATE UNIQUE INDEX ai_observer_active_name ON plume.ai_observer_sources(workspace_id, lower(name)) WHERE revoked_at IS NULL;

CREATE TABLE plume.ai_observations (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id bigint NOT NULL,
    source_id bigint NOT NULL,
    event_id text NOT NULL,
    trace_ref text,
    observed_at timestamptz NOT NULL,
    received_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    event jsonb NOT NULL CHECK(jsonb_typeof(event)='object'),
    FOREIGN KEY(workspace_id,source_id) REFERENCES plume.ai_observer_sources(workspace_id,id) ON DELETE CASCADE,
    UNIQUE(source_id,event_id)
);
CREATE INDEX ai_obs_trace ON plume.ai_observations(source_id,trace_ref,observed_at,id) WHERE trace_ref IS NOT NULL;
CREATE INDEX ai_obs_workspace ON plume.ai_observations(workspace_id,observed_at DESC,id DESC);
CREATE INDEX ai_obs_prune ON plume.ai_observations(observed_at);
CREATE INDEX ai_obs_source ON plume.ai_observations(source_id,id DESC);

-- A case groups repeated hits. An acknowledged case continues to receive
-- evidence. A new hit after resolution starts a new case.
CREATE TABLE plume.ai_defense_cases (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
    lane text NOT NULL CHECK(lane IN ('ai','data','coverage')),
    origin text NOT NULL,
    source_id bigint NOT NULL DEFAULT 0,
    credential_id bigint NOT NULL DEFAULT 0,
    operation text NOT NULL,
    signal text NOT NULL,
    priority smallint NOT NULL CHECK(priority BETWEEN 1 AND 3),
    state text NOT NULL DEFAULT 'open' CHECK(state IN ('open','acknowledged','resolved')),
    hits bigint NOT NULL CHECK(hits>0),
    denied bigint NOT NULL DEFAULT 0,
    reported_denied bigint NOT NULL DEFAULT 0,
    first_seen timestamptz NOT NULL,
    last_seen timestamptz NOT NULL,
    changed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    revision bigint NOT NULL DEFAULT 1,
    UNIQUE(workspace_id,id)
);
CREATE UNIQUE INDEX ai_defense_active ON plume.ai_defense_cases(workspace_id,origin,source_id,credential_id,operation,signal) WHERE state<>'resolved';
CREATE INDEX ai_defense_queue ON plume.ai_defense_cases(workspace_id,changed_at DESC,id DESC);
CREATE INDEX ai_defense_prune ON plume.ai_defense_cases(changed_at);

-- References only. No raw messages, tool payloads, arbitrary rule texts or
-- identity digests. Automatic decisions count only current, bound denials.
CREATE TABLE plume.ai_defense_evidence (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id bigint NOT NULL,
    case_id bigint NOT NULL,
    origin text NOT NULL,
    ref_id bigint NOT NULL,
    credential_id bigint NOT NULL DEFAULT 0,
    signal text NOT NULL,
    outcome text NOT NULL,
    categories text[] NOT NULL DEFAULT '{}',
    observed_at timestamptz NOT NULL,
    received_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    gateway_revision bigint NOT NULL DEFAULT 0,
    policy_revision bigint NOT NULL DEFAULT 0,
    FOREIGN KEY(workspace_id,case_id) REFERENCES plume.ai_defense_cases(workspace_id,id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX ai_defense_dedup ON plume.ai_defense_evidence(workspace_id,origin,ref_id) WHERE ref_id>0;
CREATE INDEX ai_defense_history ON plume.ai_defense_evidence(case_id,observed_at DESC,id DESC);
CREATE INDEX ai_defense_recent ON plume.ai_defense_evidence(workspace_id,observed_at DESC);
CREATE INDEX ai_defense_threshold ON plume.ai_defense_evidence(workspace_id,credential_id,gateway_revision,observed_at DESC) WHERE credential_id>0;
CREATE INDEX ai_defense_evidence_prune ON plume.ai_defense_evidence(observed_at);

CREATE TABLE plume.ai_defense_policies (
    workspace_id bigint PRIMARY KEY REFERENCES plume.workspaces(id) ON DELETE CASCADE,
    revision bigint NOT NULL CHECK(revision>0),
    actor_id bigint NOT NULL REFERENCES plume.users(id),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    gateway_revision bigint NOT NULL,
    catalog_digest text NOT NULL,
    settings jsonb NOT NULL CHECK(jsonb_typeof(settings)='object')
);
-- A hold never modifies the underlying credential. It cannot be extended by
-- retries and is checked against database time at request time, even if a
-- cleanup worker is not running.
CREATE TABLE plume.ai_defense_holds (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id bigint NOT NULL,
    case_id bigint NOT NULL,
    credential_id bigint NOT NULL REFERENCES plume.ai_gateway_credentials(id) ON DELETE CASCADE,
    actor_id bigint NOT NULL,
    policy_revision bigint NOT NULL DEFAULT 0,
    started_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    until_at timestamptz NOT NULL,
    released_at timestamptz,
    CHECK(until_at>started_at),
    FOREIGN KEY(workspace_id,case_id) REFERENCES plume.ai_defense_cases(workspace_id,id) ON DELETE CASCADE
);
CREATE INDEX ai_defense_isolated ON plume.ai_defense_holds(workspace_id,credential_id,until_at DESC) WHERE released_at IS NULL;
CREATE INDEX ai_defense_expiring ON plume.ai_defense_holds(until_at) WHERE released_at IS NULL;
CREATE INDEX ai_defense_cooldown ON plume.ai_defense_holds(workspace_id,credential_id,started_at DESC);

CREATE TABLE plume.ai_defense_actions (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
    case_id bigint,
    credential_id bigint NOT NULL DEFAULT 0,
    actor_id bigint NOT NULL DEFAULT 0,
    action text NOT NULL,
    policy_revision bigint NOT NULL DEFAULT 0,
    occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    until_at timestamptz,
    FOREIGN KEY(workspace_id,case_id) REFERENCES plume.ai_defense_cases(workspace_id,id) ON DELETE CASCADE
);
CREATE INDEX ai_defense_timeline ON plume.ai_defense_actions(case_id,id DESC);
CREATE INDEX ai_defense_latest ON plume.ai_defense_actions(workspace_id,id DESC);
CREATE INDEX ai_defense_actions_prune ON plume.ai_defense_actions(occurred_at);
-- Short-lived confirmation covers exact scope, settings, owner and gateway
-- revision. The browser cannot submit an unreviewed request as a confirmation.
CREATE TABLE plume.ai_defense_previews (
    workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
    actor_id bigint NOT NULL REFERENCES plume.users(id),
    request_digest text NOT NULL,
    challenge_digest text NOT NULL,
    valid_until timestamptz NOT NULL,
    PRIMARY KEY(workspace_id,actor_id)
);

CREATE VIEW plume.ai_observer_health AS
SELECT s.*,
 CASE
 WHEN m.role IS DISTINCT FROM 'owner' THEN 'source_owner'
 WHEN s.mode='listen' AND s.listener_blocked THEN 'feed_blocked'
 WHEN s.mode='listen' AND COALESCE(s.listener_at,s.created_at)<statement_timestamp()-interval '3 minutes' THEN 'feed_silent'
 WHEN s.require_activity AND COALESCE(s.last_observed_at,s.created_at)<statement_timestamp()-interval '24 hours' THEN 'feed_stale'
 WHEN s.mode='listen' AND s.listener_at IS NOT NULL THEN 'online'
 WHEN s.mode='import' AND s.last_received_at IS NOT NULL THEN 'received'
 ELSE 'waiting' END AS status
FROM plume.ai_observer_sources s
LEFT JOIN plume.memberships m ON m.workspace_id=s.workspace_id AND m.user_id=s.actor_id
WHERE s.revoked_at IS NULL;
