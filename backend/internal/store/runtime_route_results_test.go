package store

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/apisecurity"
	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
)

func TestRuntimeGatewayRouteEvidenceRemainsBound(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	digest := func(s string) string {
		return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%d/%s", f.ws.ID, s))))
	}
	const service = "synthetic-private-service"
	token := digest("first")
	source, err := f.repo.CreateRuntimeSource(ctx, f.ws.ID, f.user.ID, "first fixture", service, "gateway", token)
	must(err)
	other, err := f.repo.CreateRuntimeSource(ctx, f.ws.ID, f.user.ID, "second fixture", service, "gateway", digest("second"))
	must(err)
	now := time.Now().UTC().Truncate(time.Microsecond)
	customerRoute := runtimesecurity.GatewayRouteResult([]byte(strings.Repeat("k", 32)), "/synthetic-private/{id}")
	contract := apisecurity.Scan{Version: "3.1.0", Operations: []apisecurity.Operation{
		{Method: "GET", Path: customerRoute, Auth: "required", Deprecated: true},
		{Method: "GET", Path: "/clear-legacy", Auth: "required", Deprecated: true},
	}}
	_, err = f.repo.ImportAPISecurityScan(ctx, f.ws.ID, f.user.ID, service, digest("scan"), contract)
	must(err)
	old := runtimesecurity.Observation{Method: "GET", Route: customerRoute, ObservedAt: now, Status: 200, GatewayEventID: strings.Repeat("a", 32)}
	receipt, err := f.repo.DeliverRuntimeBatch(ctx, "gateway", token, digest("batch"), []runtimesecurity.Observation{old})
	must(err)
	routes, err := f.repo.RuntimePosture(ctx, f.ws.ID)
	must(err)
	if receipt.Replayed || len(routes) != 1 || routes[0].Posture != "no_baseline" || !strings.HasPrefix(routes[0].Route, "/~") {
		t.Fatalf("unexpected legacy posture %+v", routes)
	}
	view := routes[0].Route
	command := ControlActionInput{Kind: "block_api", RuntimeSourceID: source.ID, Method: "GET", Route: view, Reason: "Synthetic test", DurationMinutes: 5}
	create := func(in ControlActionInput) error {
		_, err := f.repo.CreateControlAction(ctx, f.ws.ID, f.user.ID, in)
		return err
	}
	if !errors.Is(create(command), ErrEvidenceRequired) {
		t.Fatal("legacy spelling authorized control")
	}
	policy := defaultRuntimeDetectionPolicies()[0]
	policy.ScopeKey = "fixture"
	policy.SourceID, policy.Method, policy.Route = source.ID, "GET", view
	policy.GatewayRouteBound = true // This client flag alone cannot authorize a scope.
	if _, err := f.repo.SaveRuntimeDetectionPolicy(ctx, f.ws.ID, f.user.ID, policy); !errors.Is(err, ErrEvidenceRequired) {
		t.Fatalf("legacy policy %v", err)
	}
	trusted := old
	trusted.GatewayRouteVerified = true
	disagree := trusted
	disagree.Status = 203
	if _, err = f.repo.DeliverRuntimeBatch(ctx, "gateway", token, digest("batch"), []runtimesecurity.Observation{disagree}); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed replay %v", err)
	}
	if !errors.Is(create(command), ErrEvidenceRequired) {
		t.Fatal("conflicting replay authorized control")
	}
	receipt, err = f.repo.DeliverRuntimeBatch(ctx, "gateway", token, digest("batch"), []runtimesecurity.Observation{trusted})
	must(err)
	if !receipt.Replayed {
		t.Fatal("new protocol duplicated legacy receipt")
	}
	routes, err = f.repo.RuntimePosture(ctx, f.ws.ID)
	must(err)
	if len(routes) != 1 || routes[0].Requests != 1 || routes[0].Route != view || routes[0].Posture != "no_baseline" {
		t.Fatalf("replay changed facts %+v", routes)
	}
	foreign := command
	foreign.RuntimeSourceID = other.ID
	if !errors.Is(create(foreign), ErrEvidenceRequired) {
		t.Fatal("other source authorized control")
	}
	foreign = command
	foreign.Method = "POST"
	if !errors.Is(create(foreign), ErrEvidenceRequired) {
		t.Fatal("other method authorized control")
	}
	action, err := f.repo.CreateControlAction(ctx, f.ws.ID, f.user.ID, command)
	must(err)
	if action.Spec.Route != view || action.Spec.Service != routes[0].Service {
		t.Fatalf("unexpected command %+v", action.Spec)
	}
	saved, err := f.repo.SaveRuntimeDetectionPolicy(ctx, f.ws.ID, f.user.ID, policy)
	must(err)
	if !saved.GatewayRouteBound || !runtimeObservationInScope(RuntimeDetectionPolicy{Route: customerRoute, GatewayRouteBound: true}, trusted) || runtimeObservationInScope(RuntimeDetectionPolicy{Route: customerRoute}, trusted) || runtimeObservationInScope(RuntimeDetectionPolicy{Route: customerRoute, GatewayRouteBound: true}, old) {
		t.Fatal("policy trusted an unbound route")
	}
	history, err := f.repo.RuntimeDetectionPolicyHistory(ctx, f.ws.ID, f.user.ID, policy.Rule)
	must(err)
	if len(history) != 1 || history[0].Route != view {
		t.Fatal("cannot round trip policy scope")
	}
	// A mixed contract keeps its known, legacy route comparable, while the
	// unrelated opaque name supplies neither registration nor removal evidence.
	_, err = f.repo.DeliverRuntimeBatch(ctx, "gateway", token, digest("mixed"), []runtimesecurity.Observation{{Method: "GET", Route: "/clear-legacy", ObservedAt: now, Status: 200}, {Method: "GET", Route: "/unknown", ObservedAt: now, Status: 200}})
	must(err)
	var deprecated, unregistered int
	must(f.pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE rule='deprecated_success'),count(*) FILTER(WHERE rule='unregistered_success') FROM plume.runtime_findings WHERE workspace_id=$1`, f.ws.ID).Scan(&deprecated, &unregistered))
	if deprecated != 1 || unregistered != 0 {
		t.Fatalf("mixed baseline produced %d deprecated, %d unregistered", deprecated, unregistered)
	}
	audit, err := f.repo.RuntimeAudit(ctx, f.ws.ID, RuntimeAuditFilter{Hours: 24, Route: view})
	must(err)
	if len(audit.Items) != 1 || audit.Items[0].SourceID != source.ID || audit.Items[0].Route != view || audit.Items[0].Service == service {
		t.Fatalf("audit round trip %+v", audit)
	}
	// Audit rows have no gateway event identity. A replay authorizes the
	// cumulative route, never a speculative upgrade of a historical sample.
	latest := trusted
	latest.GatewayEventID = strings.Repeat("b", 32)
	latest.ObservedAt = now.Add(time.Microsecond)
	_, err = f.repo.DeliverRuntimeBatch(ctx, "gateway", token, digest("current"), []runtimesecurity.Observation{latest})
	must(err)
	window, err := f.repo.RuntimeEvidence(ctx, f.ws.ID, f.user.ID, RuntimeEvidenceScope{SourceID: source.ID, Method: "GET", Route: customerRoute, From: now.Add(-time.Minute), To: time.Now()})
	must(err)
	if len(window.Items) != 2 || !window.Items[0].Observation.GatewayRouteVerified || window.Items[1].Observation.GatewayRouteVerified {
		t.Fatal("current evidence did not retain per-event protocol provenance")
	}
	var verifiedSamples, allSamples int
	must(f.pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE gateway_result_verified),count(*) FROM plume.runtime_detection_samples WHERE workspace_id=$1 AND source_id=$2 AND observation->>'route'=$3`, f.ws.ID, source.ID, customerRoute).Scan(&verifiedSamples, &allSamples))
	if verifiedSamples != 1 || allSamples != 2 {
		t.Fatalf("detection samples upgraded across replay: %d/%d", verifiedSamples, allSamples)
	}

}
