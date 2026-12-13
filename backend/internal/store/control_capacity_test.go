package store

import (
	"errors"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
)

func TestGatewayControlApprovalReservesRoomForEveryOutstandingCommand(t *testing.T) {
	f := newOperationsFixture(t)
	ctx, repo, ws := f.ctx, f.repo, f.workspace
	gateway := func(name string) (int64, string) {
		t.Helper()
		token := operationsTestDigest(f.slug + name)
		s, e := repo.CreateRuntimeSource(ctx, ws.ID, f.owner.ID, name, name, "gateway", token)
		f.must(t, e)
		_, e = repo.DeliverRuntimeBatch(ctx, "gateway", token, operationsTestDigest(name), []runtimesecurity.Observation{{Method: "GET", Route: "/a", Status: 200, ObservedAt: time.Now().UTC()}, {Method: "GET", Route: "/b", Status: 200, ObservedAt: time.Now().UTC()}})
		f.must(t, e)
		return s.ID, token
	}
	propose := func(source int64, route string) ControlAction {
		t.Helper()
		a, e := repo.CreateControlAction(ctx, ws.ID, f.owner.ID, ControlActionInput{Kind: "block_api", RuntimeSourceID: source, Method: "GET", Route: route, Reason: "synthetic test", DurationMinutes: 5})
		f.must(t, e)
		return a
	}
	source, token := gateway("capacity")
	// The 199th slot includes an expired block which still needs a rollback
	// receipt. All three deliverable lifecycle states consume capacity.
	_, e := f.pool.Exec(ctx, `INSERT INTO plume.control_actions(workspace_id,actor_id,approved_by,kind,runtime_source_id,spec,reason,status,expires_at)
	SELECT $1,$2,$3,'block_api',$4,jsonb_build_object('method','GET','route','/fixture-'||i),'synthetic',
	CASE i%3 WHEN 0 THEN 'rollback_requested' WHEN 1 THEN 'applied' ELSE 'approved' END,
	now()+CASE WHEN i=199 THEN -interval '1 minute' ELSE interval '5 minutes' END FROM generate_series(1,199) i`, ws.ID, f.owner.ID, f.reviewer.ID, source)
	f.must(t, e)
	first, second := propose(source, "/a"), propose(source, "/b")
	type attempt struct {
		action ControlAction
		err    error
	}
	start := make(chan struct{})
	out := make(chan attempt, 2)
	for _, a := range []ControlAction{first, second} {
		go func() {
			<-start
			_, e := repo.ApproveControlAction(ctx, ws.ID, f.reviewer.ID, a.ID, a.Revision)
			out <- attempt{a, e}
		}()
	}
	close(start)
	var blocked ControlAction
	passed := 0
	for range 2 {
		r := <-out
		switch {
		case r.err == nil:
			passed++
		case errors.Is(r.err, ErrRuntimeLimit):
			blocked = r.action
		default:
			t.Fatal(r.err)
		}
	}
	if passed != 1 || blocked.ID == 0 {
		t.Fatalf("concurrent approvals beyond capacity: accepted %d, blocked %d", passed, blocked.ID)
	}
	cmds, e := repo.RuntimeControlCommands(ctx, token)
	f.must(t, e)
	if len(cmds) != 200 {
		t.Fatalf("command coverage %d", len(cmds))
	}
	other, _ := gateway("other-capacity")
	separate := propose(other, "/a")
	_, e = repo.ApproveControlAction(ctx, ws.ID, f.reviewer.ID, separate.ID, separate.Revision)
	f.must(t, e)
	failed := propose(source, "/b")
	_, e = f.pool.Exec(ctx, `UPDATE plume.control_actions SET status='failed' WHERE id=$1`, failed.ID)
	f.must(t, e)
	_, e = repo.RollbackControlAction(ctx, ws.ID, f.owner.ID, failed.ID, failed.Revision, "synthetic")
	f.want(t, e, ErrRuntimeLimit)
	var release ControlCommand
	for _, cmd := range cmds {
		if cmd.Phase == "rollback" {
			release = cmd
			break
		}
	}
	if release.ID == 0 {
		t.Fatal("missing eligible rollback")
	}
	receipt := ControlReceipt{ActionID: release.ID, Revision: release.Revision, Result: ControlResult{Phase: "rollback", Success: true, Code: "route_released", ObservedAt: time.Now().UTC()}}
	f.must(t, repo.RecordControlReceipt(ctx, "gateway", token, receipt))
	_, e = repo.ApproveControlAction(ctx, ws.ID, f.reviewer.ID, blocked.ID, blocked.Revision)
	f.must(t, e)
	cmds, e = repo.RuntimeControlCommands(ctx, token)
	f.must(t, e)
	if len(cmds) != 200 {
		t.Fatal("rollback did not release exactly one slot")
	}
	// Starting rollback on an already applied command does not grow the snapshot.
	for _, cmd := range cmds {
		if cmd.Status == "applied" {
			r, e := repo.RollbackControlAction(ctx, ws.ID, f.owner.ID, cmd.ID, cmd.Revision, "synthetic")
			f.must(t, e)
			f.must(t, repo.RecordControlReceipt(ctx, "gateway", token, ControlReceipt{ActionID: r.ID, Revision: r.Revision, Result: ControlResult{Phase: "rollback", Success: true, Code: "route_released", ObservedAt: time.Now().UTC()}}))
			break
		}
	}
	_, e = repo.RollbackControlAction(ctx, ws.ID, f.owner.ID, failed.ID, failed.Revision, "synthetic")
	f.must(t, e)
	// Storage from an older release can exceed capacity. Leave that inventory
	// intact and explicitly fail delivery, instead of silently dropping a block.
	_, e = f.pool.Exec(ctx, `INSERT INTO plume.control_actions(workspace_id,actor_id,approved_by,kind,runtime_source_id,spec,reason,status,expires_at) VALUES($1,$2,$3,'block_api',$4,'{"method":"GET","route":"/old"}','fixture','applied', now()+interval '5 minutes')`, ws.ID, f.owner.ID, f.reviewer.ID, source)
	f.must(t, e)
	_, e = repo.RuntimeControlCommands(ctx, token)
	f.want(t, e, ErrRuntimeLimit)
	var count int
	f.must(t, f.pool.QueryRow(ctx, `SELECT count(*) FROM plume.control_actions WHERE runtime_source_id=$1 AND status IN('approved','applied','rollback_requested')`, source).Scan(&count))
	if count != 201 {
		t.Fatalf("historical command set changed: %d", count)
	}
}
