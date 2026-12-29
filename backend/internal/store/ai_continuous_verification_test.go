package store

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestContinuousVerificationBaselineAndChanges(t *testing.T) {
	at := time.Now().UTC()
	cfg := AISecurityConfiguration{Revision: 1, Configuration: aiTestConfig()}
	pass := verifyDraft(cfg, at)
	pass.ID = 1
	if pass.Status != "passed" || len(pass.Cases) != 22 {
		t.Fatalf("baseline: %+v", pass)
	}
	cfg.Configuration.Policy.BlockedInputPatterns = []string{"configuration gate synthetic"}
	cfg.Revision++
	fail := verifyDraft(cfg, at)
	fail.ID = 2
	fail.compare(pass)
	for _, c := range fail.Cases {
		if c.Status == "failed" && c.Code == "probe_not_applicable" {
			t.Fatal("required probe mislabeled as inapplicable")
		}
	}
	if fail.ComparedTo != 1 || fail.Status != "failed" || len(fail.Regressions) == 0 || len(fail.Recoveries) != 0 {
		t.Fatalf("regression: %+v", fail)
	}
	pass.compare(fail)
	if pass.ComparedTo != 2 || !slices.Equal(pass.Recoveries, fail.Regressions) || len(pass.Regressions) != 0 {
		t.Fatal("recovery does not match regression")
	}
	cfg.Configuration.Applications[0].Enabled = false
	disabled := verifyDraft(cfg, at)
	disabled.compare(fail)
	if disabled.Status != "passed" || len(disabled.Recoveries) != 0 || len(disabled.Regressions) != 0 {
		t.Fatal("out-of-scope transitions counted as changes")
	}
	changed := verifyDraft(cfg, at)
	changed.BaselineDigest = "another-baseline"
	changed.compare(fail)
	if changed.ComparedTo != 0 {
		t.Fatal("changed baseline compared")
	}
}

func TestContinuousVerificationHistoryScopeAndRetention(t *testing.T) {
	f, other := assessmentSourceTestStore(t), assessmentSourceTestStore(t)
	ctx := t.Context()
	ws, owner := f.ws.ID, f.user.ID
	run := func() ContinuousVerificationState {
		t.Helper()
		v, e := f.repo.RunContinuousVerification(ctx, ws, owner)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	initial, e := f.repo.ContinuousVerification(ctx, ws, owner)
	if e != nil || initial.Enabled || initial.IntervalHours != 24 || initial.Runs == nil || len(initial.Runs) != 0 {
		t.Fatalf("initial: %+v %v", initial, e)
	}
	if _, err := f.repo.RunContinuousVerification(ctx, ws, other.user.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("cross-tenant write", err)
	}
	if _, err := f.repo.ContinuousVerification(ctx, ws, other.user.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("cross-tenant read", err)
	}
	v := run()
	if len(v.Runs) != 1 || v.Runs[0].Status != "unconfigured" || v.Runs[0].Evidence.Status != "unpublished" || v.Runs[0].Cases == nil {
		t.Fatalf("empty: %+v", v)
	}
	cfg := aiTestConfig()
	if _, e = f.repo.SaveAISecurityConfiguration(ctx, ws, owner, 0, cfg); e != nil {
		t.Fatal(e)
	}
	v = run()
	if len(v.Runs) != 2 || v.CurrentRevision != 1 || v.CurrentPublishedRevision != 0 || v.Runs[0].Status != "passed" || v.Runs[0].ComparedTo != 0 {
		t.Fatal("first baseline", v)
	}
	first := v.Runs[0]
	cfg.Policy.BlockedInputPatterns = []string{"configuration gate synthetic"}
	if _, e = f.repo.SaveAISecurityConfiguration(ctx, ws, owner, 1, cfg); e != nil {
		t.Fatal(e)
	}
	v = run()
	failed := v.Runs[0]
	if failed.Status != "failed" || failed.ComparedTo != first.ID || len(failed.Regressions) == 0 || v.Runs[1].Status != "passed" {
		t.Fatal("history lost", v)
	}
	raw, _ := json.Marshal(v)
	for _, secret := range []string{"enterprise-app", "branch-user", "approved-document", "configuration gate synthetic", "approved-tool", "model-endpoint"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("catalog value escaped: %s", secret)
		}
	}
	var n int
	if e = f.pool.QueryRow(ctx, "SELECT count(*) FROM plume.ai_security_evaluations WHERE workspace_id=$1", ws).Scan(&n); e != nil || n != 0 {
		t.Fatal("verification produced publishable history", n, e)
	}
	if _, e = f.pool.Exec(ctx, `INSERT INTO plume.ai_verification_runs(workspace_id,report)
        SELECT workspace_id,report FROM plume.ai_verification_runs,generate_series(1,31) WHERE workspace_id=$1 AND id=$2`, ws, first.ID); e != nil {
		t.Fatal(e)
	}
	if v = run(); len(v.Runs) != 30 {
		t.Fatal("history length", len(v.Runs))
	}
	if e = f.pool.QueryRow(ctx, `SELECT count(*) FROM plume.ai_verification_runs WHERE workspace_id=$1`, ws).Scan(&n); e != nil || n != 30 {
		t.Fatal("pruning", n, e)
	}
	if _, e = f.pool.Exec(ctx, `UPDATE plume.ai_verification_runs SET created_at=now()-interval '400 days' WHERE workspace_id=$1`, ws); e != nil {
		t.Fatal(e)
	}
	if v, e = f.repo.ContinuousVerification(ctx, ws, owner); e != nil || len(v.Runs) != 0 {
		t.Fatal("expired view", e)
	}
	if n, e := f.repo.PruneExpiredVerifications(ctx); e != nil || n < 30 {
		t.Fatal("expired cleanup", n, e)
	}
}

func TestContinuousVerificationScheduleCASAndWorkers(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	ws, actor := f.ws.ID, f.user.ID
	plan := ContinuousVerificationPlan{Enabled: true, IntervalHours: 6}
	v, e := f.repo.SetContinuousVerification(ctx, ws, actor, plan)
	if e != nil || !v.Enabled || v.NextRunAt == nil || v.Revision != 1 {
		t.Fatal("set", v, e)
	}
	due := *v.NextRunAt
	if _, e = f.repo.SetContinuousVerification(ctx, ws, actor, plan); !errors.Is(e, ErrConflict) {
		t.Fatal("stale update", e)
	}
	plan.Revision = 1
	if v, e = f.repo.SetContinuousVerification(ctx, ws, actor, plan); e != nil || !v.NextRunAt.Equal(due) || v.Revision != 1 {
		t.Fatal("unchanged plan rearmed", v, e)
	}
	if v, e = f.repo.RunContinuousVerification(ctx, ws, actor); e != nil || !v.NextRunAt.Equal(due) || len(v.Runs) != 1 {
		t.Fatal("manual changed deadline", v, e)
	}
	if _, e = f.pool.Exec(ctx, `UPDATE plume.tenants SET paused=true WHERE id=$1`, ws); e != nil {
		t.Fatal(e)
	}
	if n, e := f.repo.RunDueContinuousVerifications(ctx, 1); e != nil || n != 0 {
		t.Fatal("paused", n, e)
	}
	if _, e = f.pool.Exec(ctx, `UPDATE plume.tenants SET paused=false WHERE id=$1`, ws); e != nil {
		t.Fatal(e)
	}
	errs := make(chan error, 2)
	for range 2 {
		go func() { _, e := f.repo.RunDueContinuousVerifications(ctx, 1); errs <- e }()
	}
	for range 2 {
		if e := <-errs; e != nil {
			t.Fatal(e)
		}
	}
	v, e = f.repo.ContinuousVerification(ctx, ws, actor)
	if e != nil || len(v.Runs) != 2 || v.Runs[0].Trigger != "scheduled" || v.Runs[1].Trigger != "manual" || v.NextRunAt.Sub(v.Runs[0].CreatedAt) != 6*time.Hour {
		t.Fatal("worker schedule", v, e)
	}
	plan.Enabled = false
	v, e = f.repo.SetContinuousVerification(ctx, ws, actor, plan)
	if e != nil || v.Enabled || v.NextRunAt != nil || v.Revision != 2 || len(v.Runs) != 2 {
		t.Fatal("pause", v, e)
	}
	if n, e := f.repo.RunDueContinuousVerifications(ctx, 1); e != nil || n != 0 {
		t.Fatal("disabled worker", n, e)
	}
	audit, e := f.repo.GatewayAudit(ctx, ws, actor, 0, 10)
	if e != nil || !audit.Valid || !slices.ContainsFunc(audit.Items, func(event GatewayAuditEvent) bool { return event.Action == "gateway.verification_plan_changed" }) {
		t.Fatal("plan audit missing", e)
	}
}

func TestContinuousVerificationWorkerRecovery(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	ws, actor := f.ws.ID, f.user.ID
	if _, e := f.repo.SaveAISecurityConfiguration(ctx, ws, actor, 0, aiTestConfig()); e != nil {
		t.Fatal(e)
	}
	execute := func(q string) {
		t.Helper()
		if _, e := f.pool.Exec(ctx, q, ws); e != nil {
			t.Fatal(e)
		}
	}
	// A failed catalog integrity check must not advance the schedule or
	// preserve a partial "passed" report from the draft evaluation.
	execute(`UPDATE plume.ai_security_configurations SET published_revision=1,
        published_at=now(),published_configuration=configuration,published_digest=repeat('0',64) WHERE workspace_id=$1`)
	plan, e := f.repo.SetContinuousVerification(ctx, ws, actor, ContinuousVerificationPlan{Enabled: true, IntervalHours: 1})
	if e != nil {
		t.Fatal(e)
	}
	if n, e := f.repo.RunDueContinuousVerifications(ctx, 2); n != 0 || !errors.Is(e, ErrConflict) {
		t.Fatal("expected integrity failure", n, e)
	}
	retry, e := f.repo.ContinuousVerification(ctx, ws, actor)
	if e != nil || len(retry.Runs) != 0 || retry.WorkerFailures != 1 || retry.WorkerRetryAt == nil || !retry.NextRunAt.Equal(*plan.NextRunAt) {
		t.Fatal("missing backoff", retry, e)
	}
	execute(`UPDATE plume.ai_security_configurations SET published_revision=0,published_at=NULL,published_configuration=NULL,published_digest='' WHERE workspace_id=$1`)
	if n, e := f.repo.RunDueContinuousVerifications(ctx, 1); e != nil || n != 0 {
		t.Fatal("early retry", n, e)
	}
	execute(`UPDATE plume.ai_verification_plans SET worker_retry_at=now()-interval '1 second' WHERE workspace_id=$1`)
	if n, e := f.repo.RunDueContinuousVerifications(ctx, 1); e != nil || n != 1 {
		t.Fatal("retry", n, e)
	}
	recovered, e := f.repo.ContinuousVerification(ctx, ws, actor)
	if e != nil || len(recovered.Runs) != 1 || recovered.WorkerFailures != 0 || recovered.WorkerRetryAt != nil || !recovered.NextRunAt.After(*plan.NextRunAt) {
		t.Fatal("incomplete recovery", recovered, e)
	}
}
