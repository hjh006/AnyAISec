package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aialert"
	"github.com/jackc/pgx/v5"
)

type AlertReaderInput struct {
	Name        string `json:"name"`
	MaxPriority int    `json:"maxPriority"`
}
type AlertReader struct {
	ID          int64      `json:"id"`
	Name        string     `json:"name"`
	MaxPriority int        `json:"maxPriority"`
	CreatedAt   time.Time  `json:"createdAt"`
	LastReadAt  *time.Time `json:"lastReadAt,omitempty"`
	LastAckAt   *time.Time `json:"lastAckAt,omitempty"`
	Authorized  bool       `json:"authorized"`
}

func (s *Store) CreateAlertReader(ctx context.Context, ws, actor int64, in AlertReaderInput, digest string) (out AlertReader, err error) {
	if !validAutomationAssetSource(in.Name) || in.MaxPriority < 1 || in.MaxPriority > 3 || !digestPattern.MatchString(digest) {
		return out, ErrInvalid
	}
	out.Name, out.MaxPriority, out.Authorized = in.Name, in.MaxPriority, true
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if e := runtimeOwner(ctx, tx, ws, actor); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('plume:alert-reader',$1))`, ws); e != nil {
			return e
		}
		var n int
		if e := tx.QueryRow(ctx, `SELECT count(*) FROM plume.ai_alert_readers WHERE workspace_id=$1 AND revoked_at IS NULL`, ws).Scan(&n); e != nil {
			return e
		}
		if n >= 8 {
			return ErrRuntimeLimit
		}
		if e := tx.QueryRow(ctx, `INSERT INTO plume.ai_alert_readers(workspace_id,actor_id,name,max_priority,token_digest)
   VALUES($1,$2,$3,$4,$5) RETURNING id,created_at`, ws, actor, in.Name, in.MaxPriority, digest).Scan(&out.ID, &out.CreatedAt); e != nil {
			return e
		}
		return identityAudit(ctx, tx, ws, actor, "defense.reader_created", "alerts", map[string]int64{"id": out.ID, "maxPriority": int64(in.MaxPriority)})
	})
	return out, storeError(err)
}
func (s *Store) RevokeAlertReader(ctx context.Context, ws, actor, id int64) error {
	return storeError(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if e := runtimeOwner(ctx, tx, ws, actor); e != nil {
			return e
		}
		tag, e := tx.Exec(ctx, `UPDATE plume.ai_alert_readers SET revoked_at=clock_timestamp() WHERE workspace_id=$1 AND id=$2 AND revoked_at IS NULL`, ws, id)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return ErrNotFound
		}
		return identityAudit(ctx, tx, ws, actor, "defense.reader_revoked", "alerts", map[string]int64{"id": id})
	}))
}

type AlertVersion = aialert.AlertVersion
type AlertSnapshot = aialert.AlertSnapshot
type AlertCloudEvent = aialert.AlertCloudEvent

func alertAuthority(ctx context.Context, tx pgx.Tx, digest string) (ws, id int64, priority int, err error) {
	if !digestPattern.MatchString(digest) {
		return 0, 0, 0, ErrAutomationUnauthorized
	}
	err = tx.QueryRow(ctx, `SELECT r.workspace_id,r.id,r.max_priority FROM plume.ai_alert_readers r
 JOIN plume.memberships m ON m.workspace_id=r.workspace_id AND m.user_id=r.actor_id AND m.role='owner'
 WHERE r.token_digest=$1 AND r.revoked_at IS NULL FOR UPDATE OF r FOR SHARE OF m`, digest).Scan(&ws, &id, &priority)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrAutomationUnauthorized
	}
	return
}

// Pull only the latest snapshot per changed case. A slow consumer coalesces
// repeated hits but can never advance past a concurrently committed update.
// Receipts are scoped to one reader, not a global offset.
func (s *Store) PullDefenseAlerts(ctx context.Context, digest string, limit int) (out []AlertCloudEvent, err error) {
	if limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	out = []AlertCloudEvent{}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		ws, reader, maxPriority, e := alertAuthority(ctx, tx, digest)
		if e != nil {
			return e
		}
		rows, e := tx.Query(ctx, `WITH pending AS (
   SELECT c.id,c.revision,c.lane,c.origin,c.operation,c.signal,c.priority,c.state,c.hits,c.denied,c.reported_denied,c.last_seen,c.changed_at
   FROM plume.ai_defense_cases c LEFT JOIN plume.ai_alert_delivery d ON d.reader_id=$2 AND d.case_id=c.id
   WHERE c.workspace_id=$1 AND c.priority<=$3 AND c.changed_at>statement_timestamp()-interval '7 days'
    AND (d.confirmed_revision IS NULL OR d.confirmed_revision<c.revision)
   ORDER BY c.changed_at,c.id LIMIT $4
  ), offered AS (
   INSERT INTO plume.ai_alert_delivery(workspace_id,reader_id,case_id,delivered_revision) SELECT $1,$2,id,revision FROM pending
   ON CONFLICT(reader_id,case_id) DO UPDATE SET delivered_revision=excluded.delivered_revision
  ) SELECT * FROM pending ORDER BY changed_at,id`, ws, reader, maxPriority, limit)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			ev := AlertCloudEvent{SpecVersion: aialert.Spec, Type: aialert.Type, Source: fmt.Sprintf("urn:scarletplume:workspace:%d", ws), DataContentType: "application/json"}
			d := &ev.Data
			if e = rows.Scan(&d.CaseID, &d.Revision, &d.Lane, &d.Origin, &d.Operation, &d.Signal, &d.Priority, &d.State, &d.Hits, &d.Blocked, &d.ReportedDenied, &d.LastSeen, &ev.Time); e != nil {
				return e
			}
			ev.ID = fmt.Sprintf("%d.%d", d.CaseID, d.Revision)
			out = append(out, ev)
		}
		if e = rows.Err(); e != nil {
			return e
		}
		_, e = tx.Exec(ctx, `UPDATE plume.ai_alert_readers SET last_read_at=clock_timestamp() WHERE id=$1`, reader)
		return e
	})
	return out, storeError(err)
}

func (s *Store) ConfirmDefenseAlerts(ctx context.Context, digest string, items []AlertVersion) error {
	if len(items) < 1 || len(items) > 100 {
		return ErrInvalid
	}
	seen := map[int64]bool{}
	for _, d := range items {
		if d.CaseID < 1 || d.Revision < 1 || seen[d.CaseID] {
			return ErrInvalid
		}
		seen[d.CaseID] = true
	}
	return storeError(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		ws, reader, _, e := alertAuthority(ctx, tx, digest)
		if e != nil {
			return e
		}
		tag, e := tx.Exec(ctx, `UPDATE plume.ai_alert_delivery d SET confirmed_revision=greatest(d.confirmed_revision,i.revision)
   FROM jsonb_to_recordset($3::jsonb) AS i("caseId" bigint,revision bigint)
   WHERE d.workspace_id=$1 AND d.reader_id=$2 AND d.case_id=i."caseId" AND i.revision<=d.delivered_revision`, ws, reader, items)
		if e != nil {
			return e
		}
		if int(tag.RowsAffected()) != len(items) {
			return ErrConflict
		}
		_, e = tx.Exec(ctx, `UPDATE plume.ai_alert_readers SET last_ack_at=clock_timestamp() WHERE id=$1`, reader)
		return e
	}))
}
