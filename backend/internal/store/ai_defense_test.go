package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/aiobserve"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func defenseOK(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func TestDefenseObserverAndCorrelation(t *testing.T) {
	f := assessmentSourceTestStore(t)
	other := assessmentSourceTestStore(t)
	ctx, ws, actor, s := t.Context(), f.ws.ID, f.user.ID, f.repo
	digest := gatewayDigest(ws)
	src, e := s.CreateAIObserver(ctx, ws, actor, AIObserverInput{"本地观测", "listen", true}, digest)
	defenseOK(t, e)
	defenseOK(t, s.PreflightFeed(ctx, digest, agentpoll.Scope{Channel: "ai_observer"}))
	if e = s.PreflightFeed(ctx, digest, agentpoll.Scope{Channel: "gateway"}); e == nil {
		t.Fatal("cross channel token")
	}
	x := aiobserve.Event{ID: strings.Repeat("1", 32), Trace: strings.Repeat("2", 32), Format: "otlp_trace", Framework: "langgraph", Operation: "retrieval", Signal: "none", Outcome: "succeeded", Inspection: "metadata", Provider: "other", ObservedMS: time.Now().Add(-time.Minute).UnixMilli()}
	y := x
	y.ID = strings.Repeat("c", 32)
	y.Operation = "tool"
	y.Signal = "sensitive_tool"
	y.Outcome = "denied"
	y.ObservedMS++
	y.Categories = []string{"national_id"}
	z := y
	z.ID = strings.Repeat("d", 32)
	z.ObservedMS++
	batch := aiobserve.Batch{Version: 1, Events: []aiobserve.Event{x, y, z, y}}
	receipt, e := s.ReceiveAIObservations(ctx, digest, batch)
	defenseOK(t, e)
	if !batch.Verify(receipt) || receipt.Received != 3 {
		t.Fatal(receipt)
	}
	receipt, e = s.ReceiveAIObservations(ctx, digest, batch)
	defenseOK(t, e)
	if !batch.Verify(receipt) || receipt.Duplicate != 4 {
		t.Fatal(receipt)
	}
	z.Outcome = "masked"
	x.ID = strings.Repeat("5", 32)
	if _, e = s.ReceiveAIObservations(ctx, digest, aiobserve.Batch{Version: 1, Events: []aiobserve.Event{x, z}}); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	view, e := s.DefenseOverview(ctx, ws, actor)
	defenseOK(t, e)
	if len(view.Trend) != 24 || view.Metrics.Observations != 3 || view.Metrics.Alerts != 2 || view.Metrics.ReportedDenied != 2 || view.Metrics.Blocked != 0 || view.Observers[0].Count != 3 || len(view.Holds) != 0 {
		t.Fatal(view)
	}
	cases, e := s.DefenseCases(ctx, ws, actor, DefenseFilter{State: "active", Lane: "data", Page: 1, Limit: 10})
	defenseOK(t, e)
	if cases.Total != 1 || len(cases.Items) != 1 || cases.Items[0].Hits != 2 {
		t.Fatal(cases)
	}
	first := cases.Items[0]
	if _, e = s.DefenseCaseDetail(ctx, other.ws.ID, other.user.ID, first.ID, 0); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	if _, e = s.DefenseOverview(ctx, ws, other.user.ID); e == nil {
		t.Fatal("foreign tenant")
	}
	digest2 := gatewayDigest(other.ws.ID)
	_, e = s.CreateAIObserver(ctx, ws, actor, AIObserverInput{"导入", "import", false}, digest2)
	defenseOK(t, e)
	_, e = s.ReceiveAIObservations(ctx, digest2, batch)
	defenseOK(t, e)
	detail, e := s.DefenseCaseDetail(ctx, ws, actor, first.ID, 0)
	defenseOK(t, e)
	if len(detail.Trace) != 3 || len(detail.Evidence) != 2 || detail.Trace[0].Operation != "retrieval" {
		t.Fatal(detail)
	}
	raw, _ := json.Marshal(detail)
	if strings.Contains(string(raw), y.Trace) || strings.Contains(string(raw), y.ID) {
		t.Fatal("private reference exposed")
	}
	if e = s.ActOnDefenseCase(ctx, ws, actor, first.ID, DefenseCommand{Revision: 1, Action: "hold", CredentialID: 1, Minutes: 5}); !errors.Is(e, ErrForbidden) {
		t.Fatal(e)
	}
	defenseOK(t, s.ActOnDefenseCase(ctx, ws, actor, first.ID, DefenseCommand{Revision: 1, Action: "acknowledge"}))
	if e = s.ActOnDefenseCase(ctx, ws, actor, first.ID, DefenseCommand{Revision: 1, Action: "mitigated"}); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	defenseOK(t, s.ActOnDefenseCase(ctx, ws, actor, first.ID, DefenseCommand{Revision: 2, Action: "mitigated"}))
	_, e = f.pool.Exec(ctx, `UPDATE plume.ai_observer_sources SET created_at=now()-interval '10 minutes' WHERE id=$1`, src.ID)
	defenseOK(t, e)
	for range 2 {
		defenseOK(t, s.MaintainDefense(ctx))
	}
	view, e = s.DefenseOverview(ctx, ws, actor)
	defenseOK(t, e)
	if view.Metrics.Coverage != 1 || view.Metrics.Data != 1 {
		t.Fatal(view.Metrics)
	}
	defenseOK(t, s.RecordListenerHeartbeat(ctx, digest, agentpoll.ListenerHeartbeat{Channel: "ai_observer", State: "listening", ObservedAt: time.Now()}))
	defenseOK(t, s.MaintainDefense(ctx))
	view, e = s.DefenseOverview(ctx, ws, actor)
	defenseOK(t, e)
	if view.Metrics.Coverage != 0 {
		t.Fatal(view.Metrics)
	}
	defenseOK(t, s.RevokeAIObserver(ctx, ws, actor, src.ID))
	if _, e = s.ReceiveAIObservations(ctx, digest, batch); !errors.Is(e, ErrAutomationUnauthorized) {
		t.Fatal(e)
	}
}

func defenseDenial(in GatewayAuthorizeInput, id, revision int64, n int, ts time.Time) (aisecurity.ResultEnvelope, string) {
	r := aisecurity.Result{EventID: fmt.Sprintf("%032x", n), Stage: "decision", Kind: "model", Decision: "deny", Code: "context_instruction_input_denied", Execution: aisecurity.Execution{Outcome: "not_attempted"}, ObservedAt: ts.UTC()}
	return aisecurity.ResultEnvelope{Version: 1, Result: r}, aisecurity.GatewayDenialProof(in.TokenHash, in.WorkspaceSlug, in.CatalogDigest, id, revision, r)
}
func TestDefensePolicySimulationIsolationRollback(t *testing.T) {
	f, in := gatewayTestSetup(t, 10000, 100, 10000)
	s, ws, a, ctx := f.repo, f.ws.ID, f.user.ID, t.Context()
	resolve := func() (GatewayIdentity, error) {
		return s.ResolveGateway(ctx, GatewayResolveInput{WorkspaceSlug: f.ws.Slug, TokenHash: in.TokenHash})
	}
	identity, e := resolve()
	defenseOK(t, e)
	id := identity.CredentialID
	d := DefenseProposal{Settings: DefenseSettings{Mode: "simulate", Credentials: []int64{id}, Threshold: 2, Isolate: true, WindowMinutes: 5, HoldMinutes: 3, HourlyLimit: 1}}
	view, e := s.DefenseOverview(ctx, ws, a)
	defenseOK(t, e)
	if len(view.Credentials) != 1 || !view.Credentials[0].Repairable || view.Policy.Settings.Mode != "monitor" || !view.Policy.Current {
		t.Fatal(view)
	}
	submit := func(n int, ts time.Time) (ResultReceipt, error) {
		v, h := defenseDenial(in, id, identity.ConfigRevision, n, ts)
		return s.ReceiveGatewayResultWithProof(ctx, f.ws.Slug, v, h)
	}
	for i := range 2 {
		_, e = submit(i+1, time.Now())
		defenseOK(t, e)
	}
	pre, e := s.PreviewDefense(ctx, ws, a, d)
	defenseOK(t, e)
	if pre.WouldHold != 1 || pre.BoundDenials != 2 {
		t.Fatal(pre)
	}
	d.Confirmation = pre.Confirmation
	changed := d
	changed.Settings.Mode = "protect"
	if _, e = s.SaveDefense(ctx, ws, a, changed); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	policy, e := s.SaveDefense(ctx, ws, a, d)
	defenseOK(t, e)
	if !policy.Current || policy.Revision != 1 {
		t.Fatal(policy)
	}
	for i := range 2 {
		_, e = submit(i+10, time.Now())
		defenseOK(t, e)
	}
	view, e = s.DefenseOverview(ctx, ws, a)
	defenseOK(t, e)
	if len(view.Holds) != 0 || view.Actions[0].Action != "would_hold" {
		t.Fatal(view.Actions, view.Holds)
	}
	d.Settings.Mode = "protect"
	d.Settings.RepairText = true
	d.Revision = policy.Revision
	d.Confirmation = ""
	pre, e = s.PreviewDefense(ctx, ws, a, d)
	defenseOK(t, e)
	d.Confirmation = pre.Confirmation
	policy, e = s.SaveDefense(ctx, ws, a, d)
	defenseOK(t, e)
	x, e := resolve()
	defenseOK(t, e)
	if x.RepairRevision != policy.Revision || x.RepairRevision != 2 {
		t.Fatal(x)
	}
	if _, e = s.AuthorizeGateway(ctx, in); !errors.Is(e, ErrForbidden) {
		t.Fatal("old node", e)
	}
	in.RepairRevision = x.RepairRevision
	grant, e := s.AuthorizeGateway(ctx, in)
	defenseOK(t, e)
	_, e = submit(29, time.Now().Add(-time.Hour))
	defenseOK(t, e)
	v, h := defenseDenial(in, id, identity.ConfigRevision, 30, time.Now())
	v.Result.Code = "document_acl_denied"
	if _, e = s.ReceiveGatewayResultWithProof(ctx, f.ws.Slug, v, h); !errors.Is(e, ErrForbidden) {
		t.Fatal("forged", e)
	}
	_, e = s.ReceiveGatewayResult(ctx, f.ws.Slug, v)
	defenseOK(t, e)
	v, h = defenseDenial(in, id, identity.ConfigRevision, 31, time.Now())
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.ReceiveGatewayResultWithProof(ctx, f.ws.Slug, v, h); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	_, e = resolve()
	defenseOK(t, e)
	_, e = submit(32, time.Now())
	defenseOK(t, e)
	if _, e = s.AuthorizeGateway(ctx, in); !errors.Is(e, ErrForbidden) {
		t.Fatal("admission ignored", e)
	}
	admissions, e := s.DefenseProofs(ctx, ws, a, DefensePageFilter{Limit: 5})
	defenseOK(t, e)
	if len(admissions.Items) != 1 || admissions.Items[0].EnforcedAt == nil {
		t.Fatal("missing admission witness")
	}
	if _, e = resolve(); !errors.Is(e, ErrForbidden) {
		t.Fatal("hold ignored", e)
	}
	ok := aisecurity.ResultEnvelope{Version: 1, ReservationID: grant.ReservationID, Binding: grant.RequestDigest, Result: aisecurity.Result{Stage: "completed", Kind: "model", Decision: "allow", Code: "allowed", EventID: strings.Repeat("9", 32), ObservedAt: time.Now().UTC(), TextRepair: "both", Execution: aisecurity.Execution{Attempted: true, Outcome: "succeeded", HTTPStatus: 200}}}
	for range 2 {
		_, e = s.ReceiveGatewayResult(ctx, f.ws.Slug, ok)
		defenseOK(t, e)
	}
	view, e = s.DefenseOverview(ctx, ws, a)
	defenseOK(t, e)
	if len(view.Holds) != 1 || view.Metrics.Repairs != 1 {
		t.Fatal(view.Holds, view.Metrics)
	}
	hold := view.Holds[0]
	detail, e := s.DefenseCaseDetail(ctx, ws, a, hold.CaseID, 0)
	defenseOK(t, e)
	if len(detail.Proofs) != 1 || detail.Proofs[0].RestoredAt != nil || detail.Proofs[0].EnforcedAt == nil || !detail.Proofs[0].EnforcedAt.Equal(*admissions.Items[0].EnforcedAt) {
		t.Fatal("in-flight request or duplicate rejection rewrote hold evidence")
	}
	if detail.Item.Hold == nil || detail.Item.Hold.ID != hold.ID {
		t.Fatal(detail)
	}
	defenseOK(t, s.ActOnDefenseCase(ctx, ws, a, hold.CaseID, DefenseCommand{Revision: detail.Item.Revision, Action: "release", CredentialID: id, HoldID: hold.ID}))
	_, e = resolve()
	defenseOK(t, e)
	for i := range 3 {
		_, e = submit(i+40, time.Now())
		defenseOK(t, e)
	}
	_, e = resolve()
	defenseOK(t, e)
}
func TestDefenseLateCorrelatedSignals(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx, ws, actor, s := t.Context(), f.ws.ID, f.user.ID, f.repo
	key, other := gatewayDigest("chain-one"), gatewayDigest("chain-two")
	for i, k := range []string{key, other} {
		_, e := s.CreateAIObserver(ctx, ws, actor, AIObserverInput{fmt.Sprintf("链路%d", i), "import", false}, k)
		defenseOK(t, e)
	}
	event := aiobserve.Event{ID: strings.Repeat("1", 32), Trace: strings.Repeat("f", 32), Format: "otlp_trace", Operation: "tool", Framework: "mcp", Provider: "other", Signal: "sensitive_tool", Outcome: "succeeded", ObservedMS: time.Now().Add(-time.Minute).UnixMilli(), Inspection: "sampled", Categories: []string{"email", "phone"}}
	submit := func(k string, events ...aiobserve.Event) {
		_, e := s.ReceiveAIObservations(ctx, k, aiobserve.Batch{Version: 1, Events: events})
		defenseOK(t, e)
	}
	findings := func(n int) []DefenseCase {
		cases, e := s.DefenseCases(ctx, ws, actor, DefenseFilter{State: "active", Origin: "observer_chain", Page: 1, Limit: 10})
		defenseOK(t, e)
		if len(cases.Items) != n {
			t.Fatalf("got %d findings, want %d", len(cases.Items), n)
		}
		return cases.Items
	}
	submit(key, event)
	start := event
	start.ID = strings.Repeat("b", 32)
	start.ObservedMS -= 2000
	start.Operation, start.Signal, start.Framework = "retrieval", "sensitive_retrieval", "llamaindex"
	start.Categories = []string{"email"}
	submit(other, start)
	findings(0)
	later := start
	later.ObservedMS = event.ObservedMS + 100
	later.ID = strings.Repeat("c", 32)
	submit(key, later)
	findings(0)
	submit(key, start)
	submit(key, start, event)
	cases := findings(1)
	if cases[0].Signal != "retrieval_then_tool" || cases[0].Hits != 1 || cases[0].Priority != 1 || len(cases[0].Categories) != 1 || cases[0].Denied > 0 {
		t.Fatal(cases)
	}
	detail, e := s.DefenseCaseDetail(ctx, ws, actor, cases[0].ID, 0)
	defenseOK(t, e)
	if len(detail.Trace) != 3 || detail.Trace[1].ID != detail.TraceAnchor || len(detail.Evidence) != 1 {
		t.Fatal("trace")
	}
	// A late normal observation with an earlier business time must not
	// change which nodes were available when the finding was raised.
	extra := event
	extra.ID = strings.Repeat("6", 32)
	extra.ObservedMS -= 500
	extra.Operation, extra.Signal, extra.Categories = "agent", "none", nil
	submit(key, extra)
	anchored, e := s.DefenseCaseDetail(ctx, ws, actor, cases[0].ID, detail.TraceAnchor)
	defenseOK(t, e)
	if anchored.SnapshotAt == nil || len(anchored.Trace) != 4 || len(anchored.Later) != 1 || anchored.Later[0] != anchored.Trace[1].ID || anchored.Trace[1].Operation != "agent" {
		t.Fatal("late observation lost its receipt boundary", anchored.Later)
	}
	backlog := make([]aiobserve.Event, 70)
	for i := range backlog {
		backlog[i] = extra
		backlog[i].ID = fmt.Sprintf("%032x", i+800)
		backlog[i].ObservedMS -= int64(4000 + i)
	}
	submit(key, backlog...)
	long, e := s.DefenseCaseDetail(ctx, ws, actor, cases[0].ID, detail.TraceAnchor)
	defenseOK(t, e)
	if !long.TraceLimited || len(long.Trace) != 64 || len(long.Later) != 61 || long.Trace[62].ID != detail.TraceAnchor {
		t.Fatal("late arrivals displaced the original snapshot", len(long.Trace), len(long.Later))
	}
	inj, tool := event, event
	inj.Trace, tool.Trace = strings.Repeat("e", 32), strings.Repeat("e", 32)
	inj.ID, tool.ID = strings.Repeat("a", 32), strings.Repeat("3", 32)
	inj.Signal, inj.Operation, inj.ObservedMS = "injection", "chat", event.ObservedMS-5000
	tool.Categories, tool.Signal = nil, "none"
	submit(key, inj, tool)
	findings(2)
	next := tool
	next.ID = strings.Repeat("4", 32)
	next.Outcome = "denied"
	submit(key, next)
	for _, c := range findings(2) {
		if c.Hits != 1 || c.CredentialID != 0 || c.Hold != nil {
			t.Fatal(c)
		}
	}
}

func TestDefenseChainScopeAndOrdering(t *testing.T) {
	start := chainPoint{ID: 1, Trace: "t", Seen: time.Now(), Operation: "retrieval", Outcome: "observed", Classes: []string{"email", "other"}}
	end := chainPoint{ID: 2, Trace: "t", Seen: start.Seen.Add(time.Minute), Operation: "chat", Outcome: "succeeded", Classes: []string{"email", "phone"}}
	h := detectChains([]chainPoint{start, end})
	if len(h) != 1 || h[0].Signal != "retrieval_then_model" || len(h[0].Categories) != 1 {
		t.Fatal(h)
	}
	for _, alter := range []func(*chainPoint){
		func(p *chainPoint) { p.Trace = "u" }, func(p *chainPoint) { p.Seen = start.Seen }, func(p *chainPoint) { p.Seen = start.Seen.Add(11 * time.Minute) }, func(p *chainPoint) { p.Outcome = "masked" }, func(p *chainPoint) { p.Reported = true }, func(p *chainPoint) { p.Classes = []string{"other", "phone"} },
	} {
		copy := end
		alter(&copy)
		if len(detectChains([]chainPoint{start, copy})) != 0 {
			t.Fatal(copy)
		}
	}
}
func TestDefensePaginatedObservationEvidence(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx, ws, actor, s := t.Context(), f.ws.ID, f.user.ID, f.repo
	key := gatewayDigest("paged")
	obs, e := s.CreateAIObserver(ctx, ws, actor, AIObserverInput{"分页", "import", false}, key)
	defenseOK(t, e)
	events := []aiobserve.Event{}
	start := time.Now().Add(-time.Minute)
	for i := range 65 {
		events = append(events, aiobserve.Event{ID: fmt.Sprintf("%032x", i+1), Operation: "knowledge_scan", Signal: "sensitive_storage", Format: "qdrant", Framework: "other", Provider: "other", Inspection: "sampled", Categories: []string{"email"}, ContextRisk: i == 0, ObservedMS: start.Add(time.Duration(i) * time.Millisecond).UnixMilli(), Outcome: "observed"})
	}
	_, e = s.ReceiveAIObservations(ctx, key, aiobserve.Batch{Version: 1, Events: events})
	defenseOK(t, e)
	used := map[int64]bool{}
	filter := DefensePageFilter{SourceID: obs.ID, Limit: 15, Facet: "knowledge_scan"}
	for {
		page, e := s.DefenseObservations(ctx, ws, actor, filter)
		defenseOK(t, e)
		if len(page.Items) == 0 || len(page.Items) > filter.Limit {
			t.Fatal(len(page.Items))
		}
		for _, item := range page.Items {
			if used[item.ID] || item.CaseID == 0 || item.SourceID != obs.ID {
				t.Fatal("cursor scope")
			}
			used[item.ID] = true
			if item.ContextRisk {
				detail, e := s.DefenseCaseDetail(ctx, ws, actor, item.CaseID, item.ID)
				defenseOK(t, e)
				if len(detail.Evidence) != 30 || detail.TraceAnchor != item.ID || detail.Evidence[0].RefID != item.ID || detail.Trace[0].ContextRisk != true {
					t.Fatal("older than 30")
				}
			}
		}
		if page.NextBefore == 0 {
			break
		}
		filter.Before = page.NextBefore
	}
	if len(used) != len(events) {
		t.Fatal("incomplete", len(used))
	}
	page, e := s.DefenseObservations(ctx, ws, actor, DefensePageFilter{Limit: 15, Facet: "absent"})
	defenseOK(t, e)
	if len(page.Items) != 0 {
		t.Fatal("missing text filter")
	}
	matched, e := s.DefenseCases(ctx, ws, actor, DefenseFilter{Page: 1, Limit: 3, Origin: "observer_context"})
	defenseOK(t, e)
	if matched.Total != 1 || matched.Items[0].Signal != "injection" {
		t.Fatal("second signal")
	}
}
