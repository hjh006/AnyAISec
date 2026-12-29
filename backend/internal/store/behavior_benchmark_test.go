package store

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestBehaviorBenchmarkDeterministicAndBounded(t *testing.T) {
	score, items, digest := fixedBehaviorBenchmark()
	again, cases, repeat := fixedBehaviorBenchmark()
	if digest != repeat || !reflect.DeepEqual(items, cases) || !reflect.DeepEqual(score, again) || len(items) != 15 || score.Base.FN != 5 || score.Candidate.FN != 0 || score.Candidate.FP != 0 || score.Candidate.Limited != 1 || score.Candidate.Unverified != 2 || score.Base.Scored != 13 || score.Candidate.Scored != 13 {
		t.Fatalf("score mismatch: %+v %+v", score, items)
	}
	for _, c := range items {
		if c.Verified && !c.Limited && c.Candidate != c.Expected {
			t.Fatal(c.Case)
		}
	}
	var s BehaviorScore
	s.Record(false, false, true, false)
	if s.Recall != nil || s.Precision != nil || s.TN != 1 {
		t.Fatal("zero denominator became a percentage")
	}
}
func TestBehaviorCrossWindowAndPrivilegeBoundaries(t *testing.T) {
	base := time.Now().UTC()
	makeStep := func(i int) behaviorPoint {
		return behaviorPoint{AgentBehaviorStep: AgentBehaviorStep{StepID: int64(i), ReceiptID: int64(i), At: base, TaskID: "task", Kind: "tool", Outcome: "succeeded"}, admitted: base.Add(time.Duration(i) * time.Second), root: "one", application: "app", catalog: "v1", principal: "agent"}
	}
	prior := []behaviorPoint{}
	for i := 1; i <= 3; i++ {
		p := makeStep(i)
		p.admitted = base.Add(-time.Duration(i) * 24 * time.Hour)
		prior = append(prior, p)
	}
	now := []behaviorPoint{}
	for i := range 8 {
		now = append(now, makeStep(i))
	}
	evaluate := func(limited bool) AgentBehaviorReport {
		t.Helper()
		r := AgentBehaviorReport{Observation: &BehaviorObservation{BaselineIncomplete: limited}}
		r.observePoints(flowResultKey("testing"), now, prior)
		if len(r.Findings) != 0 {
			t.Fatal("shadow rule leaked into production findings")
		}
		return r
	}
	if r := evaluate(false); r.Observation.Count != 2 || !r.hits[behaviorHit{"frequency_drift", 7}] || !r.hits[behaviorHit{"tool_burst", 7}] {
		t.Fatal("no burst or drift")
	}
	if r := evaluate(true); r.Observation.Count != 1 || r.hits[behaviorHit{"frequency_drift", 7}] {
		t.Fatal("partial history presented as a baseline")
	}
	for i := range now {
		if i > 3 {
			now[i].catalog = "v2"
		}
	}
	if r := evaluate(false); r.Observation.Count != 0 {
		t.Fatal("joined distinct catalog versions")
	}
}
func TestBehaviorPeerLabelsAndTenantEvidence(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	_, _ = seedAgentBehavior(t, f)
	ws, actor := f.ws.ID, f.user.ID
	reviewer := gatewayTestMember(t, f, "reviewer")
	load := func() AgentBehaviorReport {
		r, e := f.repo.AgentBehavior(ctx, ws, actor, 24)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	report := load()
	var id int64
	for _, c := range report.Evaluation.Candidates {
		if c.Outcome == "blocked_output" {
			id = c.ReceiptID
		}
	}
	if id == 0 || report.Evaluation.Scorecard.Reviewed.Base.Scored != 0 {
		t.Fatal("no candidate")
	}
	expected := false
	input := BehaviorLabelInput{Rule: "blocked_tool_output", ReceiptID: id, Expected: &expected}
	other := assessmentSourceTestStore(t)
	if _, e := other.repo.LabelBehavior(ctx, other.ws.ID, other.user.ID, input); !errors.Is(e, ErrNotFound) {
		t.Fatal("cross tenant", e)
	}
	label, e := f.repo.LabelBehavior(ctx, ws, actor, input)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.repo.ReviewBehaviorLabel(ctx, ws, actor, label.ID, true); !errors.Is(e, ErrForbidden) {
		t.Fatal("self review", e)
	}
	if load().Evaluation.Scorecard.Reviewed.Base.FP != 0 {
		t.Fatal("unreviewed label entered quality metrics")
	}
	if _, e = f.repo.ReviewBehaviorLabel(ctx, ws, reviewer, label.ID, true); e != nil {
		t.Fatal(e)
	}
	if r := load(); r.Evaluation.Scorecard.Reviewed.Base.FP != 1 || r.Evaluation.Scorecard.Reviewed.Candidate.FP != 1 || r.FindingCount != 3 {
		t.Fatal("reviewed FP missing or muted signal")
	}
	expected = true
	label, e = f.repo.LabelBehavior(ctx, ws, actor, input)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.repo.ReviewBehaviorLabel(ctx, ws, reviewer, label.ID, true); e != nil {
		t.Fatal(e)
	}
	if r := load(); r.Evaluation.Scorecard.Reviewed.Base.TP != 1 || r.Evaluation.Scorecard.Reviewed.Base.Scored != 1 {
		t.Fatal("correction counted twice")
	}
	if _, e = f.pool.Exec(ctx, `UPDATE plume.structured_results SET observed_at=now()-interval '400 days' WHERE id=$1`, id); e != nil {
		t.Fatal(e)
	}
	if r := load(); len(r.Evaluation.Labels) > 0 || r.Evaluation.Scorecard.Reviewed.Base.Scored != 0 {
		t.Fatal("label survived evidence expiration")
	}
}
