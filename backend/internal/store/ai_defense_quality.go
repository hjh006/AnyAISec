package store

import (
	"context"
	"errors"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aiobserve"
	"github.com/jackc/pgx/v5"
)

// Each count belongs to exactly one outcome. Checked and Limited are coverage
// indicators within Accepted, never extra attempts. Unreadable counts envelopes.
type QualityCounts struct {
	Accepted      int64 `json:"accepted"`
	Duplicates    int64 `json:"duplicates"`
	Invalid       int64 `json:"invalid"`
	Unsupported   int64 `json:"unsupported"`
	OutsideWindow int64 `json:"outsideWindow"`
	Rejected      int64 `json:"rejected"`
	Checked       int64 `json:"checked"`
	Limited       int64 `json:"limited"`
	Unreadable    int64 `json:"unreadable"`
	Batches       int64 `json:"batches"`
	Failed        int64 `json:"failed"`
}
type QualityBatch struct {
	QualityCounts
	Reason string `json:"reason"`
}

func rejectedQuality(in aiobserve.Batch, cause error, now time.Time) QualityBatch {
	b := QualityBatch{QualityCounts: QualityCounts{Batches: 1, Failed: 1}, Reason: "invalid"}
	switch {
	case len(in.Events) == 0 || len(in.Events) > aiobserve.MaxBatch:
		b.Reason = "unreadable"
		b.Unreadable = 1
	case errors.Is(cause, ErrConflict), errors.Is(cause, ErrRuntimeLimit):
		b.Reason = "conflict"
		if errors.Is(cause, ErrRuntimeLimit) {
			b.Reason = "quota"
		}
		b.Rejected = int64(len(in.Events))
	default:
		for _, event := range in.Events {
			switch {
			case in.Version != aiobserve.Version || !event.SupportedFormat():
				b.Unsupported++
			case !event.Valid():
				b.Invalid++
			case !event.ObservedAt().After(now.Add(-24*time.Hour)) || event.ObservedAt().After(now.Add(2*time.Minute)):
				b.OutsideWindow++
			default:
				b.Rejected++ // Valid siblings of a rejected record were never committed.
			}
		}
		switch {
		case b.Unsupported > 0:
			b.Reason = "unsupported"
		case b.Invalid > 0:
			b.Reason = "invalid"
		case b.OutsideWindow > 0:
			b.Reason = "window"
		default:
			b.Reason = "envelope"
		}
	}
	return b
}

// No token, exception, user-provided label or payload is written to the ledger.
// Authorization follows the source, including revocation of its owner's role.
func saveQuality(ctx context.Context, tx pgx.Tx, digest string, b QualityBatch) error {
	_, err := tx.Exec(ctx, `WITH seq AS (
 UPDATE plume.ai_observer_sources s SET quality_sequence=quality_sequence+1
 WHERE s.token_digest=$1 AND s.revoked_at IS NULL AND EXISTS
  (SELECT 1 FROM plume.memberships m WHERE m.workspace_id=s.workspace_id AND m.user_id=s.actor_id AND m.role='owner')
 RETURNING s.workspace_id,s.id,s.quality_sequence,clock_timestamp() AS at
 ), detail AS (
 INSERT INTO plume.ai_observer_batch_log AS d(workspace_id,source_id,slot,received_at,summary)
 SELECT workspace_id,id,quality_sequence%64,at,$2::jsonb FROM seq
 ON CONFLICT (workspace_id,source_id,slot) DO UPDATE
 SET id=DEFAULT, received_at=excluded.received_at,summary=excluded.summary
 )
 INSERT INTO plume.ai_observer_quality AS q
 (workspace_id,source_id,bucket,batches,accepted,duplicates,invalid,unsupported,outside_window,rejected,unreadable,checked,limited,failed)
 SELECT workspace_id,id,date_trunc('minute',at),1,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12 FROM seq
 ON CONFLICT (workspace_id,source_id,bucket) DO UPDATE SET
 batches=q.batches+1, accepted=q.accepted+excluded.accepted,duplicates=q.duplicates+excluded.duplicates,
 invalid=q.invalid+excluded.invalid,unsupported=q.unsupported+excluded.unsupported,
 outside_window=q.outside_window+excluded.outside_window,rejected=q.rejected+excluded.rejected,
 unreadable=q.unreadable+excluded.unreadable,checked=q.checked+excluded.checked,
 limited=q.limited+excluded.limited,failed=q.failed+excluded.failed`,
		digest, b, b.Accepted, b.Duplicates, b.Invalid, b.Unsupported, b.OutsideWindow, b.Rejected, b.Unreadable, b.Checked, b.Limited, b.Failed)
	return err
}

// Failed requests must keep their original status even if diagnostic persistence
// fails. Never attribute a parse failure to an unauthenticated workspace.
func (s *Store) recordRejectedQuality(ctx context.Context, digest string, in aiobserve.Batch, cause error) {
	if !digestPattern.MatchString(digest) || !(errors.Is(cause, ErrInvalid) || errors.Is(cause, ErrRuntimeLimit) || errors.Is(cause, ErrConflict)) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	b := rejectedQuality(in, cause, time.Now())
	_ = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return saveQuality(ctx, tx, digest, b) })
}

func (s *Store) RecordUnreadableObservation(ctx context.Context, digest string) {
	s.recordRejectedQuality(ctx, digest, aiobserve.Batch{}, ErrInvalid)
}

type QualitySource struct {
	ID           int64      `json:"id"`
	Name         string     `json:"name"`
	Status       string     `json:"status"`
	LastBusiness *time.Time `json:"lastBusiness,omitempty"`
	QualityCounts
}
type QualityDetail struct {
	ID         int64        `json:"id"`
	SourceID   int64        `json:"sourceId"`
	ReceivedAt time.Time    `json:"receivedAt"`
	Summary    QualityBatch `json:"summary"`
}
type QualityInterval struct {
	Start time.Time `json:"start"`
	QualityCounts
}
type DiscoveryQuality struct {
	ID           int64      `json:"id"`
	Provider     string     `json:"provider"`
	Enabled      bool       `json:"enabled"`
	Runs         int64      `json:"runs"`
	Errors       int64      `json:"errors"`
	Sampled      int64      `json:"sampled"`
	Latest       *time.Time `json:"latest,omitempty"`
	LatestStatus string     `json:"latestStatus"`
	LastError    string     `json:"lastError,omitempty"`
	ErrorAt      *time.Time `json:"errorAt,omitempty"`
	RuleRuns     int64      `json:"ruleRuns"`
	Metadata     int64      `json:"metadata"`
}
type DefenseQuality struct {
	Since     time.Time          `json:"since"`
	AsOf      time.Time          `json:"asOf"`
	Trend     []QualityInterval  `json:"trend"`
	Sources   []QualitySource    `json:"sources"`
	Recent    []QualityDetail    `json:"recent"`
	Discovery []DiscoveryQuality `json:"discovery"`
}

const qualitySums = `coalesce(sum(q.accepted),0)::bigint,coalesce(sum(q.duplicates),0)::bigint,
 coalesce(sum(q.invalid),0)::bigint,coalesce(sum(q.unsupported),0)::bigint,
 coalesce(sum(q.outside_window),0)::bigint,coalesce(sum(q.rejected),0)::bigint,
 coalesce(sum(q.checked),0)::bigint,coalesce(sum(q.limited),0)::bigint,
 coalesce(sum(q.unreadable),0)::bigint,coalesce(sum(q.batches),0)::bigint,coalesce(sum(q.failed),0)::bigint`

func (s *Store) DefenseQuality(ctx context.Context, ws, actor int64, hours int, source int64) (out DefenseQuality, err error) {
	if (hours != 1 && hours != 24 && hours != 168) || source < 0 {
		return out, ErrInvalid
	}
	err = pgx.BeginTxFunc(ctx, s.pool, defenseRead, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		if e := tx.QueryRow(ctx, `SELECT date_trunc('minute',transaction_timestamp())-make_interval(hours=>$1)+interval '1 minute',transaction_timestamp()`, hours).Scan(&out.Since, &out.AsOf); e != nil {
			return e
		}
		var e error
		out.Sources, e = listDefenseRows[QualitySource](ctx, tx, `SELECT s.id,s.name,coalesce(h.status,'revoked'),s.last_observed_at,`+qualitySums+`
  FROM plume.ai_observer_sources s LEFT JOIN plume.ai_observer_health h ON s.id=h.id AND s.workspace_id=h.workspace_id
  LEFT JOIN plume.ai_observer_quality q ON q.workspace_id=s.workspace_id AND q.source_id=s.id AND q.bucket>=$2
  WHERE s.workspace_id=$1 AND (s.revoked_at IS NULL OR q.bucket IS NOT NULL)
  GROUP BY s.id,h.status ORDER BY sum(q.failed) DESC NULLS LAST,s.id DESC`, ws, out.Since)
		if e != nil {
			return e
		}
		step := map[int]int{1: 5, 24: 60, 168: 360}[hours]
		out.Trend, e = listDefenseRows[QualityInterval](ctx, tx, `WITH buckets AS (
 SELECT generate_series($2::timestamptz,transaction_timestamp(),make_interval(mins=>$4)) AS start_at
 ) SELECT b.start_at,`+qualitySums+` FROM buckets b LEFT JOIN plume.ai_observer_quality q ON
 q.workspace_id=$1 AND ($3::bigint=0 OR q.source_id=$3)
 AND q.bucket >= $2 AND date_bin(make_interval(mins=>$4),q.bucket,$2)=b.start_at
 GROUP BY b.start_at ORDER BY b.start_at`, ws, out.Since, source, step)
		if e != nil {
			return e
		}
		out.Recent, e = listDefenseRows[QualityDetail](ctx, tx, `SELECT id,source_id,received_at,summary FROM plume.ai_observer_batch_log
    WHERE workspace_id=$1 AND received_at>=$2 AND ($3::bigint=0 OR source_id=$3) ORDER BY id DESC LIMIT 64`, ws, out.Since, source)
		if e != nil {
			return e
		}
		out.Discovery, e = listDefenseRows[DiscoveryQuality](ctx, tx, `SELECT s.id,s.provider,s.enabled,count(r.id),count(*) FILTER (WHERE r.status='error'),
   count(*) FILTER (WHERE r.status='success' AND r.coverage->>'content' IN ('bounded_sample','bounded_local_file_content')),
   max(r.created_at),coalesce(max(r.status) FILTER (WHERE latest=1),''),
   coalesce(max(CASE WHEN r.error_code IN ('collection_failed','collection_timeout','rules_unavailable','upstream_stale') THEN r.error_code ELSE 'other' END) FILTER(WHERE r.status='error' AND latest_status=1),''),
   max(r.created_at) FILTER(WHERE r.status='error'),
   count(*) FILTER(WHERE r.status='success' AND r.has_rules),
   count(*) FILTER(WHERE r.status='success' AND r.coverage->>'content'='not_collected')
   FROM plume.discovery_sources s LEFT JOIN (
    SELECT source_id,id,created_at,status,coverage,error_code,classification_rules IS NOT NULL AS has_rules,
     row_number() OVER (PARTITION BY source_id ORDER BY created_at DESC,id DESC) latest,
     row_number() OVER (PARTITION BY source_id,status ORDER BY created_at DESC,id DESC) latest_status
    FROM plume.discovery_runs WHERE workspace_id=$1 AND created_at>=$2
   ) r ON r.source_id=s.id
   WHERE s.workspace_id=$1 GROUP BY s.id ORDER BY 5 DESC,s.id DESC`, ws, out.Since)
		return e
	})
	return out, storeError(err)
}
