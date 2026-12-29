package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

// These receipts have a verified credential but no task. The defense case
// aggregates repeat denials; individual AIDR events must keep their own rank.
func TestAIDRPreTaskApprovalAndReceiptPriority(t *testing.T) {
	f, in := gatewayTestSetup(t, 10000, 100, 10000)
	ctx := t.Context()
	identity, err := f.repo.ResolveGateway(ctx, GatewayResolveInput{WorkspaceSlug: f.ws.Slug, TokenHash: in.TokenHash})
	if err != nil {
		t.Fatal(err)
	}
	send := func(n int, kind, code string, categories ...string) string {
		t.Helper()
		env, _ := defenseDenial(in, identity.CredentialID, identity.ConfigRevision, n, time.Now())
		env.Result.Kind, env.Result.Code, env.Result.Categories = kind, code, categories
		proof := aisecurity.GatewayDenialProof(in.TokenHash, in.WorkspaceSlug, in.CatalogDigest, identity.CredentialID, identity.ConfigRevision, env.Result)
		receipt, err := f.repo.ReceiveGatewayResultWithProof(ctx, f.ws.Slug, env, proof)
		if err != nil || proof == "" {
			t.Fatalf("receive %d: %v", n, err)
		}
		return fmt.Sprintf("gateway:%d", receipt.ID)
	}
	for n := 1; n <= 3; n++ {
		send(n, "tool", "tool_approval_required_or_mismatched")
	}
	view, err := f.repo.AIDR(ctx, f.ws.ID, f.user.ID, 24)
	if err != nil || len(view.Events) != 0 || len(view.Findings) != 0 {
		t.Fatalf("pending approvals returned as denials: %+v %v", view.AIDRWindow, err)
	}
	low := send(4, "model", "input_category_denied", "email")
	high := send(5, "model", "input_category_denied", "national_id")
	view, err = f.repo.AIDR(ctx, f.ws.ID, f.user.ID, 24)
	if err != nil || len(view.Events) != 2 || len(view.Findings) != 1 {
		t.Fatalf("unexpected evidence: %+v %v", view.AIDRWindow, err)
	}
	expected := map[string]string{low: "P2", high: "P1"}
	for _, e := range view.Events {
		if e.Kind != "denied" || e.Severity != expected[e.ID] || e.DefenseCaseID == 0 || e.DefenseCaseID != view.Events[0].DefenseCaseID {
			t.Fatalf("aggregate rank or wrong case: %+v", e)
		}
		delete(expected, e.ID)
	}
	if got := view.Findings[0]; got.Rule != "gateway_priority" || len(got.Evidence) != 1 || got.Evidence[0] != high {
		t.Fatalf("unexpected priority evidence: %+v", got)
	}
}

func TestAIDRTaskDefenseLinksAndUnknownOutcome(t *testing.T) {
	ctx := t.Context()
	f, in := gatewayTestSetup(t, 1_000_000, 10000, 1_000_000)
	task, err := f.repo.CreateGatewayTask(ctx, f.ws.ID, f.user.ID, taskTestInput(t, f, in))
	if err != nil {
		t.Fatal(err)
	}
	in.Kind, in.ModelID, in.ToolID, in.Action, in.Target = "tool", "", "tool", "close", "ticket-17"
	expected := map[string]string{}
	for i, row := range []struct{ outcome, code, kind string }{
		{"not_attempted", "tool_approval_required_or_mismatched", ""},
		{"not_attempted", "tool_action_or_target_denied", "tool_blocked"},
		{"blocked_output", "tool_output_denied", "output_blocked"},
		{"unknown", "execution_error", "tool_unknown"},
		{"failed", "execution_error", ""},
	} {
		fact := taskTestFact(t, f, task, in, fmt.Sprintf("aidr-step-%016d", i))
		fact.Kind, fact.ToolID, fact.Action, fact.Target = in.Kind, in.ToolID, in.Action, in.Target
		auth := taskTestAuthorize(t, f, in, fact)
		r := aisecurity.Result{
			AttemptID: fmt.Sprintf("%032x", 100+i), EventID: fmt.Sprintf("%032x", 200+i),
			RuntimeVersion: aisecurity.RuntimeProtocolVersion, InspectionVersion: aisecurity.InspectionVersion,
			Stage: "completed", ObservedAt: time.Now().UTC(), Kind: "tool", Decision: "deny", Code: row.code,
			Execution: aisecurity.Execution{Attempted: row.outcome != "not_attempted", Outcome: row.outcome},
		}
		if !r.Execution.Attempted {
			r.Stage = "decision"
		}
		env := aisecurity.ResultEnvelope{Version: 1, ReservationID: auth.ReservationID, Binding: auth.RequestDigest, Result: r}
		receipt, err := f.repo.ReceiveGatewayResult(ctx, f.ws.Slug, env)
		if err != nil {
			t.Fatalf("%s: %v", row.code, err)
		}
		if row.kind != "" {
			expected[fmt.Sprintf("gateway:%d", receipt.ID)] = row.kind
		}
	}
	view, err := f.repo.AIDR(ctx, f.ws.ID, f.user.ID, 24)
	if err != nil || len(view.Events) != len(expected) {
		t.Fatalf("unexpected events: %+v %v", view.AIDRWindow, err)
	}
	for _, e := range view.Events {
		if e.Kind != expected[e.ID] || e.Severity != "P1" || e.EntityRef != view.Events[0].EntityRef || e.DefenseCaseID == 0 {
			t.Fatalf("missing or duplicate task evidence: %+v", e)
		}
		var ref int64
		if err := f.pool.QueryRow(ctx, `SELECT ref_id FROM plume.ai_defense_evidence
          WHERE workspace_id=$1 AND case_id=$2 AND origin='gateway' AND 'gateway:'||ref_id::text=$3`, f.ws.ID, e.DefenseCaseID, e.ID).Scan(&ref); err != nil {
			t.Fatalf("case does not refer to %s: %v", e.ID, err)
		}
		delete(expected, e.ID)
	}
}
