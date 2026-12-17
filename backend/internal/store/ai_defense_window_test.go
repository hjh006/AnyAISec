package store

import (
	"context"
	"github.com/jackc/pgx/v5"
	"testing"
	"time"
)

func TestDefenseMinuteWindowEdges(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx, s, ws, actor := t.Context(), f.repo, f.ws.ID, f.user.ID
	source, e := s.CreateAIObserver(ctx, ws, actor, AIObserverInput{Name: "统计窗口", Mode: "import"}, gatewayDigest(f.ws.Slug))
	defenseOK(t, e)
	at := time.Now().UTC().Truncate(time.Minute).Add(27 * time.Second)
	start := at.Add(-24 * time.Hour)
	var id int64
	e = f.pool.QueryRow(ctx, `INSERT INTO plume.ai_defense_cases(workspace_id,lane,origin,source_id,operation,signal,priority,hits,first_seen,last_seen)
 VALUES ($1,'data','observer',$2,'chat','sensitive_input',2,8,$3,$4) RETURNING id`, ws, source.ID, start, at).Scan(&id)
	defenseOK(t, e)
	insert := func(ctx context.Context, tx pgx.Tx) error {
		// Deliberately non-chronological, including exact cut-off, late arrival,
		// first and last partial minutes, and skew accepted by the receiver.
		times := []time.Time{start, start.Add(-time.Minute), start.Add(-time.Microsecond), at.Add(time.Minute), start.Add(time.Second), start.Truncate(time.Minute).Add(time.Minute), start.Truncate(time.Minute).Add(time.Hour), at.Add(-time.Second)}
		_, err := tx.Exec(ctx, `WITH a AS (
  INSERT INTO plume.ai_observations(workspace_id,source_id,event_id,observed_at,event)
    SELECT $1,$2,md5(t::text),t,'{}' FROM unnest($3::timestamptz[]) t
    RETURNING id,observed_at
 ), b AS (
  INSERT INTO plume.ai_defense_evidence(workspace_id,case_id,origin,ref_id,signal,outcome,observed_at)
    SELECT $1,$4,'observer',id,'sensitive_input','reported_denied',observed_at FROM a
 )
 INSERT INTO plume.ai_defense_actions(workspace_id,case_id,action,occurred_at)
 SELECT $1,$4,'repair_both',observed_at FROM a`, ws, source.ID, times, id)
		return err
	}
	defenseOK(t, pgx.BeginFunc(ctx, f.pool, func(tx pgx.Tx) error { return insert(ctx, tx) }))
	tx, e := f.pool.Begin(ctx)
	defenseOK(t, e)
	_, e = tx.Exec(ctx, `INSERT INTO plume.ai_defense_actions(workspace_id,action,occurred_at) VALUES ($1,'repair_output',$2)`, ws, at)
	defenseOK(t, e)
	defenseOK(t, tx.Rollback(ctx))
	_, e = f.pool.Exec(ctx, `INSERT INTO plume.ai_defense_actions(workspace_id,action,occurred_at) VALUES ($1,'release',$2)`, ws, at)
	defenseOK(t, e)
	view := DefenseOverview{AsOf: at}
	defenseOK(t, pgx.BeginTxFunc(ctx, f.pool, defenseRead, func(tx pgx.Tx) error { return readDefenseWindow(ctx, tx, ws, &view) }))
	m := view.Metrics
	if m.Observations != 5 || m.Alerts != 5 || m.ReportedDenied != 5 || m.Blocked != 0 || m.Repairs != 5 ||
		len(view.Trend) != 24 || view.Trend[0].Hits != 2 || view.Trend[1].Hits != 1 || view.Trend[23].Hits != 2 {
		t.Fatalf("edge / late / rollback counts %+v %+v", m, view.Trend)
	}
}
