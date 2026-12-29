package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestSpearRequiresEveryGate(t *testing.T) {
	all := spearFacts{
		scope: true, identity: true, gateway: true, credential: true, incident: true, fresh: true, trigger: 1,
		sustained: true, hits: 6, injections: 4, abuses: 2, nodes: 2, quiet: true, impact: true, budget: true,
	}
	if !all.allow() || (spearFacts{}).allow() {
		t.Fatal("unexpected all-pass or empty decision")
	}
	for key, remove := range map[string]func(*spearFacts){
		"scope":     func(f *spearFacts) { f.scope = false },
		"identity":  func(f *spearFacts) { f.identity = false },
		"impact":    func(f *spearFacts) { f.impact = false },
		"lineage":   func(f *spearFacts) { f.credential = false },
		"proof":     func(f *spearFacts) { f.incident = false },
		"sustained": func(f *spearFacts) { f.trigger = 0 },
		"severity":  func(f *spearFacts) { f.hits = 5 },
		"diversity": func(f *spearFacts) { f.nodes = 1 },
		"quiet":     func(f *spearFacts) { f.quiet = false },
		"budget":    func(f *spearFacts) { f.budget = false },
	} {
		oneMissing := all
		remove(&oneMissing)
		gates := oneMissing.decision().Gates
		if oneMissing.allow() || len(gates) != 10 {
			t.Fatalf("missing %s gate: %+v", key, gates)
		}
		passed := 0
		for _, g := range gates {
			if g.Passed {
				passed++
			} else if g.Key != key {
				t.Fatalf("expected %s veto, got %s", key, g.Key)
			}
		}
		if passed != 9 {
			t.Fatalf("%s veto left %d passing gates", key, passed)
		}
	}
}

type spearFixture struct {
	assessmentSourceFixture
	in, static GatewayAuthorizeInput
	identity   GatewayIdentity
	binding    GatewayWorkloadBinding
	sign       func(string) string
	nodes      [2]NodeIssue
	sources    [2]context.Context
}

func newSpearFixture(t *testing.T) spearFixture {
	t.Helper()
	base, static := gatewayTestSetup(t, 10000, 100, 10000)
	f := spearFixture{assessmentSourceFixture: base, static: static}
	f.binding, f.sign = workloadStoreFixture(t, base)
	ctx := t.Context()
	token, err := f.repo.ExchangeGatewayWorkloadToken(ctx, f.ws.Slug, f.binding.ID, f.sign("spear-workload-0001"))
	defenseOK(t, err)
	f.in = workloadAuthorizeInput(static, token.Token)
	f.identity, err = f.repo.ResolveGateway(ctx, GatewayResolveInput{WorkspaceSlug: f.ws.Slug, TokenHash: f.in.TokenHash})
	defenseOK(t, err)
	for i := range f.nodes {
		name := fmt.Sprintf("spear-gateway-%d", i)
		digest := gatewayDigest(name + f.ws.Slug)
		f.nodes[i], err = f.repo.IssueNodeKey(ctx, f.ws.ID, f.user.ID, 0, 0, name, "gateway", digest, 1, 0)
		defenseOK(t, err)
		f.sources[i], err = f.repo.AuthenticateNode(ctx, f.ws.Slug, digest, "gateway", gatewayDigest(name), false)
		defenseOK(t, err)
	}
	// Only move the fixture's clocks. Every denial still goes through the
	// registered node, signed gateway receipt and ordinary correlation paths.
	f.ageCredential(t)
	f.exec(t, `UPDATE plume.node_registrations SET created_at=created_at-interval '40 seconds' WHERE workspace_id=$1`)
	return f
}

func (f spearFixture) ageCredential(t *testing.T) {
	t.Helper()
	f.exec(t, `UPDATE plume.ai_gateway_credentials SET created_at=created_at-interval '40 seconds',
	 expires_at=expires_at-interval '40 seconds' WHERE workspace_id=$1 AND id=$2`, f.identity.CredentialID)
}

func (f spearFixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	_, err := f.pool.Exec(t.Context(), query, append([]any{f.ws.ID}, args...)...)
	defenseOK(t, err)
}

func (f spearFixture) deny(t *testing.T, ctx context.Context, n int, at time.Time, tool bool) ResultReceipt {
	t.Helper()
	id, rev := f.identity.CredentialID, f.identity.ConfigRevision
	env, _ := defenseDenial(f.in, id, rev, n, at)
	if tool {
		env.Result.Kind, env.Result.Code = "tool", "tool_argument_denied"
	}
	proof := aisecurity.GatewayDenialRequestProof(f.in.TokenHash, f.ws.Slug, f.in.CatalogDigest, id, rev, env.Result, fmt.Sprintf("spear-request-%016d", n))
	if proof == "" {
		t.Fatal("missing gateway proof")
	}
	got, err := f.repo.ReceiveGatewayResultWithProof(ctx, f.ws.Slug, env, proof)
	defenseOK(t, err)
	return got
}

func (f spearFixture) record(t *testing.T, actor int64, state string) SpearRecord {
	t.Helper()
	v, err := f.repo.Spear(t.Context(), f.ws.ID, actor)
	defenseOK(t, err)
	if len(v.Records) != 1 || !v.Records[0].Automatic || v.Records[0].State != state || len(v.Records[0].Gates) != 10 {
		t.Fatalf("expected one automatic %s record with ten gates, got %+v", state, v.Records)
	}
	return v.Records[0]
}

func (f spearFixture) holds(t *testing.T, want int) {
	t.Helper()
	var n int
	defenseOK(t, f.pool.QueryRow(t.Context(), `SELECT count(*) FROM plume.ai_defense_holds WHERE workspace_id=$1`, f.ws.ID).Scan(&n))
	if n != want {
		t.Fatalf("committed %d holds, want %d", n, want)
	}
}

func (f spearFixture) run(t *testing.T) {
	t.Helper()
	_, err := f.repo.RunDueSpear(t.Context(), 10)
	defenseOK(t, err)
}

// Each node reports both signals. Only event time and receipt time are shifted
// together to simulate two waves without slowing the test down with sleeps.
func (f spearFixture) burst(t *testing.T, variant string) ResultReceipt {
	t.Helper()
	var last ResultReceipt
	for i, node := range []int{0, 1, 1, 0, 0, 1} {
		tool := i == 1 || i == 3
		switch variant {
		case "one_node":
			node = 0
		case "split_signals":
			node = 0
			if tool {
				node = 1
			}
		case "one_signal":
			tool = false
		case "five":
			if i == 4 {
				continue
			}
		}
		at := f.dbNow(t)
		event := int(f.identity.CredentialID)*10 + i + 1
		last = f.deny(t, f.sources[node], event, at, tool)
		if variant == "one_node" && !f.deny(t, f.sources[1], event, at, tool).Replayed {
			t.Fatal("replaying the same receipt at another node made it a second observation")
		}
		if i == 2 && variant == "scheduled" {
			f.run(t)
			f.holds(t, 0)
			f.record(t, f.user.ID, "watching")
			f.exec(t, `UPDATE plume.spear_guards SET next_run_at=clock_timestamp() WHERE workspace_id=$1`)
		}
		if i == 2 && variant != "short_burst" {
			f.exec(t, `UPDATE plume.ai_defense_evidence SET observed_at=observed_at-interval '20 seconds',
			 received_at=received_at-interval '20 seconds' WHERE workspace_id=$1 AND credential_id=$2`, f.identity.CredentialID)
			f.exec(t, `UPDATE plume.spear_guards SET created_at=created_at-interval '20 seconds' WHERE workspace_id=$1 AND credential_id=$2`, f.identity.CredentialID)
		}
	}
	return last
}

func TestSpearAutomaticIsolationAndEmergencyRelease(t *testing.T) {
	f := newSpearFixture(t)
	ctx, ws, owner, s := t.Context(), f.ws.ID, f.user.ID, f.repo
	operator := gatewayTestMember(t, f.assessmentSourceFixture, "operator")
	reviewer := gatewayTestMember(t, f.assessmentSourceFixture, "reviewer")
	trigger := f.burst(t, "")
	record := f.record(t, owner, "watching")
	if record.CanStop {
		t.Fatal("pre-execution human control was exposed")
	}
	f.holds(t, 0)
	for _, action := range []string{"request", "approve", "execute", "stop"} {
		if e := s.ActOnSpear(ctx, ws, owner, SpearCommand{Action: action, ID: record.ID}); e == nil {
			t.Fatalf("accepted manual %q during automatic evaluation", action)
		}
	}
	var workers sync.WaitGroup
	for range 4 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			if _, e := s.RunDueSpear(ctx, 10); e != nil {
				t.Error(e)
			}
		}()
	}
	workers.Wait()
	f.holds(t, 1)
	active := f.record(t, owner, "active")
	if !active.CanStop || active.Nodes != 2 || active.Hits != 6 || active.Injections != 4 || active.ToolAbuses != 2 || active.EnforcedAt != nil {
		t.Fatal(active)
	}
	seen := map[string]bool{}
	for _, g := range active.Gates {
		if !g.Passed || g.Key == "" || seen[g.Key] {
			t.Fatalf("invalid execution snapshot: %+v", active.Gates)
		}
		seen[g.Key] = true
	}
	var automatic bool
	defenseOK(t, f.pool.QueryRow(ctx, `SELECT s.automatic AND s.requested_by IS NULL AND s.approved_by IS NULL AND s.armed_at IS NULL
	 AND h.actor_id=0 AND h.credential_id=k.id AND h.trigger_ref=$2 AND h.until_at<=k.expires_at
	 AND h.until_at-h.started_at<=interval '5 minutes'
	 FROM plume.spear_guards s JOIN plume.ai_defense_holds h ON h.workspace_id=s.workspace_id AND s.hold_id=h.id
	 JOIN plume.ai_gateway_credentials k ON k.workspace_id=s.workspace_id AND k.id=s.credential_id
	 WHERE s.workspace_id=$1`, ws, trigger.ID).Scan(&automatic))
	if !automatic {
		t.Fatal("hold attribution, trigger or expiry missing")
	}
	_, err := s.ResolveGateway(ctx, GatewayResolveInput{WorkspaceSlug: f.ws.Slug, TokenHash: f.static.TokenHash})
	defenseOK(t, err)
	if _, err = s.AuthorizeGateway(ctx, f.in); !errors.Is(err, ErrForbidden) {
		t.Fatal("gateway ignored isolation", err)
	}
	if f.record(t, reviewer, "active").EnforcedAt == nil {
		t.Fatal("missing denial witness")
	}
	stop := SpearCommand{Action: "stop", ID: active.ID}
	if err = s.ActOnSpear(ctx, ws, operator, stop); !errors.Is(err, ErrForbidden) {
		t.Fatal("operator ended isolation", err)
	}
	other := assessmentSourceTestStore(t)
	if err = s.ActOnSpear(ctx, other.ws.ID, other.user.ID, stop); err == nil {
		t.Fatal("release crossed workspaces")
	}
	held, err := s.DefenseCaseDetail(ctx, ws, owner, active.CaseID, trigger.ID)
	defenseOK(t, err)
	defenseOK(t, s.ActOnSpear(ctx, ws, reviewer, stop))
	if e := s.ActOnDefenseCase(ctx, ws, owner, active.CaseID, DefenseCommand{Action: "hold", CredentialID: active.CredentialID, Revision: held.Item.Revision, Minutes: 1}); !errors.Is(e, ErrConflict) {
		t.Fatal("stale manual command after emergency release", e)
	}
	f.record(t, owner, "released")
	_, err = s.AuthorizeGateway(ctx, f.in)
	defenseOK(t, err)
	f.run(t)
	f.holds(t, 1)
}

func TestSpearRejectsUnattributedSources(t *testing.T) {
	for _, kind := range []string{"static", "legacy", "unregistered", "unsigned", "old_proof"} {
		t.Run(kind, func(t *testing.T) {
			f := newSpearFixture(t)
			ctx := t.Context()
			if kind == "static" {
				f.in = f.static
				var e error
				f.identity, e = f.repo.ResolveGateway(ctx, GatewayResolveInput{WorkspaceSlug: f.ws.Slug, TokenHash: f.static.TokenHash})
				defenseOK(t, e)
			}
			if kind == "legacy" {
				legacy, e := f.repo.AuthenticateNode(ctx, f.ws.Slug, "", "gateway", "", true)
				defenseOK(t, e)
				f.sources = [2]context.Context{legacy, legacy}
			}
			if kind == "unregistered" {
				f.sources = [2]context.Context{ctx, ctx}
			}
			if kind == "old_proof" {
				env, proof := defenseDenial(f.in, f.identity.CredentialID, f.identity.ConfigRevision, 1, f.dbNow(t))
				_, e := f.repo.ReceiveGatewayResultWithProof(f.sources[0], f.ws.Slug, env, proof)
				defenseOK(t, e)
			} else if kind == "unsigned" {
				env, _ := defenseDenial(f.in, f.identity.CredentialID, f.identity.ConfigRevision, 1, f.dbNow(t))
				_, e := f.repo.ReceiveGatewayResult(f.sources[0], f.ws.Slug, env)
				defenseOK(t, e)
			} else {
				f.burst(t, "")
			}
			f.run(t)
			f.holds(t, 0)
			view, e := f.repo.Spear(ctx, f.ws.ID, f.user.ID)
			defenseOK(t, e)
			if len(view.Records) != 0 {
				t.Fatal("unverified evidence opened a watch", view.Records)
			}
		})
	}
}

func TestSpearRechecksBeforeExecution(t *testing.T) {
	for _, veto := range []string{
		"tenant", "second_token", "gateway", "credential", "incident", "late", "five", "one_signal", "one_node", "split_signals",
		"quiet", "budget", "short_burst", "expired", "catalog", "rebind", "revoke_node", "rotate_node", "revoke_binding",
	} {
		t.Run(veto, func(t *testing.T) {
			f := newSpearFixture(t)
			ctx, ws, owner, s := t.Context(), f.ws.ID, f.user.ID, f.repo
			f.burst(t, veto)
			r := f.record(t, owner, "watching")
			switch veto {
			case "tenant":
				f.exec(t, `UPDATE plume.tenants SET paused=true,revision=revision+1 WHERE id=(SELECT tenant_id FROM plume.workspaces WHERE id=$1)`)
			case "second_token":
				_, e := s.ExchangeGatewayWorkloadToken(ctx, f.ws.Slug, f.binding.ID, f.sign("spear-workload-0002"))
				defenseOK(t, e)
			case "gateway":
				_, e := s.SaveGatewayConfig(ctx, ws, owner, f.identity.ConfigRevision, gatewayTestConfig(10000, 100, 10000))
				defenseOK(t, e)
			case "credential":
				defenseOK(t, s.RevokeGatewayCredential(ctx, ws, owner, r.CredentialID))
			case "incident":
				item, e := s.DefenseCaseDetail(ctx, ws, owner, r.CaseID, 0)
				defenseOK(t, e)
				defenseOK(t, s.ActOnDefenseCase(ctx, ws, owner, r.CaseID, DefenseCommand{Action: "benign", Revision: item.Item.Revision}))
			case "late":
				f.exec(t, `UPDATE plume.ai_defense_evidence SET observed_at=received_at-interval '11 seconds' WHERE workspace_id=$1`)
			case "quiet":
				_, e := s.AuthorizeGateway(ctx, f.in)
				defenseOK(t, e)
			case "budget":
				proposal := DefenseProposal{Settings: DefenseSettings{Mode: "protect", Credentials: []int64{r.CredentialID},
					Isolate: true, Threshold: 2, WindowMinutes: 5, HoldMinutes: 3, HourlyLimit: 1}}
				preview, e := s.PreviewDefense(ctx, ws, owner, proposal)
				defenseOK(t, e)
				proposal.Confirmation = preview.Confirmation
				_, e = s.SaveDefense(ctx, ws, owner, proposal)
				defenseOK(t, e)
			case "expired":
				f.exec(t, `UPDATE plume.spear_guards SET expires_at=clock_timestamp()-interval '1 second' WHERE workspace_id=$1`)
			case "catalog":
				f.exec(t, `INSERT INTO plume.ai_security_configurations(workspace_id,configuration,updated_by) VALUES ($1,$2,$3)`, aisecurity.DefaultConfig(), owner)
			case "rebind":
				f.exec(t, `INSERT INTO plume.ai_gateway_task_lease_changes(workspace_id,task_id,operation_id,intent_digest,mode,changed_task_ids,
				 actor_id,reason,before_digest,after_digest,changes) VALUES ($1,'t','op','intent','rebind',ARRAY['t'],$2,'rotation','previous','current',$3)`,
					owner, []TaskLeaseApplied{{TaskID: "t", OldCredentialID: r.CredentialID, NewCredentialID: r.CredentialID + 1, OldLeaseRevision: 1, NewLeaseRevision: 2}})
			case "revoke_node":
				defenseOK(t, s.RevokeNode(ctx, ws, owner, f.nodes[1].ID, f.nodes[1].Revision))
			case "rotate_node":
				_, e := s.IssueNodeKey(ctx, ws, owner, f.nodes[1].ID, f.nodes[1].Revision, "", "", gatewayDigest(f.ws.Slug+"rotate"), 1, 5)
				defenseOK(t, e)
			case "revoke_binding":
				_, e := s.RevokeGatewayWorkload(ctx, ws, owner, f.binding.ID, f.binding.Revision)
				defenseOK(t, e)
			}
			f.run(t)
			f.holds(t, 0)
		})
	}
}

// Admissions check the actual deadline even when the maintenance worker has
// not written an expiry event. Early expiry still consumes the hourly budget.
func TestSpearExpiryBudgetAndTargetIsolation(t *testing.T) {
	f := newSpearFixture(t)
	ctx, s, ws, owner := t.Context(), f.repo, f.ws.ID, f.user.ID
	f.burst(t, "scheduled")
	f.run(t)
	active := f.record(t, owner, "active")
	f.exec(t, `UPDATE plume.ai_defense_holds SET started_at=started_at-interval '11 minutes',until_at=until_at-interval '11 minutes' WHERE workspace_id=$1`)
	_, e := s.ResolveGateway(ctx, GatewayResolveInput{WorkspaceSlug: f.ws.Slug, TokenHash: f.in.TokenHash})
	defenseOK(t, e)
	expired := f.record(t, owner, "expired")
	if expired.CanStop || expired.Hits != 6 {
		t.Fatal("incorrect expired record", expired)
	}
	if e = s.ActOnSpear(ctx, ws, owner, SpearCommand{Action: "stop", ID: active.ID}); !errors.Is(e, ErrConflict) {
		t.Fatal("stale release succeeded", e)
	}
	f.deny(t, f.sources[0], 7, f.dbNow(t), false)
	f.run(t)
	f.holds(t, 1)

	// A separate binding has its own observation window but the workspace
	// budget must still veto it even when the original hold has ended.
	f.binding, f.sign = workloadStoreFixture(t, f.assessmentSourceFixture, "other")
	token, e := s.ExchangeGatewayWorkloadToken(ctx, f.ws.Slug, f.binding.ID, f.sign("spear-workload-0003"))
	defenseOK(t, e)
	f.in = workloadAuthorizeInput(f.static, token.Token)
	f.identity, e = s.ResolveGateway(ctx, GatewayResolveInput{WorkspaceSlug: f.ws.Slug, TokenHash: f.in.TokenHash})
	defenseOK(t, e)
	f.ageCredential(t)
	f.burst(t, "")
	v, e := s.Spear(ctx, ws, owner)
	defenseOK(t, e)
	if len(v.Records) != 2 || v.Records[0].CredentialID != f.identity.CredentialID || v.Records[0].Hits != 6 {
		t.Fatal("second workload missing", v.Records)
	}
	for _, gate := range v.Records[0].Gates {
		if gate.Passed == (gate.Key == "budget") {
			t.Fatal("expected only the hourly budget to veto the new workload", gate)
		}
	}
	f.run(t)
	f.holds(t, 1)
}
