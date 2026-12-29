package store

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func newTierFixture(t *testing.T, scope string) spearFixture {
	t.Helper()
	f := newSpearFixture(t)
	config := f.binding.GatewayWorkloadInput
	config.SpearScope = scope
	var err error
	f.binding, err = f.repo.SaveGatewayWorkload(t.Context(), f.ws.ID, f.user.ID, f.binding.ID, f.binding.Revision, config, true)
	defenseOK(t, err)
	return f.rotate(t, 1)
}
func (f spearFixture) rotate(t *testing.T, index int) spearFixture {
	t.Helper()
	token, err := f.repo.ExchangeGatewayWorkloadToken(t.Context(), f.ws.Slug, f.binding.ID, f.sign(fmt.Sprintf("level-token-%012d", index)))
	defenseOK(t, err)
	f.in = workloadAuthorizeInput(f.static, token.Token)
	f.identity, err = f.resolveLevel(t.Context())
	defenseOK(t, err)
	if (f.identity.SpearRequestKey != "") != (f.binding.SpearScope == "dedicated") {
		t.Fatal("binding reference unavailable or too broad")
	}
	f.in.RepairRevision = f.identity.RepairRevision
	return f
}
func (f spearFixture) resolveLevel(ctx context.Context) (GatewayIdentity, error) {
	return f.repo.ResolveGateway(ctx, GatewayResolveInput{WorkspaceSlug: f.ws.Slug, TokenHash: f.in.TokenHash})
}

// Actual exchange, registered node keys, denial proof and receipt path. Only
// test database timestamps are shifted to avoid sleeping in every subtest.
func (f spearFixture) reportLevel(t *testing.T, n, request int) {
	t.Helper()
	at := f.dbNow(t)
	id, rev := f.identity.CredentialID, f.identity.ConfigRevision
	env, _ := defenseDenial(f.in, id, rev, n, at)
	if n%2 == 0 {
		env.Result.Kind, env.Result.Code = "tool", "tool_argument_denied"
	}
	req := fmt.Sprintf("level-request-%016d", request)
	proof := aisecurity.GatewayDenialRequestProof(f.in.TokenHash, f.ws.Slug, f.in.CatalogDigest, id, rev, env.Result, req)
	if key := f.identity.SpearRequestKey; key != "" {
		proof = aisecurity.GatewayBindingDenialProof(f.in.TokenHash, f.ws.Slug, f.in.CatalogDigest, id, rev, env.Result, req, key)
	}
	got, e := f.repo.ReceiveGatewayResultWithProof(f.sources[((n-1)/2)%2], f.ws.Slug, env, proof)
	defenseOK(t, e)
	if got.Replayed {
		t.Fatal("unexpected replay")
	}
}

func (f spearFixture) firstWave(t *testing.T) {
	t.Helper()
	for i := 1; i <= 4; i++ {
		f.reportLevel(t, i, i)
	}
	f.exec(t, `UPDATE plume.ai_gateway_credentials SET created_at=created_at-interval '20 seconds',expires_at=expires_at-interval '20 seconds'
 WHERE workspace_id=$1 AND id=$2`, f.identity.CredentialID)
	f.exec(t, `UPDATE plume.ai_defense_evidence SET observed_at=observed_at-interval '20 seconds',received_at=received_at-interval '20 seconds'
 WHERE workspace_id=$1 AND credential_id=$2`, f.identity.CredentialID)
	f.exec(t, `UPDATE plume.spear_guards SET created_at=created_at-interval '20 seconds' WHERE workspace_id=$1 AND credential_id=$2`, f.identity.CredentialID)
}
func (f spearFixture) wave(t *testing.T, from, to int) {
	t.Helper()
	for i := from; i <= to; i++ {
		f.reportLevel(t, i, i)
	}
}
func (f spearFixture) assertLevel(t *testing.T, want int) SpearRecord {
	t.Helper()
	v, e := f.repo.Spear(t.Context(), f.ws.ID, f.user.ID)
	defenseOK(t, e)
	var active []SpearRecord
	for _, r := range v.Records {
		if r.State == "active" || r.State == "recovering" {
			active = append(active, r)
		}
	}
	if want == 0 && len(active) == 0 {
		return SpearRecord{}
	}
	if len(active) != 1 || active[0].Level != want || active[0].Until == nil || active[0].RecoveryUntil == nil {
		t.Fatalf("expected L%d, records: %+v", want, v.Records)
	}
	r := active[0]
	if len(r.Gates) != 10 {
		t.Fatal(r)
	}
	for _, g := range r.Gates {
		if !g.Passed {
			t.Fatal("executed with failed gate", g)
		}
	}
	return r
}
func (f spearFixture) forbidIssue(t *testing.T) {
	t.Helper()
	if _, e := f.repo.ExchangeGatewayWorkloadToken(t.Context(), f.ws.Slug, f.binding.ID, f.sign("frozen-attempt-0000001")); !errors.Is(e, ErrForbidden) {
		t.Fatal("unexpected issuance result", e)
	}
}
func TestSpearLevelsEndToEnd(t *testing.T) {
	for i, hits := range []int{6, 8, 10, 12, 16} {
		level := i + 1
		t.Run(fmt.Sprintf("L%d", level), func(t *testing.T) {
			f := newTierFixture(t, "dedicated")
			f.firstWave(t)
			f.wave(t, 5, hits)
			f.run(t)
			r := f.assertLevel(t, level)
			if r.CredentialCount != 1 || r.Hits != hits || r.BindingID != f.binding.ID || r.ScopeType != "dedicated" {
				t.Fatal(r)
			}
			ctx := t.Context()
			if _, e := f.repo.ResolveGateway(ctx, GatewayResolveInput{WorkspaceSlug: f.ws.Slug, TokenHash: f.static.TokenHash}); e != nil {
				t.Fatal("unrelated static key", e)
			}
			_, e := f.resolveLevel(ctx)
			if level >= 2 && !errors.Is(e, ErrForbidden) {
				t.Fatal("original credential remained usable", e)
			}
			if level == 1 && e != nil {
				t.Fatal("rate limit unexpectedly blocked resolution", e)
			}
			if level >= 3 {
				f.forbidIssue(t)
			} else {
				next := f.rotate(t, 2)
				if next.identity.RepairRevision == 0 || len(next.identity.ToolIDs) > 0 {
					t.Fatal("rotated token missing downgraded privileges")
				}
				in := next.in
				in.Kind, in.ToolID, in.Action = "tool", "tool", "update"
				if _, e = next.repo.AuthorizeGateway(ctx, in); !errors.Is(e, ErrForbidden) {
					t.Fatal("tool dispatch allowed", e)
				}
			}
			defenseOK(t, f.repo.ActOnSpear(ctx, f.ws.ID, f.user.ID, SpearCommand{Action: "stop", ID: r.ID}))
			f.assertLevel(t, 0)
			_, e = f.resolveLevel(ctx)
			defenseOK(t, e)
			if f.rotate(t, 3).identity.RepairRevision != 0 {
				t.Fatal("emergency release did not end restrictions")
			}
		})
	}
}

func TestSpearRotationAndNormalTraffic(t *testing.T) {
	for _, kind := range []string{"rotation", "expired_predecessor", "retry", "unrelated", "healthy", "idle", "task_rebind", "single_signal", "revision_changed"} {
		t.Run(kind, func(t *testing.T) {
			f := newTierFixture(t, "dedicated")
			f.firstWave(t)
			next := f
			if kind == "unrelated" {
				next.binding, next.sign = workloadStoreFixture(t, f.assessmentSourceFixture, "unrelated")
			}
			if kind == "expired_predecessor" {
				f.exec(t, `UPDATE plume.ai_gateway_credentials SET expires_at=clock_timestamp()-interval '1 second' WHERE workspace_id=$1 AND id=$2`, f.identity.CredentialID)
			}
			if kind == "revision_changed" {
				b, e := f.repo.SaveGatewayWorkload(t.Context(), f.ws.ID, f.user.ID, f.binding.ID, f.binding.Revision, f.binding.GatewayWorkloadInput, true)
				defenseOK(t, e)
				next.binding = b
			}
			next = next.rotate(t, 2)
			if kind == "retry" {
				next.reportLevel(t, 5, 1)
				next.reportLevel(t, 6, 2)
			} else if kind == "idle" {
				f.wave(t, 5, 12)
			} else if kind == "single_signal" {
				next.reportLevel(t, 5, 5)
				next.reportLevel(t, 7, 7)
			} else {
				next.wave(t, 5, 6)
			}
			if kind == "healthy" {
				_, e := f.repo.AuthorizeGateway(t.Context(), f.in)
				defenseOK(t, e)
			}
			if kind == "task_rebind" {
				f.exec(t, `INSERT INTO plume.ai_gateway_task_lease_changes(workspace_id,task_id,operation_id,intent_digest,mode,changed_task_ids,actor_id,reason,before_digest,after_digest,changes)
    VALUES ($1,'t','op','intent','rebind',ARRAY['t'],$2,'rotation','before','after',$3)`, f.user.ID, []TaskLeaseApplied{{TaskID: "t", OldCredentialID: f.identity.CredentialID, NewCredentialID: next.identity.CredentialID, OldLeaseRevision: 1, NewLeaseRevision: 2}})
			}
			f.run(t)
			if kind == "rotation" || kind == "expired_predecessor" {
				r := f.assertLevel(t, 3)
				if r.CredentialCount != 2 || r.Hits != 6 {
					t.Fatal("not correlated", r)
				}
				for _, v := range []spearFixture{f, next} {
					if _, e := v.resolveLevel(t.Context()); !errors.Is(e, ErrForbidden) {
						t.Fatal("accepted sibling", e)
					}
				}
				f.forbidIssue(t)
				return
			}
			f.assertLevel(t, 0)
			_, e := next.resolveLevel(t.Context())
			defenseOK(t, e)
			next.rotate(t, 3)
		})
	}
}

func TestSpearProtectedScopeNeverExpands(t *testing.T) {
	for _, scope := range []string{"shared", "critical", "exercise"} {
		t.Run(scope, func(t *testing.T) {
			f := newTierFixture(t, scope)
			f.firstWave(t)
			f.wave(t, 5, 16)
			f.run(t)
			f.assertLevel(t, 0)
			f.holds(t, 0)
			_, e := f.repo.AuthorizeGateway(t.Context(), f.in)
			defenseOK(t, e)
			f.rotate(t, 2)
		})
	}
}

func TestSpearLimitedResourceAndPermissionBounds(t *testing.T) {
	f := newTierFixture(t, "dedicated")
	task := taskTestInput(t, f.assessmentSourceFixture, f.in)
	f.firstWave(t)
	f.wave(t, 5, 6)
	f.run(t)
	r := f.assertLevel(t, 1)
	ctx := t.Context()
	if _, e := f.repo.CreateGatewayTask(ctx, f.ws.ID, f.user.ID, task); !errors.Is(e, ErrForbidden) {
		t.Fatal("agent task created during restriction", e)
	}
	if _, e := f.repo.GatewayTaskLeasePreflight(ctx, f.ws.Slug, f.in.TokenHash, "test-agent"); !errors.Is(e, ErrForbidden) {
		t.Fatal("restricted preflight", e)
	}
	next := f.rotate(t, 2)
	if next.in.RepairRevision != r.ID {
		t.Fatal("missing text repair")
	}
	for _, kind := range []string{"tool", "rag", "model", "sensitive", "agent", "prior_epoch"} {
		in := next.in
		switch kind {
		case "tool":
			in.Kind, in.ToolID, in.Action = "tool", "tool", "update"
		case "rag":
			in.Kind = "rag"
		case "model":
			in.MaxOutputTokens = 1023
		case "sensitive":
			in.SourceDigests = []string{gatewayDigest("synthetic")}
		case "agent":
			in.TaskID = "agent"
		case "prior_epoch":
			in.RepairRevision = 0
		}
		if _, e := f.repo.AuthorizeGateway(ctx, in); !errors.Is(e, ErrForbidden) {
			t.Fatalf("restriction %s: %v", kind, e)
		}
	}
	grant, e := next.repo.AuthorizeGateway(ctx, next.in)
	defenseOK(t, e)
	repeated, e := next.repo.AuthorizeGateway(ctx, next.in)
	if e != nil || !repeated.Replayed || grant.ReservationID != repeated.ReservationID {
		t.Fatal("idempotent request charged again", e)
	}
	third := f.rotate(t, 3)
	third.in.RequestID = "separate-rotation-0002"
	if _, e = third.repo.AuthorizeGateway(ctx, third.in); !errors.Is(e, ErrGatewayRate) {
		t.Fatal("parallel requests crossed binding", e)
	}
	defenseOK(t, f.repo.SettleGateway(ctx, gatewayTestSettlement(next.in, grant, true, "succeeded")))
	g, e := third.repo.AuthorizeGateway(ctx, third.in)
	defenseOK(t, e)
	defenseOK(t, f.repo.SettleGateway(ctx, gatewayTestSettlement(third.in, g, true, "succeeded")))
	fourth := f.rotate(t, 4)
	fourth.in.RequestID = "separate-rotation-0003"
	if _, e = fourth.repo.AuthorizeGateway(ctx, fourth.in); !errors.Is(e, ErrGatewayRate) {
		t.Fatal("rotation reset rate budget", e)
	}
	other := f.static
	other.RequestID = "healthy-account-0004"
	_, e = f.repo.AuthorizeGateway(ctx, other)
	defenseOK(t, e)
}

func TestSpearEscalationAfterTokenReplacement(t *testing.T) {
	for _, veto := range []bool{false, true} {
		t.Run(fmt.Sprintf("healthy=%t", veto), func(t *testing.T) {
			f := newTierFixture(t, "dedicated")
			f.firstWave(t)
			f.wave(t, 5, 6)
			f.run(t)
			first := f.assertLevel(t, 1)
			// More evidence on the same token causes a new, independently evaluated decision.
			f.wave(t, 7, 8)
			f.run(t)
			second := f.assertLevel(t, 2)
			if first.ID == second.ID {
				t.Fatal("previous decision overwritten")
			}
			next := f.rotate(t, 2)
			// The replacement first retries the previous credential's requests.
			// Retries must neither vote nor consume the replacement's observation.
			next.reportLevel(t, 11, 7)
			next.reportLevel(t, 12, 8)
			f.run(t)
			f.assertLevel(t, 2)
			if veto {
				_, err := next.repo.AuthorizeGateway(t.Context(), next.in)
				defenseOK(t, err)
			}
			next.wave(t, 9, 10)
			f.run(t)
			if veto {
				f.assertLevel(t, 2)
				f.rotate(t, 3)
			} else {
				third := f.assertLevel(t, 3)
				if third.CredentialCount != 2 || third.Hits != 10 {
					t.Fatal(third)
				}
				f.forbidIssue(t)
				if _, e := next.resolveLevel(t.Context()); !errors.Is(e, ErrForbidden) {
					t.Fatal("replacement credential remained usable", e)
				}
				if e := f.repo.ActOnSpear(t.Context(), f.ws.ID, f.user.ID, SpearCommand{Action: "stop", ID: first.ID}); !errors.Is(e, ErrConflict) {
					t.Fatal("stale release", e)
				}
				f.forbidIssue(t)
			}
		})
	}
}

// Move the entire committed test history together. Production enforcement
// always compares the absolute deadlines against the database clock.
func (f spearFixture) ageResponse(t *testing.T, seconds int) {
	t.Helper()
	f.exec(t, `UPDATE plume.spear_guards SET created_at=created_at-make_interval(secs=>$2),
 expires_at=expires_at-make_interval(secs=>$2),executed_at=executed_at-make_interval(secs=>$2),
 response_until=response_until-make_interval(secs=>$2),recovery_until=recovery_until-make_interval(secs=>$2)
 WHERE workspace_id=$1 AND executed_at IS NOT NULL`, seconds)
	f.exec(t, `UPDATE plume.ai_defense_holds SET started_at=started_at-make_interval(secs=>$2),until_at=until_at-make_interval(secs=>$2)
 WHERE workspace_id=$1`, seconds)
	f.exec(t, `UPDATE plume.ai_defense_evidence SET received_at=received_at-make_interval(secs=>$2),observed_at=observed_at-make_interval(secs=>$2)
 WHERE workspace_id=$1`, seconds)
	f.exec(t, `UPDATE plume.ai_gateway_credentials SET created_at=created_at-make_interval(secs=>$2),expires_at=expires_at-make_interval(secs=>$2)
 WHERE workspace_id=$1 AND workload_binding_id=$3`, seconds, f.binding.ID)
}
func TestSpearAutomaticRecoveryAndRecurrence(t *testing.T) {
	f := newTierFixture(t, "dedicated")
	f.firstWave(t)
	f.wave(t, 5, 10)
	f.run(t)
	f.assertLevel(t, 3)
	f.ageResponse(t, 305)
	if f.assertLevel(t, 3).State != "recovering" {
		t.Fatal("expected staged recovery")
	}
	next := f.rotate(t, 2)
	if next.identity.RepairRevision == 0 {
		t.Fatal("unrestricted token issued during recovery")
	}
	f.ageResponse(t, 190)
	f.assertLevel(t, 0)
	next = f.rotate(t, 3)
	if next.identity.RepairRevision != 0 {
		t.Fatal("failed to expire autonomously")
	}
	next.wave(t, 21, 24)
	next.exec(t, `UPDATE plume.ai_gateway_credentials SET created_at=created_at-interval '20 seconds',expires_at=expires_at-interval '20 seconds' WHERE workspace_id=$1 AND id=$2`, next.identity.CredentialID)
	next.exec(t, `UPDATE plume.ai_defense_evidence SET observed_at=observed_at-interval '20 seconds',received_at=received_at-interval '20 seconds' WHERE workspace_id=$1 AND credential_id=$2`, next.identity.CredentialID)
	next.exec(t, `UPDATE plume.spear_guards SET created_at=created_at-interval '20 seconds' WHERE workspace_id=$1 AND credential_id=$2`, next.identity.CredentialID)
	next.reportLevel(t, 25, 25)
	f.run(t)
	f.assertLevel(t, 0)
	next.reportLevel(t, 26, 26)
	next.exec(t, `UPDATE plume.spear_guards SET next_run_at=clock_timestamp() WHERE workspace_id=$1 AND next_run_at IS NOT NULL`)
	f.run(t)
	r := next.assertLevel(t, 4)
	if r.PreviousIncidents != 1 || r.Hits != 6 {
		t.Fatal("old receipts were counted again", r)
	}
	next.forbidIssue(t)
}
