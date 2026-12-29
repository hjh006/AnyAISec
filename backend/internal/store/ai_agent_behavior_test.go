package store

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
)

// Real admissions, settlements and step closures. No live document/tool call.
func seedAgentBehavior(t *testing.T, f assessmentSourceFixture) (root, child GatewayTask) {
	t.Helper()
	ctx := t.Context()
	c := aisecurity.DefaultConfig()
	c.Applications = []aisecurity.Application{{ID: "app", Enabled: true, PrincipalIDs: []string{"principal"}, DocumentIDs: []string{"doc"}, ModelIDs: []string{"model"}, ToolIDs: []string{"tool"}}}
	c.Principals = []aisecurity.Principal{{ID: "principal", Enabled: true, ApplicationIDs: []string{"app"}}}
	c.Documents = []aisecurity.Document{{ID: "doc", Enabled: true, Version: "v1", ACLVersion: "acl1", KnowledgeBaseID: "kb", IntegrityDigest: gatewayDigest("synthetic-content"), AllowedPrincipalIDs: []string{"principal"}, Categories: []string{"confidential"}}}
	c.Models = []aisecurity.Model{{ID: "model", Enabled: true, EndpointRef: "model", Provider: "openai", Region: "us-east-1", AllowedApplicationIDs: []string{"app"}}}
	c.Tools = []aisecurity.Tool{{ID: "tool", Enabled: true, EndpointRef: "tool", AllowedApplicationIDs: []string{"app"}, AllowedPrincipalIDs: []string{"principal"}, Actions: []string{"close"}, Targets: []string{"ticket-17"}}}
	c.Policy.AllowedInputCategories = []string{"confidential"}
	c.Policy.AllowedOutputCategories = []string{"confidential"}
	if _, err := f.repo.SaveAISecurityConfiguration(ctx, f.ws.ID, f.user.ID, 0, c); err != nil {
		t.Fatal(err)
	}
	cfg := gatewayTestConfig(1_000_000, 10000, 1_000_000)
	cfg.CatalogDigest = aisecurity.ConfigDigest(c)
	if _, err := f.repo.SaveGatewayConfig(ctx, f.ws.ID, f.user.ID, 0, cfg); err != nil {
		t.Fatal(err)
	}
	_, token, err := f.repo.CreateGatewayCredential(ctx, f.ws.ID, f.user.ID, "app", "synthetic behavior")
	if err != nil {
		t.Fatal(err)
	}
	in := GatewayAuthorizeInput{WorkspaceSlug: f.ws.Slug, TokenHash: fmt.Sprintf("%x", sha256.Sum256([]byte(token))), ApplicationID: "app", PrincipalID: "principal", CatalogDigest: cfg.CatalogDigest, Kind: "model", ModelID: "model", InputBytes: 2, MaxOutputTokens: 8, ResultsOnly: true}
	source, ok := aisecurity.CatalogTaskSource(c.Documents[0], cfg.CatalogDigest)
	if !ok {
		t.Fatal("source unavailable")
	}
	input := taskTestInput(t, f, in)
	root, err = f.repo.CreateGatewayTask(ctx, f.ws.ID, f.user.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	step := func(task GatewayTask, n int, kind, outcome string) {
		t.Helper()
		fact := taskTestFact(t, f, task, in, fmt.Sprintf("private-behavior-%015d", n))
		req := in
		req.Kind, fact.Kind = kind, kind
		if kind == "rag" {
			req.ModelID, fact.ModelID = "", ""
			fact.DocumentRefs = []int{1}
		}
		if kind == "tool" {
			req.ModelID, fact.ModelID = "", ""
			req.ToolID, req.Action, req.TargetRef = "tool", "close", 1
			fact.ToolID, fact.Action, fact.TargetRef = req.ToolID, req.Action, req.TargetRef
		}
		req.SourceDigests = []string{gatewayDigest(source)}
		fact.Categories = []string{"confidential"}
		auth := taskTestAuthorize(t, f, req, fact)
		result := aisecurity.Result{
			AttemptID: fmt.Sprintf("%032x", 100+n), EventID: fmt.Sprintf("%032x", 200+n), ObservedAt: time.Now().UTC(),
			RuntimeVersion: aisecurity.RuntimeProtocolVersion, InspectionVersion: aisecurity.InspectionVersion,
			Stage: "completed", Kind: kind, Decision: "allow", Code: "allowed", Categories: fact.Categories,
			Execution: aisecurity.Execution{Attempted: true, Outcome: outcome},
		}
		switch outcome {
		case "not_attempted":
			result.Stage, result.Decision, result.Code = "decision", "deny", "input_category_denied"
			result.Execution.Attempted = false
		case "blocked_output":
			result.Decision, result.Code = "deny", "tool_output_denied"
		}
		report := aisecurity.ResultEnvelope{Version: 1, ReservationID: auth.ReservationID, Binding: auth.RequestDigest, Result: result}
		if _, err := f.repo.ReceiveGatewayResult(ctx, f.ws.Slug, report); err != nil {
			t.Fatalf("settlement %d: %v", n, err)
		}
		// Leave one settled denial open, as a node that only completes successes does.
		if outcome == "blocked_output" || n == 5 {
			return
		}
		if _, err := f.repo.CompleteGatewayResultTask(ctx, gatewaygovernance.TaskResultCompletion{TaskCheckInput: fact, EventID: result.EventID}); err != nil {
			t.Fatalf("closure %d: %v", n, err)
		}
	}
	step(root, 1, "rag", "succeeded")
	input.ParentTaskID, input.MaxDelegationDepth, input.MaxSteps, input.BudgetMicros = root.ID, 1, 20, 500
	child, err = f.repo.CreateGatewayTask(ctx, f.ws.ID, f.user.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	step(child, 2, "tool", "blocked_output")
	step(root, 3, "model", "not_attempted")
	step(child, 4, "model", "not_attempted")
	step(child, 5, "model", "not_attempted")
	return root, child
}

func TestAgentBehaviorVerifiedTree(t *testing.T) {
	ctx := t.Context()
	f := assessmentSourceTestStore(t)
	foreign := assessmentSourceTestStore(t)
	root, child := seedAgentBehavior(t, f)
	viewer := gatewayTestMember(t, f, "viewer")
	if _, e := f.repo.AgentBehavior(ctx, f.ws.ID, foreign.user.ID, 24); !errors.Is(e, ErrNotFound) {
		t.Fatal("non-member access", e)
	}
	if _, e := f.repo.AgentBehavior(ctx, f.ws.ID, viewer, 25); !errors.Is(e, ErrInvalid) {
		t.Fatal("unexpected window", e)
	}
	empty, e := f.repo.AgentBehavior(ctx, foreign.ws.ID, foreign.user.ID, 24)
	if e != nil || empty.ScannedSteps != 0 || empty.Findings == nil || len(empty.Findings) != 0 {
		t.Fatal("tenant cross-over", e, empty)
	}
	read := func(hours int) AgentBehaviorReport {
		t.Helper()
		r, e := f.repo.AgentBehavior(ctx, f.ws.ID, viewer, hours)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	r := read(24)
	if r.Hours != 24 || r.GeneratedAt.IsZero() || r.ScannedSteps != 5 || r.VerifiedSteps != 5 || r.RootCount != 1 || r.FindingCount != 3 || len(r.Findings) != 3 || r.Truncated {
		t.Fatalf("unexpected coverage: %+v", r)
	}
	for i, rule := range []string{"repeated_denials", "blocked_tool_output", "sensitive_then_tool"} {
		finding := r.Findings[i]
		if finding.Rule != rule || finding.RootTaskID != root.ID || finding.ApplicationRef == "" || finding.PrincipalRef == "" {
			t.Fatal("incorrect finding", finding)
		}
		for _, s := range finding.Timeline {
			if s.ReceiptID <= 0 || s.StepID <= 0 || s.At.IsZero() {
				t.Fatal("missing receipt", s)
			}
		}
	}
	timeline := r.Findings[2].Timeline
	if len(timeline) != 2 || timeline[0].TaskID != root.ID || timeline[0].Outcome != "succeeded" || timeline[1].TaskID != child.ID || timeline[1].ParentTaskID != root.ID || !timeline[1].SettlementPending || timeline[1].Outcome != "blocked_output" {
		t.Fatal(timeline)
	}
	denials := r.Findings[0].Timeline
	if len(denials) != 3 || denials[0].TaskID != root.ID || denials[2].TaskID != child.ID || denials[0].Outcome != "denied" {
		t.Fatal(denials)
	}
	wire, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{`"app"`, `"principal"`, "private-behavior-", "ticket-17", "confidential", root.ScopeDigest, fmt.Sprintf("%032x", 201)} {
		if strings.Contains(string(wire), marker) {
			t.Fatalf("raw data leaked: %s", marker)
		}
	}
	update := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	update(`UPDATE plume.ai_gateway_task_steps SET created_at=created_at-interval '26 hours' WHERE workspace_id=$1 AND id=$2`, f.ws.ID, timeline[0].StepID)
	if got := read(24); got.ScannedSteps != 4 || got.FindingCount != 2 {
		t.Fatal("window mismatch", got)
	}
	if got := read(168); got.ScannedSteps != 5 || got.FindingCount != 3 {
		t.Fatal("extended window mismatch", got)
	}
	update(`UPDATE plume.structured_results SET observed_at=now()-interval '90 days' WHERE id=$1`, timeline[0].ReceiptID)
	if got := read(168); got.VerifiedSteps != 4 || got.FindingCount != 2 {
		t.Fatal("expired evidence retained", got)
	}
	update(`UPDATE plume.ai_gateway_task_steps SET step_digest=repeat('0',64) WHERE workspace_id=$1 AND id=$2`, f.ws.ID, timeline[1].StepID)
	if got := read(168); got.VerifiedSteps != 3 || got.FindingCount != 1 {
		t.Fatal("mismatched evidence retained", got)
	}
	// Replay and closure may be tightly grouped even for unrelated attempts.
	update(`UPDATE plume.ai_gateway_task_steps SET created_at=created_at-interval '2 hours' WHERE workspace_id=$1 AND id=$2`, f.ws.ID, denials[0].StepID)
	if got := read(168); got.VerifiedSteps != 3 || got.FindingCount != 0 {
		t.Fatal("batched receipt delivery counted as closely spaced attempts", got)
	}
	update(`UPDATE plume.ai_gateway_tasks SET root_task_id=id WHERE workspace_id=$1 AND id=$2`, f.ws.ID, child.ID)
	if got := read(168); got.VerifiedSteps != 1 || got.FindingCount != 0 {
		t.Fatal("misattributed descendant evidence", got)
	}
}

// Unknown execution and missing or unclosed receipts must not make an
// accepted step count as a successful read or a refusal. A failed dispatch
// is an observed attempt, even though financial settlement remains open.
func TestAgentBehaviorCoverageAndUnknowns(t *testing.T) {
	ctx := t.Context()
	f, in := gatewayTestSetup(t, 1_000_000, 10000, 1_000_000)
	task, err := f.repo.CreateGatewayTask(ctx, f.ws.ID, f.user.ID, taskTestInput(t, f, in))
	if err != nil {
		t.Fatal(err)
	}
	in.Kind, in.ModelID, in.ToolID, in.Action, in.Target = "tool", "", "tool", "close", "ticket-17"
	for i, outcome := range []string{"missing", "unknown", "succeeded", "failed", "blocked_output"} {
		fact := taskTestFact(t, f, task, in, fmt.Sprintf("tool-test-step-%016d", i))
		fact.Kind, fact.ToolID, fact.Action, fact.Target = in.Kind, in.ToolID, in.Action, in.Target
		auth := taskTestAuthorize(t, f, in, fact)
		if outcome == "missing" {
			continue
		}
		envelope := aisecurity.ResultEnvelope{
			Version: 1, ReservationID: auth.ReservationID, Binding: auth.RequestDigest,
			Result: aisecurity.Result{
				AttemptID: fmt.Sprintf("%032x", 100+i), EventID: fmt.Sprintf("%032x", 200+i),
				RuntimeVersion: aisecurity.RuntimeProtocolVersion, InspectionVersion: aisecurity.InspectionVersion,
				Stage: "completed", ObservedAt: time.Now().UTC(), Kind: "tool", Decision: "deny", Code: "execution_error",
				Execution: aisecurity.Execution{Attempted: true, Outcome: outcome},
			},
		}
		if outcome == "succeeded" {
			envelope.Result.Decision, envelope.Result.Code = "allow", "allowed"
		}
		if outcome == "blocked_output" {
			envelope.Result.Code = "tool_output_denied"
		}
		for j := 0; j < 2; j++ {
			receipt, err := f.repo.ReceiveGatewayResult(ctx, f.ws.Slug, envelope)
			if err != nil || receipt.Replayed != (j > 0) {
				t.Fatalf("%s replay=%v: %v", outcome, receipt.Replayed, err)
			}
		}
	}
	r, err := f.repo.AgentBehavior(ctx, f.ws.ID, f.user.ID, 24)
	if err != nil || r.ScannedSteps != 5 || r.VerifiedSteps != 2 || r.FindingCount != 1 || r.Findings[0].Rule != "blocked_tool_output" || !r.Findings[0].Timeline[0].SettlementPending {
		t.Fatalf("incorrect evidence coverage or duplicate admission: %+v %v", r, err)
	}
	// A gap must still be visible even when all recent steps lack receipts.
	if _, err = f.pool.Exec(ctx, `INSERT INTO plume.ai_gateway_task_steps(workspace_id,task_id,step_id,step_digest,kind)
	SELECT $1,$2,'unresolved-'||n,repeat('0',64),'model' FROM generate_series(1,$3::integer) n`, f.ws.ID, task.ID, agentBehaviorStepLimit); err != nil {
		t.Fatal(err)
	}
	r, err = f.repo.AgentBehavior(ctx, f.ws.ID, f.user.ID, 24)
	if err != nil || r.ScannedSteps != agentBehaviorStepLimit || !r.Truncated || r.VerifiedSteps != 0 || r.RootCount != 0 || r.FindingCount != 0 {
		t.Fatalf("unbounded scan %+v: %v", r, err)
	}
}

func TestAgentBehaviorRuleWindows(t *testing.T) {
	at := time.Unix(1_800_000_000, 0).UTC()
	point := func(id int64, minutes int, kind, outcome string) behaviorPoint {
		end := at.Add(time.Duration(minutes) * time.Minute)
		return behaviorPoint{
			AgentBehaviorStep: AgentBehaviorStep{Kind: kind, Outcome: outcome, StepID: id, At: end},
			admitted:          end.Add(-time.Second), root: "root", sources: []string{"source"},
		}
	}
	analyze := func(points ...behaviorPoint) AgentBehaviorReport {
		var r AgentBehaviorReport
		r.analyze(flowResultKey("test"), points)
		return r
	}
	read := point(1, 0, "model", "succeeded")
	tool := point(2, 30, "tool", "failed")
	if got := analyze(tool, read); got.FindingCount != 1 || got.Findings[0].Rule != "sensitive_then_tool" || got.Findings[0].Timeline[1].Outcome != "failed" {
		t.Fatalf("boundary match: %+v", got)
	}
	for _, change := range []func(*behaviorPoint){
		func(p *behaviorPoint) { p.At = p.At.Add(time.Microsecond) },
		func(p *behaviorPoint) { p.root = "unrelated" },
		func(p *behaviorPoint) { p.admitted = read.At },
		func(p *behaviorPoint) { p.sources = []string{"different"} },
		func(p *behaviorPoint) { p.Outcome = "denied" },
	} {
		other := tool
		change(&other)
		if got := analyze(read, other); got.FindingCount != 0 {
			t.Fatal("unrelated activity", got)
		}
	}
	first := point(1, 0, "model", "denied")
	second := point(2, 5, "tool", "denied")
	third := point(3, 10, "rag", "denied")
	fourth := point(4, 11, "rag", "denied")
	if got := analyze(first, second, fourth); got.FindingCount != 0 {
		t.Fatal("outside denial window", got)
	}
	if got := analyze(fourth, third, first, second); got.FindingCount != 1 || got.Findings[0].Timeline[0].StepID != second.StepID {
		t.Fatal("duplicated or stale finding", got)
	}
	points := []behaviorPoint{}
	for i := 0; i < agentBehaviorFindingLimit+1; i++ {
		blocked := point(int64(i+1), i, "tool", "blocked_output")
		blocked.root = fmt.Sprint(i)
		points = append(points, blocked)
	}
	if got := analyze(points...); got.FindingCount != agentBehaviorFindingLimit+1 || !got.Truncated || len(got.Findings) != agentBehaviorFindingLimit || got.Findings[0].Timeline[0].StepID != int64(len(points)) {
		t.Fatal("finding limit or order", got)
	}
	points = points[:1]
	for i := 1; i <= agentBehaviorFindingLimit; i++ {
		for j := range 3 {
			p := point(int64(3*i+j), i+j, "model", "denied")
			p.root = fmt.Sprint(i)
			points = append(points, p)
		}
	}
	got := analyze(points...)
	if !got.Truncated || got.Findings[0].Rule != "blocked_tool_output" || got.Findings[0].RootTaskID != "0" {
		t.Fatal("display limit hid earlier high-priority action")
	}
}
