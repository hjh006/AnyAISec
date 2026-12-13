package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
)

func resultExpiryDenial() aisecurity.ResultEnvelope {
	return aisecurity.ResultEnvelope{Version: 1, Result: aisecurity.Result{
		EventID: strings.Repeat("a", 32), AttemptID: strings.Repeat("b", 32), Kind: "model", Stage: "decision",
		Decision: "deny", Code: "policy_denied", Execution: aisecurity.Execution{Outcome: "not_attempted"},
	}}
}

func TestStructuredResultRetryCrossesRetentionBoundary(t *testing.T) {
	for _, days := range []int{7, 30} {
		t.Run(fmt.Sprintf("%d-day workspace", days), func(t *testing.T) {
			f := assessmentSourceTestStore(t)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			source, token := retentionTestSource(t, f, 0)
			if _, err := f.repo.ResultRetention(ctx, f.ws.ID, f.user.ID, &days); err != nil {
				t.Fatal(err)
			}
			r := resultExpiryDenial()
			r.Result.ObservedAt = time.Now().UTC().Add(-8 * 24 * time.Hour)
			if _, err := f.repo.ReceiveGatewayResult(ctx, f.ws.Slug, r); !errors.Is(err, ErrInvalid) {
				t.Fatalf("8-day new gateway observation: %v", err)
			}
			if _, err := f.repo.ReceiveSourceResult(ctx, token, r); !errors.Is(err, ErrInvalid) {
				t.Fatalf("8-day new source observation: %v", err)
			}

			// Admit the two real requests within the seven-day ingestion window.
			// Hold the normal workspace cursor lock through its exact expiry.
			var expires time.Time
			if err := f.pool.QueryRow(ctx, `SELECT clock_timestamp()+interval '2 seconds'`).Scan(&expires); err != nil {
				t.Fatal(err)
			}
			r.Result.ObservedAt = expires.Add(-7 * 24 * time.Hour)
			first, err := f.repo.ReceiveGatewayResult(ctx, f.ws.Slug, r)
			if err != nil {
				t.Fatal(err)
			}
			sourceFirst, err := f.repo.ReceiveSourceResult(ctx, token, r)
			if err != nil {
				t.Fatal(err)
			}
			gate, err := f.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer gate.Rollback(context.Background())
			var gatePID int32
			if err = gate.QueryRow(ctx, `SELECT pg_backend_pid() FROM pg_advisory_xact_lock(hashtextextended('plume:structured-result-cursor',$1))`, f.ws.ID).Scan(&gatePID); err != nil {
				t.Fatal(err)
			}
			type outcome struct {
				id       int64
				replayed bool
				err      error
			}
			gatewayDone, sourceDone := make(chan outcome, 1), make(chan outcome, 1)
			go func() {
				rc, err := f.repo.ReceiveGatewayResult(ctx, f.ws.Slug, r)
				gatewayDone <- outcome{rc.ID, rc.Replayed, err}
			}()
			go func() {
				rc, err := f.repo.ReceiveSourceResult(ctx, token, r)
				sourceDone <- outcome{rc.ID, rc.Replayed, err}
			}()
			for {
				var waiting int
				err = f.pool.QueryRow(ctx, `WITH RECURSIVE waiters(pid) AS (
					SELECT $1::int UNION SELECT a.pid FROM pg_stat_activity a JOIN waiters w ON w.pid=ANY(pg_blocking_pids(a.pid))
					WHERE a.datname=current_database()
				) SELECT count(*)-1 FROM waiters`, gatePID).Scan(&waiting)
				if err != nil {
					t.Fatal(err)
				}
				if waiting == 2 {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if _, err = gate.Exec(ctx, `SELECT pg_sleep(GREATEST(0,extract(epoch FROM ($1::timestamptz-clock_timestamp())))+0.01)`, expires); err != nil {
				t.Fatal(err)
			}
			if err = gate.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			outcomes := []outcome{<-gatewayDone, <-sourceDone}
			for i, got := range outcomes {
				if days == 7 {
					if !errors.Is(got.err, ErrInvalid) {
						t.Errorf("expired path %d acknowledged retained receipt: %+v", i, got)
					}
				} else if got.err != nil || !got.replayed || got.id != []int64{first.ID, sourceFirst.ID}[i] {
					t.Errorf("retained exact retry on path %d lost its original receipt: %+v", i, got)
				}
			}
			var events, mirrors, receipts, audits int
			err = f.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM plume.structured_results WHERE workspace_id=$1),
				(SELECT count(*) FROM plume.ai_security_runtime_events WHERE source_id=$2),
				(SELECT receipt_count FROM plume.ai_security_runtime_sources WHERE id=$2),
				(SELECT count(*) FROM plume.ai_gateway_audit WHERE workspace_id=$1 AND action='gateway.call_denied')`, f.ws.ID, source).Scan(&events, &mirrors, &receipts, &audits)
			if err != nil || events != 2 || mirrors != 1 || receipts != 1 || audits != 1 {
				t.Fatalf("retry changed original side effects: %d %d %d %d, %v", events, mirrors, receipts, audits, err)
			}
		})
	}
}

func TestTaskCannotAdoptExpiredUnprunedResult(t *testing.T) {
	f, authorization := gatewayTestSetup(t, 1_000_000, 10_000, 1_000_000)
	ctx := t.Context()
	task, err := f.repo.CreateGatewayTask(ctx, f.ws.ID, f.user.ID, taskTestInput(t, f, authorization))
	if err != nil {
		t.Fatal(err)
	}
	fact := taskTestFact(t, f, task, authorization, strings.Repeat("4", 32))
	res := taskTestAuthorize(t, f, authorization, fact)
	r := resultExpiryDenial()
	r.Result.RuntimeVersion, r.Result.InspectionVersion = aisecurity.RuntimeProtocolVersion, aisecurity.InspectionVersion
	r.Result.ObservedAt = time.Now().UTC()
	r.Binding, r.ReservationID = res.RequestDigest, res.ReservationID
	rc, err := f.repo.ReceiveGatewayResult(ctx, f.ws.Slug, r)
	if err != nil {
		t.Fatal(err)
	}
	step := gatewaygovernance.TaskResultCompletion{EventID: r.Result.EventID, TaskCheckInput: fact}
	if _, err = f.repo.resultTaskCompletion(ctx, f.ws.Slug, step); err != nil {
		t.Fatalf("current task result missing: %v", err)
	}
	_, err = f.pool.Exec(ctx, `UPDATE plume.structured_results SET observed_at=clock_timestamp()-interval '8 days' WHERE workspace_id=$1 AND id=$2`, f.ws.ID, rc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.repo.resultTaskCompletion(ctx, f.ws.Slug, step); !errors.Is(err, ErrForbidden) {
		t.Errorf("task adopted expired result pending cleanup: %v", err)
	}
	thirty := 30
	if _, err = f.repo.ResultRetention(ctx, f.ws.ID, f.user.ID, &thirty); err != nil {
		t.Fatal(err)
	}
	if _, err = f.repo.resultTaskCompletion(ctx, f.ws.Slug, step); err != nil {
		t.Fatalf("task result retained under extended policy unavailable: %v", err)
	}
}
