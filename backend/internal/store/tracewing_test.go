package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aidranalysis"
	"github.com/hjh006/scarlet-plume/backend/internal/aidrsignal"
)

func TestAIDRGatewayProjection(t *testing.T) {
	f := assessmentSourceTestStore(t)
	root, child := seedAgentBehavior(t, f)
	ctx := t.Context()
	view, err := f.repo.AIDR(ctx, f.ws.ID, f.user.ID, 24)
	if err != nil || view.VerifiedSteps != 5 || view.ScannedSteps != 5 || len(view.Events) != 5 {
		t.Fatalf("receipt coverage %+v %v", view.AIDRWindow, err)
	}
	if !slices.ContainsFunc(view.Events, func(v AIDREvent) bool {
		return v.Kind == "output_blocked" && v.Source == "gateway" && v.Severity == "P1"
	}) {
		t.Fatal("missing post-dispatch fact")
	}
	for _, item := range view.Events {
		if item.EntityRef != view.Events[0].EntityRef {
			t.Fatal("delegation evidence lost")
		}
	}
	raw, _ := json.Marshal(view)
	for _, marker := range []string{root.ID, child.ID, "private-behavior", "ticket-17", "synthetic-content"} {
		if strings.Contains(string(raw), marker) {
			t.Fatal("raw data exposed")
		}
	}
	if kind, _ := aidrStep(behaviorPoint{AgentBehaviorStep: AgentBehaviorStep{Kind: "tool", Outcome: "denied"}, code: "tool_approval_required_or_mismatched"}); kind != "" {
		t.Fatal("pending approval counted as incident")
	}
}

func TestTracewingAutonomyAndIsolation(t *testing.T) {
	f, other := assessmentSourceTestStore(t), assessmentSourceTestStore(t)
	ctx, ws, actor := t.Context(), f.ws.ID, f.user.ID
	token := operationsTestDigest(fmt.Sprint("aidr", ws))
	_, e := f.repo.CreateOperationsSource(ctx, ws, actor, OperationsSourceInput{Kind: "aidr", Name: "source-" + strings.Repeat("3", 32), OwnerTeam: "security", SignalChannel: "identity"}, token)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC().Add(-time.Minute)
	for i := 1; i <= 12; i++ {
		_, e = f.repo.ReceiveAIDRSignal(ctx, token, aidrsignal.Report{EventRef: fmt.Sprintf("%064x", i), EntityRef: fmt.Sprintf("%064x", i+1), Source: "identity", Kind: "identity_risk", Severity: "P1", Product: "identity", ObservedAt: now.Add(time.Duration(i) * time.Second)})
		if e != nil {
			t.Fatal(e)
		}
	}
	plan, e := f.repo.SetTracewingPlan(ctx, ws, actor, 0, true)
	if e != nil || plan.Revision != 1 || !plan.Enabled {
		t.Fatal("plan", plan, e)
	}
	if _, e = f.repo.SetTracewingPlan(ctx, ws, actor, 0, false); !errors.Is(e, ErrConflict) {
		t.Fatal("stale revision", e)
	}
	exec := func(q string) {
		t.Helper()
		if _, e := f.pool.Exec(ctx, q, ws); e != nil {
			t.Fatal(e)
		}
	}
	exec("UPDATE plume.tenants SET paused=true WHERE id=(SELECT tenant_id FROM plume.workspaces WHERE id=$1)")
	if n, e := f.repo.RunDueTracewing(ctx, 2); n != 0 || e != nil {
		t.Fatal("paused tenant", n, e)
	}
	exec("UPDATE plume.tenants SET paused=false WHERE id=(SELECT tenant_id FROM plume.workspaces WHERE id=$1)")
	var group sync.WaitGroup
	for range 2 {
		group.Go(func() {
			if _, e := f.repo.RunDueTracewing(ctx, 2); e != nil {
				t.Error(e)
			}
		})
	}
	group.Wait()
	check := func(want int) TracewingDashboard {
		t.Helper()
		d, e := f.repo.Tracewing(ctx, ws, actor, 24)
		if e != nil || len(d.Cases) != want || d.Automation.LastRunAt == nil {
			t.Fatalf("%d automatic cases expected got %d: %v", want, len(d.Cases), e)
		}
		for _, item := range d.Cases {
			if !item.Automatic || item.Status != "open" || item.Investigation.Mode != "rules" || item.Finding.Severity != "P1" {
				t.Fatal("bad automatic investigation")
			}
		}
		return d
	}
	check(10)
	due := "UPDATE plume.tracewing_plans SET next_run_at=now()-interval '1 minute' WHERE workspace_id=$1"
	for range 2 {
		exec(due)
		if n, e := f.repo.RunDueTracewing(ctx, 1); n != 1 || e != nil {
			t.Fatal(n, e)
		}
		check(12)
	}
	d := check(12)
	if _, e := f.repo.OpenTracewingCase(ctx, other.ws.ID, other.user.ID, 24, d.Cases[0].Finding.Key); !errors.Is(e, ErrNotFound) {
		t.Fatal("foreign key resolved", e)
	}
	var n int
	if e = f.pool.QueryRow(ctx, "SELECT count(*) FROM plume.ai_defense_holds WHERE workspace_id=$1", ws).Scan(&n); e != nil || n != 0 {
		t.Fatal("collector triggered a hold", n, e)
	}
	exec("UPDATE plume.memberships SET role='operator' WHERE workspace_id=$1 AND role='owner'")
	exec(due)
	if _, e = f.repo.RunDueTracewing(ctx, 1); e != nil {
		t.Fatal(e)
	}
	d = check(12)
	if d.Automation.Enabled || d.Automation.Revision != 2 {
		t.Fatal("lost authority did not stop automation")
	}
	exec("UPDATE plume.tracewing_investigations SET created_at=now()-interval '400 days' WHERE workspace_id=$1")
	check(0)
	if _, e = f.repo.PruneExpiredVerifications(ctx); e != nil {
		t.Fatal(e)
	}
	if e = f.pool.QueryRow(ctx, "SELECT count(*) FROM plume.tracewing_investigations WHERE workspace_id=$1", ws).Scan(&n); e != nil || n != 0 {
		t.Fatal("expiry failed", e, n)
	}
}

func TestTracewingBatchFairness(t *testing.T) {
	var all []aidranalysis.Finding
	add := func(source, severity string) {
		key := fmt.Sprintf("%s:%d", source, len(all))
		all = append(all, aidranalysis.Finding{Key: key, Evidence: []string{key}, Severity: severity})
	}
	for range 20 {
		add("signal", "P1")
	}
	add("control", "P2")
	add("gateway", "P1")
	add("control", "P1")
	batch := tracewingBatch(all, map[string]bool{"signal:0": true})
	if len(batch) != 10 || batch[0].Key != "control:22" || batch[1].Key != "gateway:21" || batch[2].Key != "signal:1" || batch[9].Key != "signal:8" {
		t.Fatalf("unexpected rotation: %v", batch)
	}
}
