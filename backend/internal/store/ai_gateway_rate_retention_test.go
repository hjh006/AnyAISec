package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestGatewayRateWindowExpiryPreservesLateSettlement(t *testing.T) {
	f, in := gatewayTestSetup(t, 100, 10, 100)
	ctx := t.Context()
	old, err := f.repo.AuthorizeGateway(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.pool.Exec(ctx, `WITH aged AS (
		UPDATE plume.ai_gateway_windows SET window_start=window_start-interval '2 hours'
		WHERE workspace_id=$1 RETURNING window_start
	) UPDATE plume.ai_gateway_reservations SET window_start=aged.window_start FROM aged WHERE id=$2`, f.ws.ID, old.ReservationID)
	if err != nil {
		t.Fatal(err)
	}
	in.RequestID = "current-rate-window-request"
	current, err := f.repo.AuthorizeGateway(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := f.repo.PruneExpiredGatewayRateWindows(ctx); err != nil || n < 1 {
		t.Fatalf("expired windows removed=%d, err=%v", n, err)
	}
	event := aisecurity.ResultEnvelope{
		Version: 1, ReservationID: old.ReservationID, Binding: old.RequestDigest,
		Result: aisecurity.Result{EventID: strings.Repeat("1", 32), AttemptID: strings.Repeat("2", 32),
			ObservedAt: time.Now().UTC(), Kind: "model", Stage: "decision", Decision: "deny",
			Code: "policy_denied", Execution: aisecurity.Execution{Outcome: "not_attempted"}},
	}
	first, err := f.repo.ReceiveGatewayResult(ctx, f.ws.Slug, event)
	if err != nil || first.Replayed {
		t.Fatalf("late result was not settled: %+v, err=%v", first, err)
	}
	again, err := f.repo.ReceiveGatewayResult(ctx, f.ws.Slug, event)
	if err != nil || !again.Replayed || again.ID != first.ID {
		t.Fatalf("late retry was not deduplicated: %+v, err=%v", again, err)
	}
	gatewayAssertUsage(t, f, current.MaxCostMicros, 0)
	var windows, requests, tokens, settled int64
	err = f.pool.QueryRow(ctx, `SELECT count(*),sum(requests),sum(tokens) FROM plume.ai_gateway_windows WHERE workspace_id=$1`, f.ws.ID).Scan(&windows, &requests, &tokens)
	if err != nil || windows != 1 || requests != 1 || tokens != current.MaxTokens {
		t.Fatalf("live rate window changed: count=%d requests=%d tokens=%d err=%v", windows, requests, tokens, err)
	}
	err = f.pool.QueryRow(ctx, `SELECT count(*) FROM plume.ai_gateway_reservations r
		JOIN plume.ai_gateway_audit a ON a.workspace_id=r.workspace_id AND a.target=r.id AND a.action='gateway.call_settled'
		WHERE r.id=$1 AND r.state='settled'`, old.ReservationID).Scan(&settled)
	if err != nil || settled != 1 {
		t.Fatalf("settlement evidence count=%d err=%v", settled, err)
	}
}

func TestGatewayRateWindowExpiryIsBoundedAndSkipsLockedRows(t *testing.T) {
	f, _ := gatewayTestSetup(t, 100, 10, 100)
	ctx := t.Context()
	_, err := f.pool.Exec(ctx, `INSERT INTO plume.ai_gateway_windows(workspace_id,application_id,window_start,requests,tokens)
		SELECT $1::bigint,'app',timestamptz '2000-01-01 00:00 UTC' + n * interval '1 minute',1,2 FROM generate_series(1,1002) n
		UNION ALL SELECT $1,'app',date_trunc('minute',statement_timestamp()) - interval '30 minutes',1,2`, f.ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	locked, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer locked.Rollback(ctx)
	var first time.Time
	err = locked.QueryRow(ctx, `SELECT window_start FROM plume.ai_gateway_windows WHERE workspace_id=$1
		ORDER BY window_start LIMIT 1 FOR UPDATE`, f.ws.ID).Scan(&first)
	if err != nil {
		t.Fatal(err)
	}
	deadline, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if n, err := f.repo.PruneExpiredGatewayRateWindows(deadline); err != nil || n != 1000 {
		t.Fatalf("first batch deleted=%d err=%v", n, err)
	}
	if n, err := f.repo.PruneExpiredGatewayRateWindows(deadline); err != nil || n != 1 {
		t.Fatalf("second batch deleted=%d err=%v", n, err)
	}
	if err := locked.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if n, err := f.repo.PruneExpiredGatewayRateWindows(ctx); err != nil || n != 1 {
		t.Fatalf("unlocked window deleted=%d err=%v", n, err)
	}
	var remaining int64
	err = f.pool.QueryRow(ctx, `SELECT count(*) FROM plume.ai_gateway_windows WHERE workspace_id=$1`, f.ws.ID).Scan(&remaining)
	if err != nil || remaining != 1 {
		t.Fatalf("recent window count=%d err=%v", remaining, err)
	}
}
