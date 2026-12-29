package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aidranalysis"
	"github.com/jackc/pgx/v5"
)

type TracewingPlan struct {
	WorkerRecovery
	Enabled   bool       `json:"enabled"`
	Revision  int64      `json:"revision"`
	LastRunAt *time.Time `json:"lastRunAt,omitempty"`
	NextRunAt *time.Time `json:"nextRunAt,omitempty"`
}

func readTracewingPlan(ctx context.Context, tx pgx.Tx, ws int64) (v TracewingPlan, e error) {
	e = tx.QueryRow(ctx, `SELECT revision,last_run_at,next_run_at,worker_failures,worker_retry_at
    FROM plume.tracewing_plans WHERE workspace_id=$1`, ws).Scan(&v.Revision, &v.LastRunAt, &v.NextRunAt, &v.WorkerFailures, &v.WorkerRetryAt)
	if errors.Is(e, pgx.ErrNoRows) {
		return v, nil
	}
	v.Enabled = v.NextRunAt != nil
	return
}

func (s *Store) SetTracewingPlan(ctx context.Context, ws, actor, rev int64, enabled bool) (v TracewingPlan, err error) {
	if rev < 0 {
		return v, ErrInvalid
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if e := runtimeOwner(ctx, tx, ws, actor); e != nil {
			return e
		}
		tag, e := tx.Exec(ctx, `INSERT INTO plume.tracewing_plans AS p(workspace_id,actor_id,next_run_at)
        SELECT $1::bigint,$2::bigint,CASE WHEN $3 THEN clock_timestamp() END
        WHERE $4::bigint=0 OR EXISTS (SELECT FROM plume.tracewing_plans WHERE workspace_id=$1 AND revision=$4)
        ON CONFLICT(workspace_id) DO UPDATE SET actor_id=$2,next_run_at=EXCLUDED.next_run_at,revision=p.revision+1,
          worker_failures=0,worker_retry_at=NULL WHERE p.revision=$4`, ws, actor, enabled, rev)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return ErrConflict
		}
		if v, e = readTracewingPlan(ctx, tx, ws); e != nil {
			return e
		}
		return identityAudit(ctx, tx, ws, actor, "tracewing.schedule", "tracewing", map[string]any{"revision": v.Revision, "enabled": enabled})
	})
	return v, storeError(err)
}

// No model call, tool execution, hold or remediation is reachable from this
// job. Automatic response still uses the gateway's independent signed evidence,
// policy revision, preview, hourly budget and expiry checks.
func (s *Store) RunDueTracewing(ctx context.Context, limit int) (int, error) {
	const due = `SELECT p.workspace_id,p.id,p.actor_id FROM plume.tracewing_plans p
    JOIN plume.workspaces w ON w.id=p.workspace_id JOIN plume.tenants t ON t.id=w.tenant_id
    WHERE NOT (t.paused OR t.suspended) AND p.next_run_at<=now()
     AND (p.worker_retry_at IS NULL OR p.worker_retry_at<=now())
    ORDER BY p.next_run_at,p.id FOR UPDATE OF p SKIP LOCKED LIMIT 1`
	return s.runDue(ctx, limit, 25, pgx.RepeatableRead, "tracewing_plans", due, func(tx pgx.Tx, ws, _, actor int64) error {
		if e := runtimeOwner(ctx, tx, ws, actor); e != nil {
			if !errors.Is(e, ErrNotFound) && !errors.Is(e, ErrForbidden) {
				return e
			}
			if _, e = tx.Exec(ctx, `UPDATE plume.tracewing_plans SET next_run_at=NULL,revision=revision+1,worker_failures=0,worker_retry_at=NULL WHERE workspace_id=$1`, ws); e != nil {
				return e
			}
			return identityAudit(ctx, tx, ws, 0, "tracewing.authority_lost", "tracewing", map[string]bool{"enabled": false})
		}
		v, e := tracewingWindow(ctx, tx, ws, 24)
		if e != nil {
			return e
		}
		keys := []string{}
		for _, f := range v.Findings {
			if f.Severity == "P1" {
				keys = append(keys, f.Key)
			}
		}
		rows, e := tx.Query(ctx, `SELECT finding_key FROM plume.tracewing_investigations WHERE workspace_id=$1 AND finding_key=ANY($2)`, ws, keys)
		if e != nil {
			return e
		}
		existing, e := pgx.CollectRows(rows, pgx.RowTo[string])
		if e != nil {
			return e
		}
		done := map[string]bool{}
		for _, k := range existing {
			done[k] = true
		}
		events := analysisEvents(v.Events)
		for _, f := range tracewingBatch(v.Findings, done) {
			report := aidranalysis.InvestigateOffline(f, events)
			if v.Truncated {
				report.Gaps = append(report.Gaps, "分析窗口已截断，补查未纳入的事件。")
			}
			if _, e = saveTracewingCase(ctx, tx, ws, 0, snapshotTracewing(f, v.Events, report)); e != nil {
				return e
			}
		}
		_, e = tx.Exec(ctx, `UPDATE plume.tracewing_plans SET last_run_at=now(),next_run_at=clock_timestamp()+interval '1 minute',
          worker_failures=0,worker_retry_at=NULL WHERE workspace_id=$1`, ws)
		return e
	})
}

// Rotate between local checks, gateway receipts and external signals.
// No single source can consume the entire batch when other work is pending.
func tracewingBatch(all []aidranalysis.Finding, done map[string]bool) []aidranalysis.Finding {
	const limit = 10
	var queues [3][]aidranalysis.Finding
	for _, f := range all {
		if f.Severity != "P1" || done[f.Key] || len(f.Evidence) == 0 {
			continue
		}
		i := 1
		switch {
		case strings.HasPrefix(f.Evidence[0], "control:"):
			i = 0
		case strings.HasPrefix(f.Evidence[0], "signal:"):
			i = 2
		}
		if len(queues[i]) < limit {
			queues[i] = append(queues[i], f)
		}
	}
	batch := make([]aidranalysis.Finding, 0, limit)
	for r := range limit {
		for _, q := range queues {
			if r < len(q) {
				batch = append(batch, q[r])
			}
			if len(batch) == limit {
				return batch
			}
		}
	}
	return batch
}
