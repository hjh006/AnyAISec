package store

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

// Force a unique collision at the final audit append in this fixture only.
// The immutable events stay untouched. An error after the earlier batch has
// completed must still roll back the whole request, including the rate charge.
func TestGatewayBatchedAuditFailureAndReceiptRecovery(t *testing.T) {
	f, in := gatewayTestSetup(t, 100, 1, 10)
	ctx := t.Context()
	ws := f.ws.ID
	moveHead := func(delta int) {
		t.Helper()
		tag, err := f.pool.Exec(ctx, `UPDATE plume.ai_gateway_audit_heads SET sequence=sequence+$2 WHERE workspace_id=$1`, ws, delta)
		if err != nil || tag.RowsAffected() != 1 {
			t.Fatalf("move test head: %v", err)
		}
	}
	head := func() GatewayAuditPage {
		t.Helper()
		page, err := f.repo.GatewayAuditMachine(ctx, f.ws.Slug, 0, 100)
		if err != nil || !page.Valid {
			t.Fatalf("broken audit chain: %v", err)
		}
		return page
	}
	before := head()
	moveHead(-1)
	if _, err := f.repo.AuthorizeGateway(ctx, in); !errors.Is(err, ErrConflict) {
		t.Fatalf("reservation missing audit conflict: %v", err)
	}
	moveHead(1)
	gatewayAssertUsage(t, f, 0, 0)
	var clean bool
	if err := f.pool.QueryRow(ctx, `SELECT
		NOT EXISTS(SELECT FROM plume.ai_gateway_windows WHERE workspace_id=$1)
		AND NOT EXISTS(SELECT FROM plume.ai_gateway_request_claims WHERE workspace_id=$1)
		AND NOT EXISTS(SELECT FROM plume.ai_gateway_reservations WHERE workspace_id=$1)
		AND NOT EXISTS(SELECT FROM plume.tenant_usage u JOIN plume.workspaces w ON w.tenant_id=u.tenant_id
			WHERE w.id=$1 AND u.kind='gateway' AND u.used>0)`, ws).Scan(&clean); err != nil || !clean {
		t.Fatalf("admission partially persisted: %v", err)
	}
	grant, err := f.repo.AuthorizeGateway(ctx, in)
	if err != nil || grant.Replayed {
		t.Fatalf("retry: %v", err)
	}
	event := aisecurity.ResultEnvelope{
		Version: 1, Binding: grant.RequestDigest, ReservationID: grant.ReservationID,
		Result: aisecurity.Result{EventID: grant.ReservationID, ObservedAt: time.Now().UTC(),
			Stage: "completed", Kind: "model", Decision: "allow", Code: "policy_evaluated",
			Execution: aisecurity.Execution{Attempted: true, Outcome: "succeeded", HTTPStatus: 200}},
	}
	moveHead(-1)
	if _, err := f.repo.ReceiveGatewayResult(ctx, f.ws.Slug, event); !errors.Is(err, ErrConflict) {
		t.Fatalf("settlement missing audit conflict: %v", err)
	}
	moveHead(1)
	gatewayAssertUsage(t, f, 10, 0)
	if err := f.pool.QueryRow(ctx, `SELECT state='reserved' AND last_audit IS NULL AND settled_at IS NULL
		AND NOT EXISTS(SELECT FROM plume.ai_gateway_runtime_events WHERE workspace_id=$1)
		AND NOT EXISTS(SELECT FROM plume.structured_results WHERE workspace_id=$1)
		AND NOT EXISTS(SELECT FROM plume.ai_gateway_route_health WHERE workspace_id=$1)
		FROM plume.ai_gateway_reservations WHERE workspace_id=$1 AND id=$2`, ws, grant.ReservationID).Scan(&clean); err != nil || !clean {
		t.Fatalf("receipt partially persisted: %v", err)
	}
	var receipts [12]ResultReceipt
	var wg sync.WaitGroup
	for i := range receipts {
		wg.Go(func() {
			var err error
			receipts[i], err = f.repo.ReceiveGatewayResult(ctx, f.ws.Slug, event)
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	fresh := 0
	for _, receipt := range receipts {
		if receipt.ID <= 0 || receipt.ID != receipts[0].ID {
			t.Fatal("terminal receipt mismatch")
		}
		if !receipt.Replayed {
			fresh++
		}
	}
	after := head()
	if fresh != 1 || after.HeadSequence != before.HeadSequence+2 {
		t.Fatalf("accepted %d, sequence delta %d", fresh, after.HeadSequence-before.HeadSequence)
	}
	gatewayAssertUsage(t, f, 0, 10)
	var linked bool
	if err := f.pool.QueryRow(ctx, `SELECT e.audit_sequence=$3 AND a.action='gateway.call_settled' AND a.target=e.reservation_id
		FROM plume.ai_gateway_runtime_events e JOIN plume.ai_gateway_audit a ON a.workspace_id=e.workspace_id AND a.sequence=e.audit_sequence
		WHERE e.workspace_id=$1 AND e.event_id=$2`, ws, event.Result.EventID, after.HeadSequence).Scan(&linked); err != nil || !linked {
		t.Fatalf("missing terminal audit link: %v", err)
	}
}

func TestGatewayAuditRequiresEachWrite(t *testing.T) {
	f, _ := gatewayTestSetup(t, 100, 1, 10)
	ctx := t.Context()
	err := pgx.BeginFunc(ctx, f.pool, func(tx pgx.Tx) error {
		var pending pgx.Batch
		pending.Queue(`UPDATE plume.ai_gateway_accounts SET reserved_micros=7 WHERE workspace_id=$1`, f.ws.ID).Exec(oneGatewayRow)
		pending.Queue(`UPDATE plume.ai_gateway_accounts SET reserved_micros=8 WHERE workspace_id=$1 AND application_id='absent'`, f.ws.ID).Exec(oneGatewayRow)
		return identityAuditAfter(ctx, tx, &pending, f.ws.ID, 0, "test", "missing", struct{}{})
	})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("missing change accepted: %v", err)
	}
	gatewayAssertUsage(t, f, 0, 0)
}
