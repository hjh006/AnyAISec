package store

import (
	"context"
	"errors"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aiobserve"
	"github.com/jackc/pgx/v5"
)

type AIObserverInput struct {
	Name            string `json:"name"`
	Mode            string `json:"mode"`
	RequireActivity bool   `json:"requireActivity"`
}

type AIObserver struct {
	AIObserverInput
	ID             int64      `json:"id"`
	CreatedAt      time.Time  `json:"createdAt"`
	ListenerAt     *time.Time `json:"listenerAt,omitempty"`
	LastReceivedAt *time.Time `json:"lastReceivedAt,omitempty"`
	LastObservedAt *time.Time `json:"lastObservedAt,omitempty"`
	Count          int64      `json:"count"`
	Status         string     `json:"status"`
}

func (s *Store) CreateAIObserver(ctx context.Context, ws, actor int64, in AIObserverInput, digest string) (out AIObserver, err error) {
	if !validAutomationAssetSource(in.Name) || (in.Mode != "listen" && in.Mode != "import") || !digestPattern.MatchString(digest) {
		return out, ErrInvalid
	}
	out.AIObserverInput = in
	out.Status = "waiting"
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if e := runtimeOwner(ctx, tx, ws, actor); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('plume:ai-observers',$1))`, ws); e != nil {
			return e
		}
		var count int
		if e := tx.QueryRow(ctx, `SELECT count(*) FROM plume.ai_observer_sources WHERE workspace_id=$1 AND revoked_at IS NULL`, ws).Scan(&count); e != nil {
			return e
		}
		if count >= 50 {
			return ErrRuntimeLimit
		}
		if e := tx.QueryRow(ctx, `INSERT INTO plume.ai_observer_sources(workspace_id,actor_id,name,mode,require_activity,token_digest)
    VALUES($1,$2,$3,$4,$5,$6) RETURNING id,created_at`, ws, actor, in.Name, in.Mode, in.RequireActivity, digest).Scan(&out.ID, &out.CreatedAt); e != nil {
			return e
		}
		return identityAudit(ctx, tx, ws, actor, "defense.observer_created", "ai_observer", map[string]any{"id": out.ID, "mode": in.Mode, "requireActivity": in.RequireActivity})
	})
	return out, storeError(err)
}

func (s *Store) RevokeAIObserver(ctx context.Context, ws, actor, id int64) error {
	if id <= 0 {
		return ErrInvalid
	}
	return storeError(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if e := runtimeOwner(ctx, tx, ws, actor); e != nil {
			return e
		}
		tag, e := tx.Exec(ctx, `UPDATE plume.ai_observer_sources SET revoked_at=clock_timestamp()
   WHERE workspace_id=$1 AND id=$2 AND revoked_at IS NULL`, ws, id)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return ErrNotFound
		}
		if e = clearDefenseCoverage(ctx, tx, ws, "observer_health", id, "", "source_revoked", actor); e != nil {
			return e
		}
		return identityAudit(ctx, tx, ws, actor, "defense.observer_revoked", "ai_observer", map[string]int64{"id": id})
	}))
}

func (s *Store) ReceiveAIObservations(ctx context.Context, digest string, in aiobserve.Batch) (out aiobserve.Receipt, err error) {
	if !digestPattern.MatchString(digest) {
		return out, ErrAutomationUnauthorized
	}
	defer func() {
		if err != nil {
			s.recordRejectedQuality(ctx, digest, in, err)
		}
	}()
	if !in.Valid() {
		return out, ErrInvalid
	}
	items := make([]aiobserve.Event, 0, len(in.Events))
	byID := map[string]aiobserve.Event{}
	links := make(map[string][]aiobserve.ValueLink)
	for _, l := range in.ValueLinks {
		links[l.Event] = append(links[l.Event], l)
	}
	for _, item := range in.Events {
		if prior, ok := byID[item.ID]; ok {
			if gatewayDigest(prior) != gatewayDigest(item) {
				return out, ErrConflict
			}
			continue
		}
		byID[item.ID] = item
		items = append(items, item)
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var ws, source int64
		var now time.Time
		e := tx.QueryRow(ctx, `SELECT s.workspace_id,s.id,clock_timestamp() FROM plume.ai_observer_sources s
    JOIN plume.memberships m ON m.workspace_id=s.workspace_id AND m.user_id=s.actor_id AND m.role='owner'
    WHERE s.token_digest=$1 AND s.revoked_at IS NULL FOR UPDATE OF s FOR SHARE OF m`, digest).Scan(&ws, &source, &now)
		if errors.Is(e, pgx.ErrNoRows) {
			return ErrAutomationUnauthorized
		}
		if e != nil {
			return e
		}
		for _, item := range items {
			if !item.ObservedAt().After(now.Add(-24*time.Hour)) || item.ObservedAt().After(now.Add(2*time.Minute)) {
				return ErrInvalid
			}
		}
		// Concurrent writes for this key are serialized by the source row. Match
		// the entire typed record before treating a retry as successful.
		rows, e := tx.Query(ctx, `WITH batch AS (SELECT value AS event FROM jsonb_array_elements($3::jsonb)),
  known AS (SELECT b.event->>'id' AS eid, o.event=b.event AS same FROM batch b
    JOIN plume.ai_observations o ON o.source_id=$2 AND o.event_id=b.event->>'id'),
  saved AS (INSERT INTO plume.ai_observations(workspace_id,source_id,event_id,trace_ref,observed_at,event,value_links)
    SELECT $1,$2,event->>'id',NULLIF(event->>'trace',''),to_timestamp((event->>'observedMs')::double precision/1000),event,$4::jsonb->(event->>'id') FROM batch
    WHERE NOT EXISTS(SELECT FROM known WHERE eid=event->>'id') RETURNING id,event_id)
  SELECT id,event_id,true FROM saved UNION ALL SELECT 0::bigint,eid,same FROM known`, ws, source, items, links)
		if e != nil {
			return e
		}
		defer rows.Close()
		var latest time.Time
		batch := QualityBatch{QualityCounts: QualityCounts{Batches: 1}, Reason: "accepted"}
		var risks, contexts []defenseHit
		traces := map[string]bool{}
		for rows.Next() {
			var id int64
			var key string
			var same bool
			if e = rows.Scan(&id, &key, &same); e != nil {
				return e
			}
			if !same {
				return ErrConflict
			}
			if id == 0 {
				continue
			}
			out.Received++
			item := byID[key]
			if item.Inspection == "sampled" || item.Inspection == "limited" {
				batch.Checked++
			}
			if item.Inspection == "limited" {
				batch.Limited++
			}
			if chainRelevant(item) {
				traces[item.Trace] = true
			}
			if item.ObservedAt().After(latest) {
				latest = item.ObservedAt()
			}
			signal := item.Signal
			if item.ContextRisk && signal == "none" {
				signal = "injection"
			}
			if item.ContextRisk && signal != "injection" {
				contexts = append(contexts, defenseHit{Ref: id, Operation: item.Operation, Signal: "injection", Outcome: "observed", ObservedAt: item.ObservedAt()})
			}
			if signal == "none" {
				switch {
				case item.Outcome == "denied":
					signal = "policy_denied"
				case item.Outcome == "error":
					signal = "request_error"
				case len(item.Categories) > 0:
					signal = "data_exposure"
				default:
					continue
				}
			}
			outcome := item.Outcome
			if outcome == "denied" {
				outcome = "reported_denied"
			}
			risks = append(risks, defenseHit{Ref: id, Operation: item.Operation, Signal: signal, Outcome: outcome, Categories: item.Categories, ObservedAt: item.ObservedAt()})
		}
		if e = rows.Err(); e != nil {
			return e
		}
		batch.Accepted = int64(out.Received)
		batch.Duplicates = int64(len(in.Events) - out.Received)
		if batch.Duplicates > 0 {
			batch.Reason = "duplicate"
		}
		if e = saveQuality(ctx, tx, digest, batch); e != nil {
			return e
		}
		if out.Received == 0 {
			return nil
		}
		// Bound storage by new records, not calls. Replays cannot move either clock.
		var n int
		e = tx.QueryRow(ctx, `UPDATE plume.ai_observer_sources SET last_observed_at=greatest(last_observed_at,least($2,statement_timestamp())),
    last_received_at=statement_timestamp(),event_count=event_count+$3,
    bucket_hour=date_trunc('hour',statement_timestamp()),bucket_count=CASE WHEN bucket_hour=date_trunc('hour',statement_timestamp()) THEN bucket_count ELSE 0 END+$3
    WHERE id=$1 RETURNING bucket_count`, source, latest, out.Received).Scan(&n)
		if e != nil {
			return e
		}
		if n > 100000 {
			return ErrRuntimeLimit
		}
		if e = useTenantQuota(ctx, tx, ws, "observation", int(out.Received)); e != nil {
			return e
		}
		if _, e = defenseHits(ctx, tx, ws, "observer", source, defenseBinding{}, risks); e != nil {
			return e
		}
		if _, e = defenseHits(ctx, tx, ws, "observer_context", source, defenseBinding{}, contexts); e != nil {
			return e
		}
		chains, err := chainHits(ctx, tx, ws, source, traces)
		if err != nil {
			return err
		}
		_, e = defenseHits(ctx, tx, ws, "observer_chain", source, defenseBinding{}, chains)
		return e
	})
	if err != nil {
		return aiobserve.Receipt{}, storeError(err)
	}
	out.Version = aiobserve.Version
	out.Duplicate = len(in.Events) - out.Received
	out.Digest = in.Digest()
	return out, nil
}
