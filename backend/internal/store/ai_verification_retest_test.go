package store

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestVerificationRetestPlanSaveAndPublication(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx, ws, owner := t.Context(), f.ws.ID, f.user.ID
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	state := func() ContinuousVerificationState {
		t.Helper()
		got, err := f.repo.ContinuousVerification(ctx, ws, owner)
		must(err)
		return got
	}
	drain := func(trigger string) VerificationRun {
		t.Helper()
		n, err := f.repo.RunDueContinuousVerifications(ctx, 2)
		must(err)
		v := state()
		if n != 1 || v.RetestRequestedAt != nil || len(v.Runs) == 0 || v.Runs[0].Trigger != trigger || v.Runs[0].Retest == nil || !v.Runs[0].HasReport {
			t.Fatalf("expected one completed %s, got %d, queue=%v", trigger, n, v.RetestRequestedAt)
		}
		r, err := f.repo.VerificationReport(ctx, ws, owner, v.Runs[0].ID)
		must(err)
		if r.Trigger != trigger || r.Open != v.Runs[0].Retest.Open || r.Recovered != v.Runs[0].Retest.Recovered {
			t.Fatal("automatic report diverged from retest")
		}
		return v.Runs[0]
	}
	cfg := aiTestConfig()
	cfg.Policy.BlockedInputPatterns = []string{"configuration gate synthetic"}
	save := func(rev int64) {
		t.Helper()
		_, err := f.repo.SaveAISecurityConfiguration(ctx, ws, owner, rev, cfg)
		must(err)
	}
	save(0)
	_, err := f.repo.SetContinuousVerification(ctx, ws, owner, ContinuousVerificationPlan{Enabled: true, IntervalHours: 24})
	must(err)
	fail := drain("scheduled")
	next := state().NextRunAt
	if fail.Status != "failed" || fail.Retest.Open < 1 || fail.Retest.Recovered != 0 {
		t.Fatalf("failures not tracked: %+v", fail.Retest)
	}
	for _, issue := range fail.Retest.Items {
		if issue.Kind != "probe" || issue.Status != "pending" || issue.OriginRunID != 0 {
			t.Fatalf("unexpected initial issue or duplicate coverage: %+v", issue)
		}
	}
	save(1)
	requested := state().RetestRequestedAt
	if requested == nil {
		t.Fatal("save failed to queue verification")
	}
	save(2)
	if queued := state().RetestRequestedAt; queued == nil || !requested.Equal(*queued) {
		t.Fatal("successive writes did not coalesce")
	}
	if again := drain("retest"); again.Retest.Open != fail.Retest.Open || again.Retest.Items[0].Status != "failed" {
		t.Fatalf("repeat failure was lost: %+v", again.Retest)
	}
	cfg.Applications[0].Enabled = false
	save(3)
	disabled := drain("retest")
	if disabled.Status != "passed" || disabled.Retest.Recovered != 0 || disabled.Retest.Items[0].Status != "not_applicable" {
		t.Fatalf("disabling the scope closed findings: %+v", disabled.Retest)
	}
	cfg = aiTestConfig()
	save(4)
	draft := drain("retest")
	if draft.Status != "passed" || draft.Retest.Recovered != 0 || draft.Retest.Items[0].Status != "unverified" {
		t.Fatalf("draft-only change closed findings: %+v", draft.Retest)
	}
	pack, err := f.repo.ImportAISecurityRegressionPack(ctx, ws, owner, "", BaselineAISecurityRegressionPack())
	must(err)
	gate, err := f.repo.RunAISecurityRegression(ctx, ws, owner, pack.ID)
	must(err)
	published, err := f.repo.PublishAISecurity(ctx, ws, gatewayTestMember(t, f, "reviewer"), 5, gate.ID, "Independent review")
	must(err)
	retest := drain("retest")
	if retest.Retest.Recovered != fail.Retest.Open || retest.Retest.Open != 5 || !state().NextRunAt.Equal(*next) {
		t.Fatalf("publication did not separate policy and receipt checks: %+v", retest.Retest)
	}
	for _, issue := range retest.Retest.Items {
		if issue.Kind == "probe" && (issue.OriginRunID != fail.ID || issue.Status != "recovered") {
			t.Fatalf("lost origin: %+v", issue)
		}
	}
	token := operationsTestDigest(f.ws.Slug)
	_, err = f.repo.CreateAISecurityRuntimeSource(ctx, ws, owner, AISecurityRuntimeSourceInput{
		ApplicationID: cfg.Applications[0].ID, Name: "Runtime", CatalogDigest: published.PublishedDigest,
	}, token)
	must(err)
	receive := func(id int, at time.Time) VerificationRetestItem {
		t.Helper()
		receipt, err := f.repo.ReceiveSourceResult(ctx, token, aisecurity.ResultEnvelope{Version: 1, Result: aisecurity.Result{
			EventID: fmt.Sprintf("%032x", id), AttemptID: fmt.Sprintf("%032x", id+100),
			Stage: "completed", ObservedAt: at, Kind: "model", Code: "allowed", Decision: "allow",
			RuntimeVersion: aisecurity.RuntimeProtocolVersion, InspectionVersion: aisecurity.InspectionVersion,
			Execution: aisecurity.Execution{Attempted: true, Outcome: "succeeded", HTTPStatus: 200},
		}})
		must(err)
		v, err := f.repo.RunContinuousVerification(ctx, ws, owner)
		must(err)
		run := v.Runs[0]
		if run.Evidence.Observed != 1 || run.Retest == nil {
			t.Fatalf("missing admissible runtime report: %+v", run.Evidence)
		}
		for _, issue := range run.Retest.Items {
			if issue.Kind == "runtime" && issue.Key == "model" {
				if issue.OriginRunID != retest.ID || issue.ReceiptID != 0 && issue.ReceiptID != receipt.ID {
					t.Fatalf("receipt referenced wrong retest: %+v", issue)
				}
				return issue
			}
		}
		t.Fatal("missing model retest")
		return VerificationRetestItem{}
	}
	if stale := receive(1, *published.PublishedAt); stale.Status != "unverified" || stale.ReceiptID != 0 {
		t.Fatalf("late delivery of old report closed finding: %+v", stale)
	}
	var observed time.Time
	must(f.pool.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&observed))
	if fresh := receive(2, observed); fresh.Status != "recovered" || fresh.ReceiptID == 0 {
		t.Fatalf("fresh receipt missed: %+v", fresh)
	}
	save(5)
	if state().RetestRequestedAt == nil {
		t.Fatal("remaining receipt gaps should be tracked")
	}
	v, err := f.repo.SetContinuousVerification(ctx, ws, owner, ContinuousVerificationPlan{Revision: 1, Enabled: false, IntervalHours: 24})
	must(err)
	save(6)
	if v.RetestRequestedAt != nil || state().RetestRequestedAt != nil {
		t.Fatal("disabled schedule left a retest queued")
	}
}

func TestVerificationRetestRejectsScopeAndDefinitionChanges(t *testing.T) {
	at := time.Now().UTC()
	cfg := AISecurityConfiguration{Revision: 2, Configuration: aiTestConfig()}
	run := verifyDraft(cfg, at)
	probe := VerificationRetestItem{Kind: "probe", Key: "model.scope"}
	origin := verificationOrigin{revision: 1, createdAt: at}
	if policyRetest(probe, origin, &run, cfg, true) != "unverified" {
		t.Fatal("changed test definitions compared")
	}
	origin.comparable = true
	if policyRetest(VerificationRetestItem{Kind: "coverage", Key: "destination_privacy_evidence_required"}, origin, &run, cfg, true) != "not_applicable" {
		t.Fatal("disabling destination privacy policy counted as remediation")
	}
	target := VerificationRetestItem{Kind: "runtime", Key: "model", ApplicationRef: "a"}
	times := map[int64]time.Time{7: at.Add(time.Second)}
	ev := ContinuousEvidence{Items: []ContinuousApplication{{ApplicationRef: "b", ActiveSources: 1, Checks: []ContinuousEvidenceCheck{{Kind: "model", ReceiptID: 7}}}}}
	if status, _ := runtimeRetest(target, origin, ev, times, true); status != "not_applicable" {
		t.Fatal("other app's receipt credited")
	}
	ev.Items[0].ApplicationRef = "a"
	ev.Items[0].Conflicts = 1
	if status, _ := runtimeRetest(target, origin, ev, times, true); status != "unverified" {
		t.Fatal("conflicting receipt credited")
	}
	ev.Items[0].Conflicts = 0
	ev.Truncated = true
	if status, _ := runtimeRetest(target, origin, ev, times, true); status != "unverified" {
		t.Fatal("truncated receipt sample credited")
	}
}

func TestVerificationRetestScopeIsBoundToWorkspaceAndInventory(t *testing.T) {
	cfg := aiTestConfig()
	key := flowResultKey("test-key-a")
	first := verificationScope(key, cfg)
	if !key.valid("ai-retest-scope", first) || first == verificationScope(flowResultKey("test-key-b"), cfg) {
		t.Fatal("scope not bound to workspace")
	}
	cfg.Policy.BlockedInputPatterns = []string{"changed"}
	cfg.Documents[0].AllowedPrincipalIDs = nil
	if first != verificationScope(key, cfg) {
		t.Fatal("scope changed for a policy or permission edit")
	}
	cfg.Applications[0].ID = "a-different-application"
	if first == verificationScope(key, cfg) {
		t.Fatal("same probe on replacement application can close the original issue")
	}
	cfg = aiTestConfig()
	cfg.Models[0].Enabled = false
	if first == verificationScope(key, cfg) {
		t.Fatal("deactivating the original model did not change scope")
	}
}

func TestVerificationRetestReportBound(t *testing.T) {
	f := assessmentSourceTestStore(t)
	run := verifyDraft(AISecurityConfiguration{Revision: 2, Configuration: aiTestConfig()}, time.Now().UTC())
	app := ContinuousApplication{ApplicationRef: strings.Repeat("x", 39), ActiveSources: 100, Unknown: 12800, Conflicts: 12800}
	for _, key := range []string{"model", "rag", "tool", "denial", "held"} {
		app.Checks = append(app.Checks, ContinuousEvidenceCheck{Kind: key, ReceiptID: math.MaxInt64})
	}
	run.Evidence.Items = slices.Repeat([]ContinuousApplication{app}, continuousDetailLimit)
	item := VerificationRetestItem{OriginRunID: math.MaxInt64, Kind: "runtime", ApplicationRef: app.ApplicationRef,
		Key: "denial", Status: "recovered", ReceiptID: math.MaxInt64}
	run.Retest = &VerificationRetest{Items: slices.Repeat([]VerificationRetestItem{item}, verificationRetestLimit)}
	var size int
	if err := f.pool.QueryRow(t.Context(), "SELECT octet_length($1::jsonb::text)", run).Scan(&size); err != nil || size > 131072 {
		t.Fatal("report exceeds history limit", size, err)
	}
}
