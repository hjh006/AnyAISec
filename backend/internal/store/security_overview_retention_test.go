package store

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestResultRetentionAppliesToTrendAndMirrorReadsBeforeCleanup(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	token := operationsTestDigest(f.ws.Slug)
	var source int64
	must(f.pool.QueryRow(ctx, `INSERT INTO plume.ai_security_runtime_sources(workspace_id,created_by,name,application_id,catalog_digest,token_hash) VALUES($1,$2,'Fixture','app',$3,$4) RETURNING id`, f.ws.ID, f.user.ID, operationsTestDigest("catalog"), token).Scan(&source))
	makeReport := func(event, attempt int) aisecurity.ResultEnvelope {
		return aisecurity.ResultEnvelope{Version: 1, Result: aisecurity.Result{EventID: fmt.Sprintf("%032x", event), AttemptID: fmt.Sprintf("%032x", attempt), ObservedAt: time.Now().UTC(), Kind: "model", Stage: "decision", Decision: "deny", Code: "policy_evaluated", Execution: aisecurity.Execution{Outcome: "not_attempted"}}}
	}
	direct := makeReport(1, 1)
	_, err := f.repo.ReceiveGatewayResult(ctx, f.ws.Slug, direct)
	must(err)
	expired := makeReport(2, 2)
	removed, err := f.repo.ReceiveSourceResult(ctx, token, expired)
	must(err)
	legacy := makeReport(3, 3)
	historical, err := f.repo.ReceiveSourceResult(ctx, token, legacy)
	must(err)
	// This older-protocol receipt was already present when the customer replayed it.
	_, err = f.pool.Exec(ctx, `UPDATE plume.structured_results SET historical_source_replay=true WHERE workspace_id=$1 AND source_id=$2 AND event_id=$3`, f.ws.ID, source, legacy.Result.EventID)
	must(err)
	keep := makeReport(4, 1) // Same attempt as the older direct result, still in retention.
	current, err := f.repo.ReceiveSourceResult(ctx, token, keep)
	must(err)
	_, err = f.pool.Exec(ctx, `UPDATE plume.structured_results SET observed_at=clock_timestamp()-interval '8 days' WHERE workspace_id=$1 AND event_id=ANY($2)`, f.ws.ID, []string{direct.Result.EventID, expired.Result.EventID, legacy.Result.EventID})
	must(err)
	check := func(t *testing.T) {
		t.Helper()
		trend, err := f.repo.SecurityOverview(ctx, f.ws.ID, f.user.ID, 30)
		if err != nil || trend.Counts.Denied != 2 {
			t.Errorf("30-day trend: deny=%d, want 2; err=%v", trend.Counts.Denied, err)
		}
		view, err := f.repo.AISecurityRuntimeEvidence(ctx, f.ws.ID, f.user.ID)
		if err != nil || len(view.Events) != 2 || view.Events[0].ID != current.ID || view.Events[1].ID != historical.ID {
			t.Errorf("mirror page: %d events, want current result and preserved legacy receipt; err=%v", len(view.Events), err)
		}
		_, err = f.repo.AISecurityRuntimeInvestigation(ctx, f.ws.ID, f.user.ID, removed.ID, "", "")
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("expired investigation anchor still visible: %v", err)
		}
		_, err = f.repo.AISecurityRuntimeInvestigation(ctx, f.ws.ID, f.user.ID, historical.ID, "", "")
		if err != nil {
			t.Errorf("historical receipt was hidden: %v", err)
		}
	}
	t.Run("expired rows still on disk", check)
	_, err = f.repo.PruneExpiredResults(ctx)
	must(err)
	t.Run("worker already completed", check)
}
