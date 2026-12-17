package store

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestDefenseLandscapeEvidenceAndLinkLifecycle(t *testing.T) {
	f, _, token, _ := runtimeOperationsFixture(t)
	ctx, ws, actor, s := t.Context(), f.ws.ID, f.user.ID, f.repo
	other := assessmentSourceTestStore(t)
	_, err := s.CreateAIObserver(ctx, ws, actor, AIObserverInput{"app-a", "listen", true}, gatewayDigest(ws))
	defenseOK(t, err)
	report := aisecurity.ResultEnvelope{Version: 1, Result: aisecurity.Result{EventID: strings.Repeat("2", 32), AttemptID: strings.Repeat("1", 32), ObservedAt: time.Now().UTC(), Kind: "model", Stage: "completed", Decision: "allow", Code: "allowed", Categories: []string{"confidential"}, Execution: aisecurity.Execution{Attempted: true, Outcome: "succeeded", HTTPStatus: 200}}}
	_, err = s.ReceiveSourceResult(ctx, token, report)
	defenseOK(t, err)
	_, err = s.ReceiveSourceResult(ctx, token, report)
	defenseOK(t, err)
	read := func() DefenseLandscape {
		t.Helper()
		view, e := s.DefenseLandscape(ctx, ws, actor)
		defenseOK(t, e)
		if !view.CanReview || len(view.Applications) != 1 || view.Applications[0].ID != "app-a" {
			t.Fatalf("unexpected registry %+v", view)
		}
		return view
	}
	v := read()
	if v.Applications[0].Executions != 1 || v.Applications[0].Sensitive != 1 || len(v.Pending) != 1 || v.Pending[0].Basis != "similar" || !slices.Equal(v.Pending[0].Suggested, []string{"app-a"}) {
		t.Fatalf("attribution %+v %+v", v.Pending, *v.Applications[0])
	}
	if _, e := s.DefenseLandscape(ctx, ws, other.user.ID); e == nil {
		t.Fatal("wrong workspace")
	}
	p := v.Pending[0]
	in := DefenseLinkInput{Key: p.Key, Signature: p.Signature, ApplicationID: "app-a"}
	if s.SaveDefenseAttribution(ctx, other.ws.ID, other.user.ID, in) == nil {
		t.Fatal("cross-workspace link")
	}
	defenseOK(t, s.SaveDefenseAttribution(ctx, ws, actor, in))
	if e := s.SaveDefenseAttribution(ctx, ws, actor, in); !errors.Is(e, ErrConflict) {
		t.Fatal("stale revision", e)
	}
	v = read()
	if len(v.Pending) > 0 || v.Applications[0].Executions != 1 {
		t.Fatal("link created evidence")
	}
	i := slices.IndexFunc(v.Applications[0].Sources, func(x DefenseAttribution) bool { return x.Basis == "reviewed" })
	if i < 0 {
		t.Fatal("missing manual confirmation")
	}
	p = v.Applications[0].Sources[i]
	in.Revision, in.Signature, in.ApplicationID = p.Revision, p.Signature, ""
	if s.SaveDefenseAttribution(ctx, ws, actor, in) == nil {
		t.Fatal("implicit unlink")
	}
	in.Unlink = true
	defenseOK(t, s.SaveDefenseAttribution(ctx, ws, actor, in))
	p = read().Pending[0]
	if p.Revision != 2 || p.Basis != "similar" {
		t.Fatal("unlink", p)
	}
	in.Unlink, in.Signature, in.Revision, in.ApplicationID = false, p.Signature, p.Revision, "app-a"
	defenseOK(t, s.SaveDefenseAttribution(ctx, ws, actor, in))
	_, err = f.pool.Exec(ctx, `UPDATE plume.ai_observer_sources SET name='changed' WHERE workspace_id=$1`, ws)
	defenseOK(t, err)
	if p = read().Pending[0]; p.Basis != "changed" || p.Revision != 3 {
		t.Fatal("stale link persisted")
	}
}

func TestDefenseLandscapeConflictAndStaleEvidence(t *testing.T) {
	cfg := aisecurity.Config{Applications: []aisecurity.Application{{ID: "a", Name: "Agent", Enabled: true}, {ID: "b", Name: "Agent", Enabled: true}}}
	idx := catalogIndex(cfg, "one", GatewayConfig{})
	idx.addCandidate("manual", "1", "Agent", "", nil, 1, "x", false)
	idx.addCandidate("manual", "2", "Agent", "a", nil, 1, "y", true)
	idx.addCandidate("manual", "3", "Agent", "b", nil, 1, "z", false)
	var out DefenseLandscape
	idx.resolve(&out, nil)
	if len(out.Pending) != 2 || out.Pending[0].Basis != "conflict" || len(out.Pending[0].Suggested) != 2 || out.Pending[1].Key != "" || len(idx.apps["b"].Sources) != 2 || len(idx.apps["a"].Sources) != 1 {
		t.Fatalf("candidate handling %+v", out)
	}
}

func TestDefenseLandscapeManualAssetAndRoles(t *testing.T) {
	f, _, _, digest := runtimeOperationsFixture(t)
	s, ws, actor, ctx := f.repo, f.ws.ID, f.user.ID, t.Context()
	asset, e := s.CreateAsset(ctx, ws, "Synthetic source", "Local", "Accounting")
	defenseOK(t, e)
	flow, e := s.CreateActivity(ctx, ws, actor, ActivityInput{AssetID: asset.ID, Name: "AI document processing", Kind: "ai", Purpose: "Classify synthetic documents"})
	defenseOK(t, e)
	_, e = s.SaveAIActivityApplication(ctx, ws, actor, flow.ID, AIActivityApplicationInput{ApplicationID: "app-a", CatalogDigest: digest, ExpectedActivityRevision: 1})
	defenseOK(t, e)
	reviewer := gatewayTestMember(t, f, "reviewer")
	view, e := s.DefenseLandscape(ctx, ws, reviewer)
	defenseOK(t, e)
	if view.CanReview || len(view.Applications) != 1 || !slices.Equal(view.Applications[0].Owners, []string{"Accounting"}) || view.Applications[0].Executions > 0 {
		t.Fatal("manual asset must survive a NULL source provider")
	}
	if _, e = s.DefenseBriefing(ctx, ws, reviewer, DefenseQuestion{Intent: "impact"}); !errors.Is(e, ErrForbidden) {
		t.Fatal("credential impact available to reviewer")
	}
	if _, e = s.DefenseLandscape(ctx, ws, gatewayTestMember(t, f, "viewer")); !errors.Is(e, ErrForbidden) {
		t.Fatal("viewer received asset inventory")
	}
	if e = s.SaveDefenseAttribution(ctx, ws, reviewer, DefenseLinkInput{Key: gatewayDigest("x"), Signature: gatewayDigest("a"), ApplicationID: "app-a"}); !errors.Is(e, ErrForbidden) {
		t.Fatal("reviewer changed attribution", e)
	}
}

func TestDefenseKnowledgeGapsStayWithinEachApplication(t *testing.T) {
	now := time.Now().UTC()
	expired := now.Add(-time.Hour)
	cfg := aisecurity.Config{
		Applications: []aisecurity.Application{
			{ID: "allowed", Enabled: true, PrincipalIDs: []string{"alice"}, DocumentIDs: []string{"shared"}},
			{ID: "separate", Enabled: true, PrincipalIDs: []string{"alice", "bob"}, DocumentIDs: []string{"shared", "gone"}},
			{ID: "disabled", DocumentIDs: []string{"shared"}},
		},
		Principals: []aisecurity.Principal{
			{ID: "alice", Enabled: true, ApplicationIDs: []string{"allowed"}},
			{ID: "bob", Enabled: true, ApplicationIDs: []string{"separate"}, AuthorizationExpiresAt: &expired},
		},
		Documents: []aisecurity.Document{{ID: "shared", KnowledgeBaseID: "base", Enabled: true, AllowedPrincipalIDs: []string{"alice", "bob"}}},
	}
	b := DefenseBrief{AsOf: now, Counts: map[string]int64{}}
	b.documentGaps(cfg)
	want := []DefenseDocumentGap{{Application: "separate", ID: "shared", Base: "base", Reason: "no_principal"}, {Application: "separate", ID: "gone", Reason: "missing"}}
	if b.Counts["documents"] != 3 || b.Counts["documentGaps"] != 2 || !slices.Equal(b.Documents, want) {
		t.Fatalf("scope or lease crossed applications %+v", b)
	}
}

func TestDefensePermissionsCheckBothSidesOfEachDeclaration(t *testing.T) {
	cfg := aisecurity.Config{
		Applications: []aisecurity.Application{{ID: "app", Enabled: true, ModelIDs: []string{"direct"}, ToolIDs: []string{"direct", "both"}}},
		Models:       []aisecurity.Model{{ID: "direct", Enabled: true}, {ID: "reverse", Enabled: true, AllowedApplicationIDs: []string{"app"}}},
		Tools:        []aisecurity.Tool{{ID: "direct", Enabled: true}, {ID: "reverse", Enabled: true, AllowedApplicationIDs: []string{"app"}}, {ID: "both", Enabled: true, HighImpact: true, AllowedApplicationIDs: []string{"app"}}},
	}
	app := catalogIndex(cfg, "current", GatewayConfig{CatalogDigest: "current", Applications: []GatewayApplication{{ID: "app", ModelIDs: []string{"route"}}}}).apps["app"]
	if !slices.Equal(app.ModelMismatch, []string{"direct", "reverse", "route"}) || !slices.Equal(app.Mismatch, []string{"direct", "reverse"}) || !slices.Equal(app.Impact, []string{"both"}) {
		t.Fatalf("incorrect declaration comparison %+v", app)
	}
}
