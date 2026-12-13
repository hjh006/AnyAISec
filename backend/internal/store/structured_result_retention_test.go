package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

func retentionTestReport(id int) aisecurity.ResultEnvelope {
	return aisecurity.ResultEnvelope{Version: 1, Result: aisecurity.Result{
		EventID: fmt.Sprintf("%032x", id), ObservedAt: time.Now().UTC(),
		Kind: "openapi_scan", Stage: "completed", Decision: "allow", Code: "processed",
		Execution: aisecurity.Execution{Attempted: true, Outcome: "succeeded"},
	}}
}

func TestResultRetentionConcurrentWorkspaceAccess(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	expired, err := f.repo.ReceiveGatewayResult(ctx, f.ws.Slug, retentionTestReport(1))
	if err != nil {
		t.Fatal(err)
	}
	current, err := f.repo.ReceiveGatewayResult(ctx, f.ws.Slug, retentionTestReport(2))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(ctx, `UPDATE plume.structured_results SET observed_at=clock_timestamp()-interval '8 days' WHERE id=$1`, expired.ID); err != nil {
		t.Fatal(err)
	}

	t.Run("expiry applies before the worker runs", func(t *testing.T) {
		rows, err := f.repo.StructuredResults(ctx, f.ws.ID, f.user.ID, 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows.Items) != 1 || rows.Items[0].ID != current.ID {
			t.Fatal("expired result remained visible before maintenance")
		}
	})
	t.Run("a pending retention extension protects the stored result", func(t *testing.T) {
		update, err := f.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer update.Rollback(ctx)
		if _, err = update.Exec(ctx, `UPDATE plume.workspaces SET result_retention_days=30 WHERE id=$1`, f.ws.ID); err != nil {
			t.Fatal(err)
		}
		if _, err = f.repo.PruneExpiredResults(ctx); err != nil {
			t.Fatal(err)
		}
		if err = update.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err = f.repo.PruneExpiredResults(ctx); err != nil {
			t.Fatal(err)
		}
		page, err := f.repo.StructuredResults(ctx, f.ws.ID, f.user.ID, 0, 10)
		if err != nil || len(page.Items) != 2 {
			t.Fatalf("retention change lost a result: %v", err)
		}
		days := 7
		if _, err = f.repo.ResultRetention(ctx, f.ws.ID, f.user.ID, &days); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("an ordinary in-flight submission cannot starve cleanup", func(t *testing.T) {
		pending, err := f.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer pending.Rollback(ctx)
		// This insert holds the referencing transaction's normal KEY SHARE on
		// the workspace until commit. It must not block pruning another result.
		if _, err = pending.Exec(ctx, `INSERT INTO plume.structured_results(workspace_id,event_id,result,observed_at) VALUES($1,$2,'{}',clock_timestamp())`, f.ws.ID, retentionTestReport(3).Result.EventID); err != nil {
			t.Fatal(err)
		}
		if _, err = f.repo.PruneExpiredResults(ctx); err != nil {
			t.Fatal(err)
		}
		var found bool
		if err = f.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM plume.structured_results WHERE id=$1)`, expired.ID).Scan(&found); err != nil || found {
			t.Fatalf("expired result retained during ingestion: %v, %v", found, err)
		}
	})
}

func TestResultExpiryAtDatabaseInsertion(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	in := retentionTestReport(1)
	// Model a report whose receiving transaction was delayed on a source or
	// idempotency lock after the process validated its request.
	in.Result.ObservedAt = time.Now().UTC().Add(-aiRuntimeObservationDays*24*time.Hour - time.Second)
	err := pgx.BeginTxFunc(ctx, f.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		_, err := insertResult(ctx, tx, f.ws.ID, nil, in)
		return err
	})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("expired result accepted after admission: %v", err)
	}
	var n int
	if err = f.pool.QueryRow(ctx, `SELECT count(*) FROM plume.structured_results WHERE workspace_id=$1`, f.ws.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("stale insertion persisted: %d, %v", n, err)
	}
}

func retentionTestSource(t *testing.T, f assessmentSourceFixture, count int) (int64, string) {
	t.Helper()
	token := fmt.Sprintf("%064x", f.ws.ID)
	var id int64
	err := f.pool.QueryRow(t.Context(), `INSERT INTO plume.ai_security_runtime_sources(workspace_id,created_by,name,application_id,catalog_digest,token_hash,receipt_count)
		VALUES($1,$2,'fixture','fixture',repeat('a',64),$3,$4) RETURNING id`, f.ws.ID, f.user.ID, token, count).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id, token
}

func TestHistoricalResultReplayAcceptsEquivalentTimezones(t *testing.T) {
	f := assessmentSourceTestStore(t)
	_, token := retentionTestSource(t, f, 0)
	old := securityRuntimeAuditFixture(t, "fixture", strings.Repeat("a", 64))
	original, err := f.repo.ReceiveAISecurityRuntimeEvent(t.Context(), token, old)
	if err != nil {
		t.Fatal(err)
	}
	r, err := aisecurity.ProjectResult(old)
	if err != nil {
		t.Fatal(err)
	}
	r.ObservedAt = r.ObservedAt.In(time.FixedZone("UTC+8", 8*60*60))
	retry, err := f.repo.ReceiveSourceResult(t.Context(), token, aisecurity.ResultEnvelope{Version: 1, Result: r})
	if err != nil || !retry.Replayed || retry.ID != original.ID {
		t.Fatalf("equivalent local timestamp changed a historical receipt: %+v %v", retry, err)
	}
}

func TestResultRetentionBusySourceDoesNotBlockOtherTenants(t *testing.T) {
	busy := assessmentSourceTestStore(t)
	idle := assessmentSourceTestStore(t)
	ctx := t.Context()
	source, _ := retentionTestSource(t, busy, 501)
	var err error
	if _, err = busy.pool.Exec(ctx, `INSERT INTO plume.structured_results(workspace_id,source_id,event_id,result,observed_at)
		SELECT $1,$2,lpad(to_hex(n),32,'0'),'{"kind":"openapi_scan"}',clock_timestamp()-interval '8 days' FROM generate_series(1,501) n`, busy.ws.ID, source); err != nil {
		t.Fatal(err)
	}
	expired, err := idle.repo.ReceiveGatewayResult(ctx, idle.ws.Slug, retentionTestReport(1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = idle.pool.Exec(ctx, `UPDATE plume.structured_results SET observed_at=clock_timestamp()-interval '8 days' WHERE id=$1`, expired.ID); err != nil {
		t.Fatal(err)
	}
	pending, err := busy.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer pending.Rollback(ctx)
	if _, err = pending.Exec(ctx, `SELECT id FROM plume.ai_security_runtime_sources WHERE id=$1 FOR UPDATE`, source); err != nil {
		t.Fatal(err)
	}
	cycle, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if _, err = idle.repo.PruneExpiredResults(cycle); err != nil {
		t.Fatalf("busy source stopped cleanup for unrelated tenant: %v", err)
	}
	var remaining, busyRemaining, receipts int
	if err = busy.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM plume.structured_results WHERE workspace_id=$1), (SELECT count(*) FROM plume.structured_results WHERE workspace_id=$2), (SELECT receipt_count FROM plume.ai_security_runtime_sources WHERE id=$3)`, idle.ws.ID, busy.ws.ID, source).Scan(&remaining, &busyRemaining, &receipts); err != nil || remaining != 0 || busyRemaining != 501 || receipts != 501 {
		t.Fatalf("wrong tenant cleanup: %d %d %d, %v", remaining, busyRemaining, receipts, err)
	}
	if err = pending.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err = busy.repo.PruneExpiredResults(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err = busy.pool.QueryRow(ctx, `SELECT receipt_count FROM plume.ai_security_runtime_sources WHERE id=$1`, source).Scan(&receipts); err != nil || receipts != 0 {
		t.Fatalf("deferred source cleanup did not reconcile counters: %d %v", receipts, err)
	}
}

func TestResultRetentionSkipsLockedRowsBeforeBatchLimit(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	_, err := f.pool.Exec(ctx, `INSERT INTO plume.structured_results(workspace_id,event_id,result,observed_at)
	SELECT $1,lpad(to_hex(i),32,'0'),'{}',now()-interval '9 days'+i*interval '1 second' FROM generate_series(1,501) i`, f.ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	hold, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Rollback(ctx)
	if _, err := hold.Exec(ctx, `SELECT id FROM plume.structured_results WHERE workspace_id=$1 ORDER BY observed_at,id LIMIT 500 FOR UPDATE`, f.ws.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := f.repo.PruneExpiredResults(ctx); err != nil || n != 1 {
		t.Fatalf("unlocked result beyond the busy batch: removed %d, err %v", n, err)
	}
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if n, err := f.repo.PruneExpiredResults(ctx); err != nil || n != 500 {
		t.Fatalf("deferred batch: removed %d, err %v", n, err)
	}
}

func TestResultRetentionSkipsBusyWorkspaceBeforeBatchLimit(t *testing.T) {
	first, second := assessmentSourceTestStore(t), assessmentSourceTestStore(t)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	for _, f := range []assessmentSourceFixture{first, second} {
		_, err := f.pool.Exec(ctx, `INSERT INTO plume.structured_results(workspace_id,event_id,result,observed_at)
			SELECT $1,lpad(to_hex(i),32,'0'),'{}',now()-interval '9 days' FROM generate_series(1,500) i`, f.ws.ID)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, busy := range []assessmentSourceFixture{first, second} {
		hold, err := busy.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, err = hold.Exec(ctx, `UPDATE plume.workspaces SET result_retention_days=30 WHERE id=$1`, busy.ws.ID)
		if err != nil {
			_ = hold.Rollback(ctx)
			t.Fatal(err)
		}
		n, err := busy.repo.PruneExpiredResults(ctx)
		_ = hold.Rollback(ctx)
		if err != nil || n != 500 {
			t.Fatalf("available tenant: removed %d, err %v", n, err)
		}
		// With the first workspace no longer locked, only its 500 rows remain.
		if busy.ws.ID == first.ws.ID {
			var kept int
			if err = busy.pool.QueryRow(ctx, `SELECT count(*) FROM plume.structured_results WHERE workspace_id=$1`, busy.ws.ID).Scan(&kept); err != nil || kept != 500 {
				t.Fatal("uncommitted extension was ignored", kept, err)
			}
		}
	}
}
