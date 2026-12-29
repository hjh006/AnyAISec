package store

import (
	"errors"
	"strings"
	"testing"
)

func TestVerificationPackPinnedIndependentAndRevocable(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx, ws, owner := t.Context(), f.ws.ID, f.user.ID
	reviewer := gatewayTestMember(t, f, "reviewer")
	cfg := aiTestConfig()
	if _, err := f.repo.SaveAISecurityConfiguration(ctx, ws, owner, 0, cfg); err != nil {
		t.Fatal(err)
	}
	p := BaselineAISecurityRegressionPack()
	p.PackID = "controlled pack"
	p.Cases = p.Cases[:1]
	// Deliberately expect an allow for the unknown application recipe.
	p.Cases[0].ExpectedOutcome = "allow"
	p.Digest = aiPackDigest(p)
	summary, e := f.repo.ImportAISecurityRegressionPack(ctx, ws, owner, "", p)
	if e != nil {
		t.Fatal(e)
	}
	options, e := f.repo.VerificationPacks(ctx, ws, reviewer, 0)
	if e != nil || len(options) != 1 || options[0].Approved || !options[0].CanReview || options[0].Digest != summary.Digest {
		t.Fatal(options, e)
	}
	pin := options[0].VerificationPin
	plan := ContinuousVerificationPlan{Enabled: true, IntervalHours: 24, Pack: &pin}
	if _, e = f.repo.SetContinuousVerification(ctx, ws, owner, plan); !errors.Is(e, ErrInvalid) {
		t.Fatal("not approved", e)
	}
	if e = f.repo.ReviewVerificationPack(ctx, ws, owner, pin, true); !errors.Is(e, ErrForbidden) {
		t.Fatal("self approval", e)
	}
	stale := pin
	stale.Digest = strings.Repeat("b", 64)
	if e = f.repo.ReviewVerificationPack(ctx, ws, reviewer, stale, true); !errors.Is(e, ErrConflict) {
		t.Fatal("forged digest", e)
	}
	if e = f.repo.ReviewVerificationPack(ctx, ws, reviewer, pin, true); e != nil {
		t.Fatal(e)
	}
	if e = f.repo.ReviewVerificationPack(ctx, ws, reviewer, pin, true); !errors.Is(e, ErrConflict) {
		t.Fatal("stale approval", e)
	}
	pin.Revision++
	v, e := f.repo.SetContinuousVerification(ctx, ws, owner, plan)
	if e != nil || v.Pack == nil || *v.Pack != pin {
		t.Fatal("pin", v, e)
	}
	// Importing the next version never changes an existing schedule.
	p.Version = "2.0.0"
	p.Cases[0].ExpectedOutcome = "configured"
	p.Digest = aiPackDigest(p)
	next, e := f.repo.ImportAISecurityRegressionPack(ctx, ws, owner, "1.0.0", p)
	if e != nil {
		t.Fatal(e)
	}
	verify := func(trigger string) VerificationRun {
		t.Helper()
		if trigger == "manual" {
			v, e = f.repo.RunContinuousVerification(ctx, ws, owner)
		} else {
			if n, err := f.repo.RunDueContinuousVerifications(ctx, 1); err != nil || n != 1 {
				t.Fatal(n, err)
			}
			v, e = f.repo.ContinuousVerification(ctx, ws, owner)
		}
		if e != nil || len(v.Runs) == 0 {
			t.Fatal("load", e)
		}
		r := v.Runs[0]
		if r.Trigger != trigger || r.Pack == nil || r.Pack.VerificationPin != pin || r.Pack.Failed != 1 || len(r.Cases) != 22 || r.Status != "passed" || r.Retest == nil || r.Retest.Open != 1 {
			t.Fatalf("expected independent scopes: trigger=%s status=%s pack=%+v retest=%+v", r.Trigger, r.Status, r.Pack, r.Retest)
		}
		report, err := f.repo.VerificationReport(ctx, ws, owner, r.ID)
		if err != nil || report.Pack == nil || *report.Pack != pin || report.Priority != "high" {
			t.Fatal("pack report", err, report.Priority)
		}
		return r
	}
	scheduled := verify("scheduled")
	manual := verify("manual")
	if manual.Pack.ComparedTo != scheduled.ID {
		t.Fatal("matching pack ignored")
	}
	if _, e = f.repo.SaveAISecurityConfiguration(ctx, ws, owner, 1, cfg); e != nil {
		t.Fatal(e)
	}
	verify("retest")
	var count int
	if e = f.pool.QueryRow(ctx, `SELECT count(*) FROM plume.ai_security_evaluations WHERE workspace_id=$1`, ws).Scan(&count); e != nil || count != 0 {
		t.Fatal("created publishable evaluation", count, e)
	}
	if e = f.repo.ReviewVerificationPack(ctx, ws, reviewer, pin, false); e != nil {
		t.Fatal(e)
	}
	v, e = f.repo.ContinuousVerification(ctx, ws, owner)
	if e != nil || v.Enabled || v.Pack != nil || v.Revision != 2 {
		t.Fatal("revoke must stop", e)
	}
	plan.Revision = 2
	if _, e = f.repo.SetContinuousVerification(ctx, ws, owner, plan); !errors.Is(e, ErrConflict) {
		t.Fatal("pinned revoked version", e)
	}
	pin = VerificationPin{ID: next.ID, Digest: next.Digest}
	if e = f.repo.ReviewVerificationPack(ctx, ws, reviewer, pin, true); e != nil {
		t.Fatal(e)
	}
	pin.Revision++
	if _, e = f.repo.SetContinuousVerification(ctx, ws, owner, plan); e != nil {
		t.Fatal(e)
	}
	v, e = f.repo.RunContinuousVerification(ctx, ws, owner)
	if e != nil || v.Runs[0].Pack.ComparedTo != 0 || v.Runs[0].Retest.Recovered != 0 || v.Runs[0].Pack.Failed > 0 || len(v.Runs[0].ComparisonGaps) != 1 {
		t.Fatal("invalid recovery across versions", e)
	}
}
