package store

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestVerificationReportRetainsOriginalEvidence(t *testing.T) {
	f, other := assessmentSourceTestStore(t), assessmentSourceTestStore(t)
	ctx, ws, actor := t.Context(), f.ws.ID, f.user.ID
	root, _ := seedAgentBehavior(t, f)
	var cfg aisecurity.Config
	if e := f.pool.QueryRow(ctx, `SELECT configuration FROM plume.ai_security_configurations WHERE workspace_id=$1`, ws).Scan(&cfg); e != nil {
		t.Fatal(e)
	}
	if _, e := f.pool.Exec(ctx, `UPDATE plume.ai_security_configurations SET published_revision=revision,published_configuration=configuration,published_digest=$2,published_by=$3,published_at=now() WHERE workspace_id=$1`, ws, aisecurity.ConfigDigest(cfg), actor); e != nil {
		t.Fatal(e)
	}
	v, e := f.repo.RunContinuousVerification(ctx, ws, actor)
	if e != nil {
		t.Fatal(e)
	}
	run := v.Runs[0]
	viewer := gatewayTestMember(t, f, "viewer")
	r, e := f.repo.VerificationReport(ctx, ws, viewer, run.ID)
	if e != nil {
		t.Fatal(e)
	}
	if !run.HasReport || r.RunID != run.ID || r.Priority != "high" || r.GeneratedAt != run.CreatedAt || r.VerifiedSteps != 5 || r.BehaviorFindings != 3 || r.GraphEdges == 0 || len(r.Agents) != 5 || r.Open != run.Retest.Open || r.Open < 5 {
		t.Fatal("run and analysis disagree", r)
	}
	if a := r.Agents[3]; a.Role != "impact" || a.Status != "attention" || a.Raised != 2 {
		t.Fatal("impact handoff", a)
	}
	if r.Recommendations[0].Role != "impact" || r.Recommendations[0].TaskID != root.ID {
		t.Fatal("no correlated task escalation")
	}
	for _, item := range r.Recommendations {
		if item.Role == "behavior" && (item.GatewayReceiptID == 0 || item.ReceiptID != 0) {
			t.Fatal("incorrect gateway receipt domain", item)
		}
	}
	g, e := f.repo.AIRiskGraph(ctx, ws, viewer, 24)
	if e != nil {
		t.Fatal(e)
	}
	if !slices.ContainsFunc(r.Recommendations, func(item VerificationRecommendation) bool {
		return item.Role == "impact" && item.TaskID == root.ID && item.ApplicationRef == g.applicationNodes[run.Evidence.Items[0].ApplicationRef] && item.ApplicationRef != ""
	}) {
		t.Fatal("missing verified task and source-coverage join")
	}
	raw, _ := json.Marshal(r)
	for _, private := range []string{"synthetic-content", "principal\"", "openai", "ticket-17", "private-behavior", "model实际", "model分类"} {
		if strings.Contains(string(raw), private) {
			t.Fatal("unexpected report text", private)
		}
	}
	if _, e = f.repo.VerificationReport(ctx, ws, other.user.ID, run.ID); !errors.Is(e, ErrNotFound) {
		t.Fatal("foreign actor", e)
	}
	if _, e = f.repo.VerificationReport(ctx, other.ws.ID, other.user.ID, run.ID); !errors.Is(e, ErrNotFound) {
		t.Fatal("foreign run", e)
	}
	if _, e = f.repo.SaveAISecurityConfiguration(ctx, ws, actor, 1, aiTestConfig()); e != nil {
		t.Fatal(e)
	}
	if _, e = f.repo.RunContinuousVerification(ctx, ws, actor); e != nil {
		t.Fatal(e)
	}
	saved, e := f.repo.VerificationReport(ctx, ws, viewer, run.ID)
	if e != nil || saved.Digest != r.Digest || saved.digest() != r.Digest {
		t.Fatal("recomputed historical analysis", e)
	}
	before, e := f.repo.ReviewVerificationGraph(ctx, ws, viewer, run.ID, 0, false)
	if e != nil || before.Digest != r.GraphDigest || before.Diff != nil || len(before.Snapshot.Graph.Edges) != r.GraphEdges || len(saved.Links.Tasks) == 0 || len(saved.Links.GatewayReceipts) == 0 {
		t.Fatal("inconsistent frozen graph", e)
	}
	if _, e = f.repo.ReviewVerificationGraph(ctx, other.ws.ID, other.user.ID, run.ID, 0, true); !errors.Is(e, ErrNotFound) {
		t.Fatal("cross workspace graph", e)
	}
	if _, e = f.repo.ReviewVerificationGraph(ctx, ws, actor, run.ID, run.ID, true); !errors.Is(e, ErrInvalid) {
		t.Fatal("self compare", e)
	}
	var old int64
	if e = f.pool.QueryRow(ctx, `INSERT INTO plume.ai_verification_runs(workspace_id,report)
 SELECT workspace_id,report FROM plume.ai_verification_runs WHERE workspace_id=$1 AND id=$2 RETURNING id`, ws, run.ID).Scan(&old); e != nil {
		t.Fatal(e)
	}
	v, e = f.repo.ContinuousVerification(ctx, ws, viewer)
	if e != nil || v.Runs[0].HasReport {
		t.Fatal("legacy report", e)
	}
	if _, e = f.repo.VerificationReport(ctx, ws, viewer, old); !errors.Is(e, ErrNotFound) {
		t.Fatal("invented legacy analysis", e)
	}
	if _, e = f.pool.Exec(ctx, `UPDATE plume.ai_verification_runs SET created_at=now()-interval '400 days' WHERE workspace_id=$1`, ws); e != nil {
		t.Fatal(e)
	}
	if _, e = f.repo.VerificationReport(ctx, ws, viewer, run.ID); !errors.Is(e, ErrNotFound) {
		t.Fatal("expired report", e)
	}
	if _, e = f.repo.ReviewVerificationGraph(ctx, ws, viewer, run.ID, 0, false); !errors.Is(e, ErrNotFound) {
		t.Fatal("expired graph", e)
	}
	if _, e = f.repo.VerificationExports(ctx, ws, viewer, run.ID, 0); !errors.Is(e, ErrNotFound) {
		t.Fatal("expired history", e)
	}
	if _, e = f.repo.PrepareVerificationExport(ctx, ws, viewer, run.ID, "markdown", r.Digest, []byte("x")); !errors.Is(e, ErrNotFound) {
		t.Fatal("expired export", e)
	}
}

func TestVerificationReportIndependentReview(t *testing.T) {
	run := verifyDraft(AISecurityConfiguration{Revision: 1, Configuration: aiTestConfig()}, time.Now())
	run.Evidence = ContinuousEvidence{Status: "covered", PublishedRevision: 1, Required: 1, Observed: 1, Applications: 1}
	b := AgentBehaviorReport{ScannedSteps: 1, VerifiedSteps: 1}
	g := AIRiskGraph{CatalogSource: "published", Nodes: []AIRiskGraphNode{{ID: "a", Kind: "application", Status: "active"}, {ID: "b", Kind: "application", Status: "active"}, {ID: "t", Kind: "tool", HighImpact: true, Status: "active"}}}
	if r := reviewVerification(run, b, g); r.Priority != "clear" || len(r.Recommendations) != 0 {
		t.Fatal("complete sample", r)
	}
	g.Truncated = true
	if r := reviewVerification(run, b, g); r.Priority != "insufficient" || !r.Truncated {
		t.Fatal("sample mislabeled", r)
	}
	g.Truncated = false
	if r := reviewVerification(run, AgentBehaviorReport{}, g); r.Priority != "insufficient" {
		t.Fatal("no traffic marked clear")
	}
	run.ConfigurationRevision++
	if r := reviewVerification(run, b, g); r.Priority != "review" || r.Agents[4].Raised != 1 {
		t.Fatal("draft substituted for release")
	}
	run.ConfigurationRevision--
	g.Edges = []AIRiskGraphEdge{{From: "a", To: "t", Basis: "catalog", Relation: "application_tool"}, {From: "b", To: "t", Basis: "catalog", Relation: "application_tool"}}
	if r := reviewVerification(run, b, g); r.Priority != "review" || len(r.Recommendations) != 1 || r.Recommendations[0].AssetRef != "t" || r.Recommendations[0].TaskID != "" {
		t.Fatal("scope treated as execution", r)
	}
	g.Nodes[1].Status = "disabled"
	if r := reviewVerification(run, b, g); r.Priority != "clear" {
		t.Fatal("disabled scope included", r)
	}
	b.Findings = []AgentBehaviorFinding{{Rule: "sensitive_then_tool", RootTaskID: "task", Timeline: []AgentBehaviorStep{{TaskID: "task", ReceiptID: 9, Outcome: "succeeded"}}}}
	b.FindingCount = 1
	g.Edges = append(g.Edges, AIRiskGraphEdge{From: "task", To: "t", Relation: "task_tool", Basis: "observed", ReceiptID: 8})
	if r := reviewVerification(run, b, g); r.Priority != "review" {
		t.Fatal("unrelated tool receipt escalated", r)
	}
	g.Edges[2].ReceiptID = 9
	for range 30 {
		run.Evidence.Items = append(run.Evidence.Items, ContinuousApplication{Checks: []ContinuousEvidenceCheck{{Kind: "model"}}})
	}
	run.Evidence.Status, run.Evidence.Required = "partial", 31
	r := reviewVerification(run, b, g)
	if r.Priority != "high" || !r.Truncated || len(r.Recommendations) != recommendationLimit || r.Recommendations[0].AssetRef != "t" || r.Recommendations[0].TaskID != "task" {
		t.Fatal("lost escalation at display limit", r)
	}
}

func TestVerificationGraphCatalogChangeAndRotation(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx, ws, actor := t.Context(), f.ws.ID, f.user.ID
	cfg := aiTestConfig()
	if _, e := f.repo.SaveAISecurityConfiguration(ctx, ws, actor, 0, cfg); e != nil {
		t.Fatal(e)
	}
	v, e := f.repo.RunContinuousVerification(ctx, ws, actor)
	if e != nil || !v.Runs[0].HasGraph {
		t.Fatal("graph absent", e)
	}
	id := v.Runs[0].ID
	first, e := f.repo.ReviewVerificationGraph(ctx, ws, actor, id, 0, true)
	if e != nil || first.Diff == nil || len(first.Diff.Changed) != 0 || len(first.Diff.OnlyCompared)+len(first.Diff.ComparedEdges) != 0 {
		t.Fatal("unchanged", e)
	}
	raw, _ := json.Marshal(first.Snapshot)
	for _, secret := range []string{"acl-v1", "approved-document", "enterprise-app", "branch-user", "model-endpoint", "crm-approved"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("catalog identifier in graph", secret)
		}
	}
	cfg.Documents[0].ACLVersion = "acl-v2"
	cfg.Applications[0].ToolIDs = nil
	cfg.Tools = nil
	if _, e = f.repo.SaveAISecurityConfiguration(ctx, ws, actor, 1, cfg); e != nil {
		t.Fatal(e)
	}
	v, e = f.repo.RunContinuousVerification(ctx, ws, actor)
	if e != nil {
		t.Fatal(e)
	}
	for _, against := range []int64{0, v.Runs[0].ID} {
		r, e := f.repo.ReviewVerificationGraph(ctx, ws, actor, id, against, true)
		if e != nil || r.Digest != first.Digest || r.Snapshot.Graph.Revision != 1 || r.Diff.Revision != 2 || r.Diff.Against != against || len(r.Diff.OnlyOriginal) != 1 || len(r.Diff.OriginalEdges) != 2 || !slices.ContainsFunc(r.Diff.Changed, func(n AIRiskGraphNode) bool { return n.Kind == "document" && n.PolicyRef != "" }) {
			t.Fatal("catalog change", e, r.Diff)
		}
	}
	if _, e = f.repo.PrepareVerificationExport(ctx, ws, actor, id, "graph_json", first.ReportDigest, raw); e != nil {
		t.Fatal(e)
	}
	if _, e = f.pool.Exec(ctx, `DELETE FROM plume.ai_verification_runs WHERE workspace_id=$1 AND id=$2`, ws, id); e != nil {
		t.Fatal(e)
	}
	var n int
	if e = f.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM plume.ai_verification_graphs WHERE run_id=$1)+(SELECT count(*) FROM plume.ai_verification_exports WHERE run_id=$1)`, id).Scan(&n); e != nil || n != 0 {
		t.Fatal("expired evidence retained", e, n)
	}
}
