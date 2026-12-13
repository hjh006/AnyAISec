package store

import (
	"context"
	"github.com/jackc/pgx/v5"
)

// The minimum equals the maximum accepted event age. A purged event can never
// re-enter the accepted time window, even when a tenant later extends retention.
func (s *Store) ResultRetention(ctx context.Context, ws, actor int64, days *int) (int, error) {
	var current int
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, days != nil)
		if e != nil {
			return e
		}
		if days != nil {
			if role != "owner" {
				return ErrForbidden
			}
			if *days < aiRuntimeObservationDays || *days > 365 {
				return ErrInvalid
			}
			return tx.QueryRow(ctx, `UPDATE plume.workspaces SET result_retention_days=$2 WHERE id=$1 RETURNING result_retention_days`, ws, *days).Scan(&current)
		}
		return tx.QueryRow(ctx, `SELECT result_retention_days FROM plume.workspaces WHERE id=$1`, ws).Scan(&current)
	})
	return current, err
}

// Prune at most one batch. Source locks precede result deletion in the same
// order as ingestion. A shared workspace lock serializes expiry decisions with
// retention changes while allowing unrelated foreign-key inserts to continue.
func (s *Store) PruneExpiredResults(ctx context.Context) (int64, error) {
	var count int64
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		// Apply the batch limit to rows this worker can actually remove. A
		// retention change, an active source, or another worker can each hold
		// more than an entire batch without delaying other eligible results.
		return tx.QueryRow(ctx, `WITH available AS (
		  SELECT w.id,w.result_retention_days FROM plume.workspaces w
		  WHERE EXISTS (SELECT FROM plume.structured_results r WHERE r.workspace_id=w.id
		    AND r.observed_at<=statement_timestamp()-w.result_retention_days*interval '24 hours')
		  FOR SHARE OF w SKIP LOCKED
		), due AS (
		  SELECT e.id FROM available w CROSS JOIN LATERAL (
		    SELECT r.id FROM plume.structured_results r
		    WHERE r.workspace_id=w.id AND r.observed_at<=statement_timestamp()-w.result_retention_days*interval '24 hours'
		      AND (r.source_id IS NULL OR EXISTS (
		        SELECT FROM plume.ai_security_runtime_sources s WHERE s.id=r.source_id FOR UPDATE SKIP LOCKED
		      ))
		    ORDER BY r.observed_at,r.id LIMIT 500 FOR UPDATE OF r SKIP LOCKED
		  ) e LIMIT 500
		), removed AS (
		  DELETE FROM plume.structured_results e USING due WHERE e.id=due.id
		  RETURNING e.source_id,e.event_id,e.historical_source_replay,e.result->>'kind' AS kind
		), mirrors AS (
		  DELETE FROM plume.ai_security_runtime_events a USING removed r
		  WHERE a.source_id=r.source_id AND a.event_id=r.event_id AND NOT r.historical_source_replay AND r.kind IN ('model','tool','rag','output','unknown')
		), counters AS (
		  UPDATE plume.ai_security_runtime_sources s SET receipt_count=GREATEST(0,receipt_count-counts.n)
		  FROM (SELECT source_id,count(*)::integer AS n FROM removed WHERE source_id IS NOT NULL AND NOT historical_source_replay GROUP BY source_id) counts WHERE s.id=counts.source_id
		) SELECT count(*) FROM removed`).Scan(&count)
	})
	return count, err
}
