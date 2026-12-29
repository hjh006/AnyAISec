package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestVerificationWorkContinuity(t *testing.T) {
	t.Run("high_verification_vs_defense", func(t *testing.T) {
		f := assessmentSourceTestStore(t)
		ctx, ws, actor := t.Context(), f.ws.ID, f.user.ID
		cfg := aiTestConfig()
		cfg.Policy.BlockedInputPatterns = []string{"configuration gate synthetic"}
		if _, e := f.repo.SaveAISecurityConfiguration(ctx, ws, actor, 0, cfg); e != nil {
			t.Fatal(e)
		}
		var count int
		cases := func() int {
			if e := f.pool.QueryRow(ctx, `SELECT count(*) FROM plume.ai_defense_cases WHERE workspace_id=$1`, ws).Scan(&count); e != nil {
				t.Fatal(e)
			}
			return count
		}
		before := cases()
		v, e := f.repo.RunContinuousVerification(ctx, ws, actor)
		if e != nil {
			t.Fatal(e)
		}
		first := v.Runs[0]
		r, e := f.repo.VerificationReport(ctx, ws, actor, first.ID)
		if e != nil {
			t.Fatal(e)
		}
		if r.Priority != "high" || first.Retest == nil || first.Retest.Open == 0 || cases()-before != r.Open {
			t.Fatalf("handoff %d/%d", cases()-before, r.Open)
		}
		firstCases := cases()
		digest := operationsTestDigest(f.ws.Slug + "-reader")
		if _, e = f.repo.CreateAlertReader(ctx, ws, actor, AlertReaderInput{Name: "on-call", MaxPriority: 1}, digest); e != nil {
			t.Fatal(e)
		}
		alerts, e := f.repo.PullDefenseAlerts(ctx, digest, 100)
		if e != nil || len(alerts) != r.Open {
			t.Fatal("alert", len(alerts), e)
		}
		var ack []AlertVersion
		for _, a := range alerts {
			if !a.Valid() || a.Data.Origin != "verification" || a.Data.Blocked != 0 {
				t.Fatal("false enforcement", a)
			}
			ack = append(ack, AlertVersion{CaseID: a.Data.CaseID, Revision: a.Data.Revision})
		}
		if e = f.repo.ConfirmDefenseAlerts(ctx, digest, ack); e != nil {
			t.Fatal(e)
		}
		if e = f.repo.ActOnDefenseCase(ctx, ws, actor, alerts[0].Data.CaseID, DefenseCommand{Revision: 1, Action: "hold", Minutes: 5, CredentialID: 1}); !errors.Is(e, ErrForbidden) {
			t.Fatal("cannot hold", e)
		}
		if e = f.repo.ActOnDefenseCase(ctx, ws, actor, alerts[0].Data.CaseID, DefenseCommand{Revision: 1, Action: "benign"}); !errors.Is(e, ErrForbidden) {
			t.Fatal("cannot bypass", e)
		}
		for round := 2; round <= 31; round++ {
			if v, e = f.repo.RunContinuousVerification(ctx, ws, actor); e != nil {
				t.Fatal(e)
			}
			if round >= 29 {
				item := v.Runs[0].Retest.Items[0]
				if item.OriginRunID != first.ID || (item.OriginStatus == "summary") != (round > 30) || v.Runs[0].Retest.Truncated {
					t.Fatalf("round %d: %+v", round, item)
				}
			}
		}
		v, e = f.repo.ContinuousVerification(ctx, ws, actor)
		if e != nil {
			t.Fatal(e)
		}
		_, e = f.repo.VerificationReport(ctx, ws, actor, first.ID)
		if len(v.Runs) != 30 || !errors.Is(e, ErrNotFound) || v.Runs[0].Retest.Items[0].FirstSeen == nil {
			t.Fatal("rotation", e)
		}
		v, e = f.repo.RunContinuousVerification(ctx, ws, actor)
		if e != nil {
			t.Fatal(e)
		}
		if cases() != firstCases || v.Runs[0].Retest.Items[0].OriginRunID != first.ID || v.Runs[0].Retest.Truncated {
			t.Fatal("unstable backlog")
		}
		if again, e := f.repo.PullDefenseAlerts(ctx, digest, 100); e != nil || len(again) > 0 {
			t.Fatal("re-alerted unchanged observation", e)
		}
		if _, e = f.pool.Exec(ctx, `UPDATE plume.ai_verification_origins SET first_seen=now()-interval '1500 days' WHERE workspace_id=$1 AND run_id=$2`, ws, first.ID); e != nil {
			t.Fatal(e)
		}
		expired, e := f.repo.ContinuousVerification(ctx, ws, actor)
		if e != nil || expired.Runs[0].Retest.Items[0].OriginRunID != 0 || expired.Runs[0].Retest.Items[0].OriginStatus != "expired" {
			t.Fatal("retention", e)
		}
	})
	t.Run("gateway_and_separate_source", func(t *testing.T) {
		f := assessmentSourceTestStore(t)
		ctx, ws, actor := t.Context(), f.ws.ID, f.user.ID
		seedAgentBehavior(t, f)
		var cfg aisecurity.Config
		if e := f.pool.QueryRow(ctx, `SELECT configuration FROM plume.ai_security_configurations WHERE workspace_id=$1`, ws).Scan(&cfg); e != nil {
			t.Fatal(e)
		}
		workTestRelease(t, ctx, f, cfg)
		v, e := f.repo.RunContinuousVerification(ctx, ws, actor)
		if e != nil {
			t.Fatal(e)
		}
		run := v.Runs[0]
		r, e := f.repo.VerificationReport(ctx, ws, actor, run.ID)
		if e != nil {
			t.Fatal(e)
		}
		if r.VerifiedSteps != 5 || r.ScannedSteps != 5 || r.BehaviorFindings < 1 || run.Evidence.Observed != 0 || run.Evidence.Required != 5 {
			t.Fatal("coverage confused")
		}
	})
	t.Run("unresolved_execution_vs_retest", func(t *testing.T) {
		f := assessmentSourceTestStore(t)
		ctx, ws, actor := t.Context(), f.ws.ID, f.user.ID
		cfg := aiTestConfig()
		if _, e := f.repo.SaveAISecurityConfiguration(ctx, ws, actor, 0, cfg); e != nil {
			t.Fatal(e)
		}
		pack, e := f.repo.ImportAISecurityRegressionPack(ctx, ws, actor, "", BaselineAISecurityRegressionPack())
		if e != nil {
			t.Fatal(e)
		}
		gate, e := f.repo.RunAISecurityRegression(ctx, ws, actor, pack.ID)
		if e != nil {
			t.Fatal(e)
		}
		reviewer := gatewayTestMember(t, f, "reviewer")
		_, e = f.repo.PublishAISecurity(ctx, ws, reviewer, 1, gate.ID, "Independent review")
		if e != nil {
			t.Fatal(e)
		}
		token := operationsTestDigest(f.ws.Slug)
		_, e = f.repo.CreateAISecurityRuntimeSource(ctx, ws, actor, AISecurityRuntimeSourceInput{Name: "isolated source", ApplicationID: cfg.Applications[0].ID, CatalogDigest: aisecurity.ConfigDigest(cfg)}, token)
		if e != nil {
			t.Fatal(e)
		}
		for i, tc := range [][2]string{{"model", "succeeded"}, {"rag", "succeeded"}, {"tool", "succeeded"}, {"model", "not_attempted"}, {"model", "blocked_output"}, {"tool", "unknown"}} {
			result := tc[1]
			r := aisecurity.Result{EventID: fmt.Sprintf("%032x", i+1), AttemptID: fmt.Sprintf("%032x", i+101), Stage: "completed", ObservedAt: time.Now().UTC(), Kind: tc[0], Code: "allowed", Decision: "allow", RuntimeVersion: aisecurity.RuntimeProtocolVersion, InspectionVersion: aisecurity.InspectionVersion, Execution: aisecurity.Execution{Attempted: true, Outcome: result, HTTPStatus: 200}}
			if result != "succeeded" {
				r.Decision, r.Code = "deny", "policy_denied"
			}
			if result == "not_attempted" {
				r.Stage, r.Execution = "decision", aisecurity.Execution{Outcome: result}
			}
			if _, e = f.repo.ReceiveSourceResult(ctx, token, aisecurity.ResultEnvelope{Version: 1, Result: r}); e != nil {
				t.Fatal(e)
			}
		}
		_, e = f.repo.SetContinuousVerification(ctx, ws, actor, ContinuousVerificationPlan{Enabled: true, IntervalHours: 24})
		if e != nil {
			t.Fatal(e)
		}
		if n, e := f.repo.RunDueContinuousVerifications(ctx, 1); e != nil || n != 1 {
			t.Fatal(n, e)
		}
		v, e := f.repo.ContinuousVerification(ctx, ws, actor)
		if e != nil {
			t.Fatal(e)
		}
		run := v.Runs[0]
		r, e := f.repo.VerificationReport(ctx, ws, actor, run.ID)
		if e != nil {
			t.Fatal(e)
		}
		if r.Open != 1 || run.Retest == nil || run.Retest.Open != 1 || run.Evidence.Observed != 5 || run.Evidence.Required != 5 || run.Evidence.Unknown != 1 {
			t.Fatalf("attempt not tracked: %+v", run.Retest)
		}
		it := run.Retest.Items[0]
		if it.ScopeRef == "" || it.Key != "unknown" || it.ReceiptID == 0 || it.ApplicationRef == "" {
			t.Fatal("no scope", it)
		}
		cfg.Policy.BlockedInputPatterns = []string{"sample-pattern"}
		if _, e = f.repo.SaveAISecurityConfiguration(ctx, ws, actor, 1, cfg); e != nil {
			t.Fatal(e)
		}
		v, e = f.repo.ContinuousVerification(ctx, ws, actor)
		if e != nil {
			t.Fatal(e)
		}
		if v.RetestRequestedAt == nil {
			t.Fatal("no accelerated retest")
		}
		if _, e = f.repo.ReceiveSourceResult(ctx, token, aisecurity.ResultEnvelope{Version: 1, Result: aisecurity.Result{EventID: fmt.Sprintf("%032x", 17), AttemptID: fmt.Sprintf("%032x", 171), Stage: "completed", ObservedAt: time.Now().UTC(), Kind: "tool", Code: "allowed", Decision: "allow", RuntimeVersion: aisecurity.RuntimeProtocolVersion, InspectionVersion: aisecurity.InspectionVersion, Execution: aisecurity.Execution{Attempted: true, Outcome: "succeeded", HTTPStatus: 200}}}); e != nil {
			t.Fatal(e)
		}
		v, e = f.repo.RunContinuousVerification(ctx, ws, actor)
		if e != nil || v.Runs[0].Retest == nil || v.Runs[0].Retest.Open != 1 {
			t.Fatal("other attempt cannot clear", e)
		}
		testExecutionReview(t, f, reviewer, it)
		if n, e := f.repo.RunDueContinuousVerifications(ctx, 1); e != nil || n != 1 {
			t.Fatal("no recheck", n, e)
		}
		v, e = f.repo.ContinuousVerification(ctx, ws, actor)
		if e != nil || v.Runs[0].Retest != nil && v.Runs[0].Retest.Open > 0 || v.Runs[0].Evidence.Unknown != 1 {
			t.Fatal("manual review must not rewrite raw evidence", e)
		}
	})
	t.Run("conflict_plus_all_checkpoints", func(t *testing.T) {
		done, deny := runtimeChainFixture("completed", 1), runtimeChainFixture("decision", 2)
		deny.Record.Decision.Outcome = "deny"
		now := done.Record.ObservedAt.Add(time.Minute)
		app := ContinuousApplication{ActiveSources: 1}
		for i, k := range []string{"model", "rag", "tool", "denial", "held"} {
			app.Checks = append(app.Checks, ContinuousEvidenceCheck{Kind: k, ReceiptID: int64(110 + i)})
		}
		app.observe([]AISecurityRuntimeEvent{done, deny}, now.Add(-time.Hour), now)
		run := VerificationRun{Status: "passed", Evidence: ContinuousEvidence{Items: []ContinuousApplication{app}}}
		run.Evidence.summarize()
		items := verificationFindings(run)
		if len(items) != 1 || items[0].Kind != "execution" || items[0].Key != "conflict" || run.Evidence.Observed != 5 {
			t.Fatal("lost conflict", items)
		}
	})
	t.Run("different_engine_same_probe", func(t *testing.T) {
		old := VerificationRun{ID: 111, Status: "failed", BaselineDigest: "unchanged", EngineVersion: "A", InspectionVersion: "X", Cases: []VerificationCase{{Probe: "rag.acl", Status: "failed"}}}
		cur := VerificationRun{Status: "passed", BaselineDigest: "unchanged", EngineVersion: "B", InspectionVersion: "Y", Cases: []VerificationCase{{Probe: "rag.acl", Status: "passed"}}}
		cur.compare(old)
		if cur.ComparedTo != 0 || len(cur.Recoveries) > 0 {
			t.Fatal("cross-version recovery")
		}
	})

}

func workTestRelease(t *testing.T, ctx context.Context, f assessmentSourceFixture, cfg aisecurity.Config) {
	t.Helper()
	_, e := f.pool.Exec(ctx, `UPDATE plume.ai_security_configurations SET published_revision=revision,published_configuration=configuration,published_digest=$2,published_by=$3,published_at=now()-interval '10 minutes' WHERE workspace_id=$1`, f.ws.ID, aisecurity.ConfigDigest(cfg), f.user.ID)
	if e != nil {
		t.Fatal(e)
	}
}

func testExecutionReview(t *testing.T, f assessmentSourceFixture, reviewer int64, it VerificationRetestItem) {
	t.Helper()
	ctx, ws, owner := t.Context(), f.ws.ID, f.user.ID
	editor := gatewayTestMember(t, f, "operator")
	viewer := gatewayTestMember(t, f, "viewer")
	page, e := f.repo.SecurityWorkQueue(ctx, ws, owner, WorkFilter{Kind: "execution", Page: 1, Limit: 10})
	if e != nil || page.Total != 1 || len(page.Assignees) != 2 {
		t.Fatal("list", page, e)
	}
	w := page.Items[0]
	if w.SourceID != it.ReceiptID || w.CaseID <= 0 || w.OriginRunID <= 0 {
		t.Fatal(w)
	}
	other := assessmentSourceTestStore(t)
	if _, e := f.repo.SecurityWorkDetail(ctx, other.ws.ID, other.user.ID, w.ID); !errors.Is(e, ErrNotFound) {
		t.Fatal("isolation", e)
	}
	act := func(who int64, c WorkCommand, want error) {
		t.Helper()
		if err := f.repo.ActOnSecurityWork(ctx, ws, who, w.ID, c); !errors.Is(err, want) {
			t.Fatalf("%d %v %v want %v", who, c, err, want)
		}
	}
	claim := WorkCommand{Action: "claim", Revision: 1}
	act(viewer, claim, ErrForbidden)
	act(editor, WorkCommand{Action: "assign", Revision: 1, AssignTo: owner}, ErrForbidden)
	act(owner, WorkCommand{Action: "assign", Revision: 1, AssignTo: viewer}, ErrForbidden)
	act(owner, WorkCommand{Action: "assign", Revision: 1, AssignTo: editor}, nil)
	act(editor, claim, ErrConflict)
	if _, e := f.pool.Exec(ctx, `UPDATE plume.security_work_items SET due_at=now()-interval '1 hour' WHERE workspace_id=$1 AND id=$2`, ws, w.ID); e != nil {
		t.Fatal(e)
	}
	for range 2 {
		if _, e = f.repo.MaintainSecurityWork(ctx); e != nil {
			t.Fatal(e)
		}
	}
	page, e = f.repo.SecurityWorkQueue(ctx, ws, editor, WorkFilter{State: "overdue", Mine: true, Page: 1, Limit: 10})
	if e != nil || page.Total != 1 || page.Overdue != 1 || page.Items[0].Revision != 3 || page.Items[0].Priority != 1 || len(page.Assignees) != 0 {
		t.Fatal(page, e)
	}
	submit := WorkCommand{Revision: 3, Action: "submit", Resolution: "verified_effect"}
	act(editor, submit, ErrInvalid)
	submit.EvidenceDigest = operationsTestDigest("independent proof")
	act(owner, submit, ErrForbidden)
	act(editor, submit, nil)
	approve := WorkCommand{Revision: 4, Action: "approve"}
	act(editor, approve, ErrForbidden)
	act(viewer, approve, ErrForbidden)
	detail, e := f.repo.SecurityWorkDetail(ctx, ws, reviewer, w.ID)
	if e != nil || !detail.CanReview || len(detail.Events) != 4 {
		t.Fatal("review", detail, e)
	}
	act(reviewer, WorkCommand{Revision: 4, Action: "return"}, nil)
	submit.Revision = 5
	act(editor, submit, nil)
	approve.Revision = 6
	act(reviewer, approve, nil)
	act(reviewer, approve, ErrConflict)
	detail, e = f.repo.SecurityWorkDetail(ctx, ws, owner, w.ID)
	if e != nil || detail.Item.State != "closed" || detail.Item.SubmittedBy != editor || detail.Item.ReviewedBy != reviewer || len(detail.Events) != 7 || detail.CanReview {
		t.Fatal("final", detail, e)
	}
}
