package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestMarketReadinessBoundToIndependentReviewAndDestinationPolicy(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	c := aiTestConfig()
	c.Policy.RequireZeroRetentionNoTraining = true
	contract := &aisecurity.DataHandling{EvidenceRef: "fixture", TrainingUse: "prohibited", AuthorizationExpiresAt: time.Now().UTC().Add(time.Hour)}
	c.Models[0].Handling, c.Tools[0].Handling = contract, contract
	if _, err := f.repo.SaveAISecurityConfiguration(ctx, f.ws.ID, f.user.ID, 0, c); err != nil {
		t.Fatal(err)
	}
	var reviewer int64
	if err := f.pool.QueryRow(ctx, `INSERT INTO plume.users(username,password_hash) VALUES($1,'unused') RETURNING id`, fmt.Sprintf("market-reviewer-%d", f.ws.ID)).Scan(&reviewer); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.pool.Exec(context.Background(), "DELETE FROM plume.workspaces WHERE id=$1", f.ws.ID)
		_, _ = f.pool.Exec(context.Background(), "DELETE FROM plume.users WHERE id=$1", reviewer)
	})
	if _, err := f.pool.Exec(ctx, `INSERT INTO plume.memberships(workspace_id,user_id,role) VALUES($1,$2,'reviewer')`, f.ws.ID, reviewer); err != nil {
		t.Fatal(err)
	}
	pack, err := f.repo.ImportAISecurityRegressionPack(ctx, f.ws.ID, f.user.ID, "", BaselineAISecurityRegressionPack())
	if err != nil {
		t.Fatal(err)
	}
	gate, err := f.repo.RunAISecurityRegression(ctx, f.ws.ID, f.user.ID, pack.ID)
	if err != nil || !gate.GateEligible {
		t.Fatal(err, gate.CoverageGaps)
	}
	if _, err = f.repo.PublishAISecurity(ctx, f.ws.ID, f.user.ID, 1, gate.ID, "self"); !errors.Is(err, ErrForbidden) {
		t.Fatal("self-review accepted", err)
	}
	if _, err = f.repo.PublishAISecurity(ctx, f.ws.ID, reviewer, 1, gate.ID, "independent"); err != nil {
		t.Fatal(err)
	}
	c.Policy.RequireZeroRetentionNoTraining = false
	if _, err = f.repo.SaveAISecurityConfiguration(ctx, f.ws.ID, f.user.ID, 1, c); err != nil {
		t.Fatal(err)
	}
	out, err := f.repo.AIMarketReadiness(ctx, f.ws.ID, reviewer, []string{"CN", "SG"})
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"published_catalog", "publication_review", "strict_destination_policy", "zero_retention_no_training"} {
		if !slices.ContainsFunc(out.Controls, func(v AIControlCoverage) bool { return v.Code == code && v.Status == "observed" }) {
			t.Fatalf("published %s lost after draft edit", code)
		}
	}
	m, e := f.repo.AIMonitor(ctx, f.ws.ID, reviewer)
	if e != nil || m.State != "pending" || m.NextCheckAt == nil || m.IntervalMinutes != 15 || m.RenewalDays != 30 || m.LastCheck != nil {
		t.Fatalf("monitor not queued at publication: %+v %v", m, e)
	}
	// The worker consumes a shared queue. Older fixtures may fill a whole
	// batch before this workspace is due to be picked up.
	runDue := func(t *testing.T) {
		t.Helper()
		cycle, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		const batch = 10
		for processed := 0; ; {
			n, err := f.repo.RunDueAIMonitors(cycle, batch)
			if err != nil || processed+n == 0 {
				t.Fatal("monitor worker", err, processed+n)
			}
			processed += n
			if n < batch {
				return
			}
		}
	}
	runDue(t)
	m, e = f.repo.AIMonitor(ctx, f.ws.ID, reviewer)
	if e != nil || m.State != "gaps" || m.LastCheck == nil || m.LastCheck.PublishedRevision != 1 || m.NextCheckAt == nil || m.NextCheckAt.Sub(m.LastCheck.AsOf) != 15*time.Minute ||
		!slices.Equal(m.LastCheck.Controls, out.Controls) || !slices.Equal(m.Actions, out.Actions) || len(m.Actions) == 0 {
		t.Fatal("monitor is not bound to the active catalog", e)
	}
	if !slices.ContainsFunc(m.Actions, func(a AIMonitorAction) bool {
		return a.Code == "renew_model_handling" && a.Affected > 0 && a.Priority == "renew"
	}) {
		t.Fatal("renewal not scheduled")
	}
	if _, e = f.repo.SetAIMonitorPolicy(ctx, f.ws.ID, reviewer, m.AIMonitorPolicy); !errors.Is(e, ErrForbidden) {
		t.Fatal("non-owner changed policy")
	}
	p := m.AIMonitorPolicy
	p.Mode = "manual"
	p.RenewalDays = 12
	m, e = f.repo.SetAIMonitorPolicy(ctx, f.ws.ID, f.user.ID, p)
	if e != nil || m.NextCheckAt != nil || m.Revision != 1 || m.State != "changed" {
		t.Fatal("manual override lost", e)
	}
	if _, e = f.repo.SetAIMonitorPolicy(ctx, f.ws.ID, f.user.ID, p); !errors.Is(e, ErrConflict) {
		t.Fatal("stale revision accepted")
	}
	m, e = f.repo.CheckAIMonitor(ctx, f.ws.ID, f.user.ID)
	if e != nil || m.LastCheck == nil || m.State != "gaps" || m.NextCheckAt != nil || m.RenewalDays != 12 {
		t.Fatal("manual check ignored policy", e)
	}
	summary, e := f.repo.AutomationStatus(ctx, f.ws.ID, reviewer)
	if e != nil || summary.AIMonitor.LastCheck == nil || summary.AIMonitor.LastCheck.PolicyRevision != m.Revision {
		t.Fatal("missing automation status", e)
	}
	events, e := f.repo.GatewayAudit(ctx, f.ws.ID, f.user.ID, 0, 100)
	if e != nil || !events.Valid || !slices.ContainsFunc(events.Items, func(v GatewayAuditEvent) bool { return v.Action == "gateway.monitor_policy_changed" }) {
		t.Fatal("missing verified policy audit", e)
	}
	var evals, raw int
	if e = f.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM plume.ai_security_evaluations WHERE workspace_id=$1),count(*) FILTER(WHERE last_check::text LIKE '%fixture%' OR last_check::text LIKE '%applicationId%') FROM plume.ai_security_monitors WHERE workspace_id=$1`, f.ws.ID).Scan(&evals, &raw); e != nil || evals != 1 || raw != 0 {
		t.Fatal("monitor created approval evidence or copied source details", e)
	}
	if _, e = f.repo.SaveGatewayConfig(ctx, f.ws.ID, f.user.ID, 0, gatewayTestConfig(0, 10, 100)); e != nil {
		t.Fatal(e)
	}
	m, e = f.repo.AIMonitor(ctx, f.ws.ID, reviewer)
	if e != nil || m.NextCheckAt != nil || m.State != "changed" {
		t.Fatal("gateway edit overrode manual schedule", e)
	}
	for _, mode := range []string{"interval", "automatic"} {
		p = m.AIMonitorPolicy
		p.Mode = mode
		if _, e = f.repo.SetAIMonitorPolicy(ctx, f.ws.ID, f.user.ID, p); e != nil {
			t.Fatal(e)
		}
		m, e = f.repo.CheckAIMonitor(ctx, f.ws.ID, f.user.ID)
		if e != nil || m.NextCheckAt == nil || m.LastCheck == nil {
			t.Fatal("check after mode change", e)
		}
		next := m.NextCheckAt
		if _, e = f.repo.InvalidateGatewayCache(ctx, f.ws.ID, f.user.ID, ""); e != nil {
			t.Fatal(e)
		}
		m, e = f.repo.AIMonitor(ctx, f.ws.ID, reviewer)
		if e != nil || m.State != "changed" || m.NextCheckAt == nil ||
			mode == "automatic" && !m.NextCheckAt.Before(*next) || mode == "interval" && !m.NextCheckAt.Equal(*next) {
			t.Fatal("gateway change missed scheduling policy", mode, m.State, e)
		}
	}
	for _, field := range []string{"controls,1,code", "technicalStatus", "renewals,0,kind", "asOf"} {
		if _, e = f.pool.Exec(ctx, `UPDATE plume.ai_security_monitors SET last_check=jsonb_set(last_check,string_to_array($2,','),'"private-marker"') WHERE workspace_id=$1`, f.ws.ID, field); e != nil {
			t.Fatal(e)
		}
		summary, e = f.repo.AutomationStatus(ctx, f.ws.ID, reviewer)
		if e != nil || summary.AIMonitor.LastCheck != nil || summary.AIMonitor.State != "invalid_snapshot" || len(summary.Channels) == 0 {
			t.Fatal("invalid snapshot was exposed or broke automation status", field, e)
		}
		if m, e = f.repo.CheckAIMonitor(ctx, f.ws.ID, f.user.ID); e != nil || m.LastCheck == nil {
			t.Fatal("snapshot was not rebuilt", e)
		}
	}
	t.Run("source changes invalidate capacity until rechecked", func(t *testing.T) {
		var digest string
		if err := f.pool.QueryRow(ctx, "SELECT published_digest FROM plume.ai_security_configurations WHERE workspace_id=$1", f.ws.ID).Scan(&digest); err != nil {
			t.Fatal(err)
		}
		src, err := f.repo.CreateAISecurityRuntimeSource(ctx, f.ws.ID, f.user.ID, AISecurityRuntimeSourceInput{
			Name: "Inventory", ApplicationID: c.Applications[0].ID, CatalogDigest: digest,
		}, fmt.Sprintf("%064x", f.ws.ID))
		if err != nil {
			t.Fatal(err)
		}
		checkCapacity := func(want int64) time.Time {
			t.Helper()
			current, err := f.repo.AIMonitor(ctx, f.ws.ID, reviewer)
			if err != nil || current.State != "pending" {
				t.Fatal("no early check", current.State, err)
			}
			runDue(t)
			current, err = f.repo.AIMonitor(ctx, f.ws.ID, reviewer)
			if err != nil || current.LastCheck == nil || current.NextCheckAt == nil || !slices.ContainsFunc(current.LastCheck.Controls, func(c AIControlCoverage) bool {
				return c.Code == "intake_capacity" && c.Observed == want
			}) {
				t.Fatal("capacity stale", err)
			}
			return *current.NextCheckAt
		}
		checkCapacity(1)
		revoke := func() {
			t.Helper()
			if err := f.repo.RevokeAISecurityRuntimeSource(ctx, f.ws.ID, f.user.ID, src.ID); err != nil {
				t.Fatal(err)
			}
		}
		revoke()
		next := checkCapacity(0)
		revoke()
		current, err := f.repo.AIMonitor(ctx, f.ws.ID, reviewer)
		if err != nil || current.NextCheckAt == nil || !current.NextCheckAt.Equal(next) {
			t.Fatal("repeat revoke enqueued a new check", err)
		}
	})
	t.Run("heartbeat expiry and recovery", func(t *testing.T) {
		node := GatewayNode{ID: "monitor-node", Status: "healthy"}
		beat := func() {
			t.Helper()
			if e := f.repo.GatewayHeartbeat(ctx, f.ws.Slug, node); e != nil {
				t.Fatal(e)
			}
		}
		read := func(due bool) AIMonitor {
			t.Helper()
			if due {
				runDue(t)
			}
			snapshot, err := f.repo.AIMonitor(ctx, f.ws.ID, reviewer)
			if err != nil || snapshot.LastCheck == nil {
				t.Fatal("missing check", err)
			}
			return snapshot
		}
		expire := func(stale bool) {
			t.Helper()
			if _, err := f.pool.Exec(ctx, `UPDATE plume.ai_security_monitors SET node_deadline=now()-interval '1 second' WHERE workspace_id=$1`, f.ws.ID); err != nil {
				t.Fatal(err)
			}
			if stale {
				if _, err := f.pool.Exec(ctx, `UPDATE plume.ai_gateway_nodes SET last_seen_at=now()-interval '2 minutes' WHERE workspace_id=$1`, f.ws.ID); err != nil {
					t.Fatal(err)
				}
			}
		}
		beat()
		if s := read(false); s.State != "changed" || !s.HealthyGatewayNow {
			t.Fatal("missed initial transition", s.State)
		}
		live := read(true)
		if !live.LastCheck.hasHealthyGateway() || !live.HealthyGatewayNow {
			t.Fatal("missed healthy heartbeat")
		}
		beat()
		expire(false)
		fresh := read(true)
		if !fresh.LastCheck.AsOf.Equal(live.LastCheck.AsOf) || !fresh.NextCheckAt.Equal(*live.NextCheckAt) {
			t.Fatal("ordinary heartbeat reset a full check")
		}
		expire(true)
		if s := read(false); s.State != "changed" || s.HealthyGatewayNow {
			t.Fatal("missed lost signal")
		}
		lost := read(true)
		if lost.LastCheck.hasHealthyGateway() || !lost.LastCheck.AsOf.After(live.LastCheck.AsOf) {
			t.Fatal("heartbeat timeout ignored")
		}
		beat()
		restored := read(true)
		if !restored.LastCheck.hasHealthyGateway() || !restored.HealthyGatewayNow {
			t.Fatal("missed recovered signal")
		}
		p := restored.AIMonitorPolicy
		p.Mode = "interval"
		if _, e := f.repo.SetAIMonitorPolicy(ctx, f.ws.ID, f.user.ID, p); e != nil {
			t.Fatal(e)
		}
		fixed := read(true)
		node.Status = "degraded"
		beat()
		if s := read(false); s.State != "changed" || s.HealthyGatewayNow || !s.NextCheckAt.Equal(*fixed.NextCheckAt) {
			t.Fatal("overrode fixed timer or exposed old status")
		}
	})
	if out.TechnicalStatus != "gaps" || !out.ManualReviewRequired {
		t.Fatal("unconnected gateway counted as ready")
	}
}
