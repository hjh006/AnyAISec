package store

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/evaluation"
)

// Exercise actual JSONB size constraints, including PostgreSQL's added spaces,
// rather than equating wire length with persisted bytes. Populate the maximum
// source rows as well as the maximum number of visible application records.
func TestVerificationSnapshotStorageBounds(t *testing.T) {
	ctx := t.Context()
	f := assessmentSourceTestStore(t)
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	at := time.Now().UTC()
	ref := func(index int) string { return fmt.Sprintf("~%038d", index) }
	const large int64 = math.MaxInt64
	run := verifyDraft(AISecurityConfiguration{Revision: 5, Configuration: aiTestConfig()}, at)
	run.Trigger = "scheduled"
	run.Retest = &VerificationRetest{Open: verificationRetestLimit, Truncated: true}
	run.Evidence = ContinuousEvidence{Status: "insufficient", Truncated: true, Applications: 100, PublishedRevision: large, CatalogDigest: strings.Repeat("b", 64)}
	run.Pack = &VerificationPackResult{VerificationPin: VerificationPin{ID: large, Revision: large, Digest: strings.Repeat("d", 64)}, Version: strings.Repeat("z", 80)}
	g := AIRiskGraph{CatalogSource: "published", Revision: large, GeneratedAt: at, Truncated: true}
	behavior := AgentBehaviorReport{Truncated: true}
	for i := range 128 {
		run.Pack.Cases = append(run.Pack.Cases, VerificationPackCase{Key: fmt.Sprintf("%040x", i), Probe: "sensitive_document_relationship", Expected: "not_applicable", Actual: "not_applicable", Status: "not_applicable"})
	}
	for i := range verificationRetestLimit {
		run.Retest.Items = append(run.Retest.Items, VerificationRetestItem{Kind: "execution", Key: "execution_conflict", Status: "not_applicable", ApplicationRef: ref(i), ScopeRef: ref(i + 1), ReceiptID: large, FirstSeen: &at, OriginRunID: large})
	}
	kinds := []string{"model", "retrieval", "tool", "denial", "held"}
	for i := range continuousDetailLimit {
		app := ContinuousApplication{ApplicationRef: ref(i), ActiveSources: 2, LastValidAt: &at, Reason: "inspection_version_mismatch", Limited: true, Discarded: 1024, Conflicts: 128, Unknown: 128}
		for _, k := range kinds {
			app.Checks = append(app.Checks, ContinuousEvidenceCheck{Kind: k, ReceiptID: large})
		}
		for j := i; j < continuousSourceLimit; j += continuousDetailLimit {
			app.Sources = append(app.Sources, ContinuousSource{ID: large, Reason: "inspection_version_mismatch", Received: 128, Valid: kinds, LastValidAt: &at})
		}
		run.Evidence.Items = append(run.Evidence.Items, app)
		behavior.Coverage = append(behavior.Coverage, GatewayCoverage{ApplicationRef: app.ApplicationRef, CatalogDigest: run.Evidence.CatalogDigest, Scanned: 1000, Verified: 1000, LastValidAt: &at, TaskID: strings.Repeat("c", 32), Reason: app.Reason})
	}
	for i := range riskGraphNodeLimit {
		g.Nodes = append(g.Nodes, AIRiskGraphNode{ID: ref(i), PolicyRef: strings.Repeat("a", 64), Kind: "component", Status: "unverified", Rule: "repeated_denial_across_roots", Severity: "critical", Sensitive: true, HighImpact: true, OccurredAt: &at})
	}
	for i := range riskGraphEdgeLimit {
		g.Edges = append(g.Edges, AIRiskGraphEdge{From: ref(i % riskGraphNodeLimit), To: ref((i + 1) % riskGraphNodeLimit), Relation: "declared_application_document", Basis: "execution_receipt", ReceiptID: large, Outcome: "not_attempted"})
	}
	for i := range dataGraphLinkLimit {
		s := DataGraphScope{Ref: ref(i), Asset: ref(i + 1), Application: ref(i + 2), Document: ref(i + 3), CategoryGap: true, Truncated: true}
		for j := i; j < dataGraphPathLimit; j += dataGraphLinkLimit {
			s.Paths = append(s.Paths, DataLinkPath{Principal: ref(i), Target: ref(j), Kind: "model", Reason: "application_document_scope_mismatch"})
		}
		g.DataScopes = append(g.DataScopes, s)
	}
	report := reviewVerification(run, behavior, g)
	report.GraphDigest = assessmentDigest(g)
	contextScore := evaluation.FixedContext()
	report.Effectiveness = &BehaviorScorecard{Context: &contextScore, BaseVersion: behaviorBaseVersion, CandidateVersion: behaviorVersion, FixtureDigest: strings.Repeat("e", 64), ReviewedDigest: strings.Repeat("f", 64)}
	if _, err = tx.Exec(ctx, `INSERT INTO plume.ai_verification_plans(workspace_id)VALUES($1) ON CONFLICT DO NOTHING`, f.ws.ID); err != nil {
		t.Fatal(err)
	}
	var runBytes, analysisBytes, graphBytes int
	if err = tx.QueryRow(ctx, `INSERT INTO plume.ai_verification_runs(workspace_id,report,analysis)VALUES($1,$2,$3)
 RETURNING id,octet_length(report::text),octet_length(analysis::text)`, f.ws.ID, run, report).Scan(&run.ID, &runBytes, &analysisBytes); err != nil {
		t.Fatal(err)
	}
	if _, err = saveVerificationGraph(ctx, tx, f.ws.ID, run, g); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(ctx, `SELECT octet_length(snapshot::text) FROM plume.ai_verification_graphs WHERE workspace_id=$1 AND run_id=$2`, f.ws.ID, run.ID).Scan(&graphBytes); err != nil {
		t.Fatal(err)
	}
	t.Logf("storage at bounded projection: run %d, analysis %d, graph %d bytes", runBytes, analysisBytes, graphBytes)
}
