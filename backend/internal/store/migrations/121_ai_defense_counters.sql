-- Keep the live console independent of the number of observations in a day.
-- A statement adds one delta per minute of event time, including late arrivals.
-- Each writer owns its shard, so unrelated applications don't serialize on one
-- hot workspace counter. The server never uses these counters for enforcement.
CREATE TABLE plume.ai_defense_minutes (
    workspace_id bigint NOT NULL REFERENCES plume.workspaces(id) ON DELETE CASCADE,
    minute_at timestamptz NOT NULL,
    writer integer NOT NULL DEFAULT pg_backend_pid(),
    observations bigint NOT NULL DEFAULT 0,
    hits bigint NOT NULL DEFAULT 0,
    blocked bigint NOT NULL DEFAULT 0,
    reported bigint NOT NULL DEFAULT 0,
    repairs bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (workspace_id,minute_at,writer)
) WITH (fillfactor=75);
CREATE INDEX ai_defense_minutes_prune ON plume.ai_defense_minutes(minute_at);
CREATE INDEX ai_defense_repair_counts ON plume.ai_defense_actions(workspace_id,occurred_at)
    WHERE action IN ('repair_input','repair_output','repair_both');

CREATE FUNCTION plume.ai_defense_count_insert() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_TABLE_NAME='ai_observations' THEN
        INSERT INTO plume.ai_defense_minutes AS m (workspace_id,minute_at,observations)
        SELECT workspace_id,date_trunc('minute',observed_at),count(*) FROM ingested GROUP BY 1,2
        ON CONFLICT (workspace_id,minute_at,writer) DO UPDATE SET observations=m.observations+excluded.observations;
    ELSIF TG_TABLE_NAME='ai_defense_evidence' THEN
        INSERT INTO plume.ai_defense_minutes AS m (workspace_id,minute_at,hits,blocked,reported)
        SELECT workspace_id,date_trunc('minute',observed_at),count(*),
               count(*) FILTER (WHERE outcome='blocked'),count(*) FILTER (WHERE outcome='reported_denied')
        FROM ingested GROUP BY 1,2
        ON CONFLICT (workspace_id,minute_at,writer) DO UPDATE
        SET hits=m.hits+excluded.hits,blocked=m.blocked+excluded.blocked,reported=m.reported+excluded.reported;
    ELSE
        INSERT INTO plume.ai_defense_minutes AS m (workspace_id,minute_at,repairs)
        SELECT workspace_id,date_trunc('minute',occurred_at),count(*)
        FROM ingested WHERE action IN ('repair_input','repair_output','repair_both') GROUP BY 1,2
        ON CONFLICT (workspace_id,minute_at,writer) DO UPDATE SET repairs=m.repairs+excluded.repairs;
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER count_observations AFTER INSERT ON plume.ai_observations
    REFERENCING NEW TABLE AS ingested FOR EACH STATEMENT EXECUTE FUNCTION plume.ai_defense_count_insert();
CREATE TRIGGER count_defense_evidence AFTER INSERT ON plume.ai_defense_evidence
    REFERENCING NEW TABLE AS ingested FOR EACH STATEMENT EXECUTE FUNCTION plume.ai_defense_count_insert();
CREATE TRIGGER count_defense_repairs AFTER INSERT ON plume.ai_defense_actions
    REFERENCING NEW TABLE AS ingested FOR EACH STATEMENT EXECUTE FUNCTION plume.ai_defense_count_insert();

-- The upgrade takes the insert locks above in this transaction before
-- counting pre-upgrade data. The oldest partial minute is read at query time.
INSERT INTO plume.ai_defense_minutes(workspace_id,minute_at,writer,observations,hits,blocked,reported,repairs)
SELECT workspace_id,minute_at,0,sum(observations),sum(hits),sum(blocked),sum(reported),sum(repairs)
FROM (
    SELECT workspace_id,date_trunc('minute',observed_at) AS minute_at,count(*) AS observations,
           0 AS hits,0 AS blocked,0 AS reported,0 AS repairs
    FROM plume.ai_observations WHERE observed_at>=now()-interval '25 hours' GROUP BY 1,2
    UNION ALL
    SELECT workspace_id,date_trunc('minute',observed_at),0,count(*),
           count(*) FILTER (WHERE outcome='blocked'),count(*) FILTER (WHERE outcome='reported_denied'),0
    FROM plume.ai_defense_evidence WHERE observed_at>=now()-interval '25 hours' GROUP BY 1,2
    UNION ALL
    SELECT workspace_id,date_trunc('minute',occurred_at),0,0,0,0,count(*)
    FROM plume.ai_defense_actions WHERE occurred_at>=now()-interval '25 hours'
       AND action IN ('repair_input','repair_output','repair_both') GROUP BY 1,2
) k GROUP BY 1,2;
