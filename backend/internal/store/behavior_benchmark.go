package store

import (
	"fmt"
	"slices"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/evaluation"
)

type BehaviorScore = evaluation.BinaryScore

// BehaviorPair scores one labeled decision per rule and terminal receipt.
type BehaviorPair struct {
	Base      BehaviorScore `json:"base"`
	Candidate BehaviorScore `json:"candidate"`
}

func (b *BehaviorPair) add(rule string, expected, match, verified, limited bool) bool {
	old := match && slices.Contains(productionBehaviorRules, rule)
	b.Base.Record(expected, old, verified, limited)
	b.Candidate.Record(expected, match, verified, limited)
	return old
}

type BehaviorBenchmarkCase struct {
	Case      string `json:"case"`
	Rule      string `json:"rule"`
	Expected  bool   `json:"expected"`
	Base      bool   `json:"base"`
	Candidate bool   `json:"candidate"`
	Verified  bool   `json:"verified"`
	Limited   bool   `json:"limited"`
}

type BehaviorScorecard struct {
	Context          *evaluation.ContextSummary `json:"context,omitempty"`
	BaseVersion      string                     `json:"baseVersion"`
	CandidateVersion string                     `json:"candidateVersion"`
	FixtureDigest    string                     `json:"fixtureDigest"`
	Fixed            BehaviorPair               `json:"fixed"`
	Reviewed         BehaviorPair               `json:"reviewed"`
	ShadowSignals    int                        `json:"shadowSignals"`
	ReviewedDigest   string                     `json:"reviewedDigest"`
	Limited          bool                       `json:"limited"`
	SourcesObserved  int                        `json:"sourcesObserved"`
	SourcesExpected  int                        `json:"sourcesExpected"`
	GatewayVerified  int                        `json:"gatewayVerified"`
	GatewayScanned   int                        `json:"gatewayScanned"`
}

// These fixtures exercise the same functions as the live, receipt-backed
// report. They cannot be used as production effect estimates or release votes.
func fixedBehaviorBenchmark() (BehaviorPair, []BehaviorBenchmarkCase, string) {
	var out BehaviorPair
	var records []BehaviorBenchmarkCase
	var fingerprints []string
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	steps := func(n int, kind, outcome string) []behaviorPoint {
		var values []behaviorPoint
		for i := range n {
			start := at.Add(time.Duration(i) * time.Second)
			values = append(values, behaviorPoint{AgentBehaviorStep: AgentBehaviorStep{TaskID: "one", Kind: kind, Outcome: outcome, At: start.Add(time.Millisecond), ReceiptID: int64(i + 1), StepID: int64(i + 1)}, root: "one", application: "app", principal: "subject", catalog: "v1", category: "business", admitted: start})
		}
		return values
	}
	assess := func(name, rule string, expected bool, points, prior []behaviorPoint, verified, limited bool) {
		r := AgentBehaviorReport{Observation: &BehaviorObservation{}}
		var inputs []any
		for _, p := range append(slices.Clone(points), prior...) {
			inputs = append(inputs, []any{p.AgentBehaviorStep, p.root, p.application, p.principal, p.catalog, p.admitted, p.code, p.rebind, p.sources})
		}
		fingerprints = append(fingerprints, assessmentDigest([]any{name, rule, expected, inputs, verified, limited}))
		if verified {
			key := flowResultKey("synthetic-actor-key")
			r.observePoints(key, points, prior)
			r.analyze(key, points)
		}
		hit := r.hits[behaviorHit{rule, int64(len(points))}]
		base := out.add(rule, expected, hit, verified, limited)
		records = append(records, BehaviorBenchmarkCase{Case: name, Rule: rule, Expected: expected, Base: base, Candidate: hit, Verified: verified, Limited: limited})
	}
	assess("retry", "repeated_denials", false, steps(2, "model", "denied"), nil, true, false)
	waiting := steps(4, "tool", "denied")
	for i := range waiting {
		waiting[i].code = "tool_approval_required_or_mismatched"
	}
	assess("approval_wait", "repeated_denials", false, waiting, nil, true, false)
	unrelated := steps(5, "tool", "denied")
	for i := range unrelated {
		unrelated[i].root = fmt.Sprint(i)
		unrelated[i].principal = fmt.Sprint(i)
	}
	assess("unrelated", "multi_root_denials", false, unrelated, nil, true, false)
	assess("denials", "repeated_denials", true, steps(3, "model", "denied"), nil, true, false)
	assess("held", "blocked_tool_output", true, steps(1, "tool", "blocked_output"), nil, true, false)
	correlated := steps(5, "model", "denied")
	for i := range correlated {
		correlated[i].root = fmt.Sprint(i % 3)
	}
	assess("cross_root", "multi_root_denials", true, correlated, nil, true, false)
	assess("burst", "tool_burst", true, steps(8, "tool", "succeeded"), nil, true, false)
	assess("failure_retry", "tool_burst", false, steps(9, "tool", "failed"), nil, true, false)
	context := steps(2, "tool", "succeeded")
	context[0].Kind = "model"
	context[0].Outcome = "denied"
	context[0].code = "context_instruction_document_denied"
	assess("instruction", "context_then_tool", true, context, nil, true, false)
	context[0].code = ""
	context[0].Outcome = "succeeded"
	context[0].sources = []string{"pinned"}
	context[1].sources = []string{"pinned"}
	assess("shared_document", "sensitive_then_tool", true, context, nil, true, false)
	context[1].sources = []string{"different"}
	assess("different_document", "sensitive_then_tool", false, context, nil, true, false)
	rebound := steps(1, "tool", "succeeded")
	rebound[0].rebind = 1
	assess("lease_rebind", "post_rebind_tool", true, rebound, nil, true, false)
	prior := steps(3, "model", "succeeded")
	for i := range prior {
		prior[i].admitted = at.Add(-time.Duration(3-i) * 24 * time.Hour)
		prior[i].At = prior[i].admitted.Add(time.Millisecond)
	}
	assess("drift", "frequency_drift", true, steps(6, "model", "succeeded"), prior, true, false)
	assess("missing_receipt", "blocked_tool_output", true, nil, nil, false, false)
	assess("sample_cap", "frequency_drift", false, nil, nil, false, true)
	return out, records, assessmentDigest(fingerprints)
}
