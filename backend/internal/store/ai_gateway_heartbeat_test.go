package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestConcurrentFirstGatewayHeartbeatsAuditOneTransition(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	node := GatewayNode{ID: "synthetic-node", Status: "healthy", Version: "v1", Capabilities: []string{"streaming_strict_hold", "governed_fallback"}}
	// Neither waiter can see this uncommitted row. Both real upserts queue
	// on the same primary key until we roll it back.
	gate, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Rollback(context.Background())
	var blocker int32
	err = gate.QueryRow(ctx, `INSERT INTO plume.ai_gateway_nodes(workspace_id,id,status)
		VALUES ($1,$2,'healthy') RETURNING pg_backend_pid()`, f.ws.ID, node.ID).Scan(&blocker)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- f.repo.GatewayHeartbeat(ctx, f.ws.Slug, node) }()
	}
	for {
		var waiting int
		err = f.pool.QueryRow(ctx, `WITH RECURSIVE blocked(pid) AS (
			SELECT $1::int UNION SELECT a.pid FROM pg_stat_activity a
			JOIN blocked b ON b.pid=ANY(pg_blocking_pids(a.pid)) WHERE a.datname=current_database()
		) SELECT count(*)-1 FROM blocked`, blocker).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := gate.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	state := func(wantAudits, wantFailures int) time.Time {
		t.Helper()
		var audits, failures int
		var lastSeen time.Time
		err := f.pool.QueryRow(ctx, `SELECT n.failures,n.last_seen_at,
			(SELECT count(*) FROM plume.ai_gateway_audit a WHERE a.workspace_id=n.workspace_id
			 AND a.target=n.id AND a.action='gateway.node_state')
			FROM plume.ai_gateway_nodes n WHERE n.workspace_id=$1 AND n.id=$2`, f.ws.ID, node.ID).Scan(&failures, &lastSeen, &audits)
		if err != nil || failures != wantFailures || audits != wantAudits {
			t.Fatalf("got audits=%d failures=%d, want audits=%d failures=%d, err=%v", audits, failures, wantAudits, wantFailures, err)
		}
		return lastSeen
	}
	heartbeat := func() {
		t.Helper()
		if err := f.repo.GatewayHeartbeat(ctx, f.ws.Slug, node); err != nil {
			t.Fatal(err)
		}
	}
	first := state(1, 0)
	node.Failures = 7
	node.Capabilities = []string{"governed_fallback", "streaming_strict_hold", "streaming_strict_hold"}
	heartbeat()
	if !state(1, 7).After(first) {
		t.Fatal("unchanged capability set did not refresh liveness")
	}
	node.Capabilities = []string{"multimodal_projection"}
	heartbeat()
	state(2, 7)
	node.Status = "degraded"
	heartbeat()
	state(3, 7)
	node.Version = "v2"
	heartbeat()
	state(4, 7)
	heartbeat()
	state(4, 7)
	if err := f.repo.GatewayHeartbeat(ctx, "missing-"+f.ws.Slug, node); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing workspace: %v", err)
	}
}
