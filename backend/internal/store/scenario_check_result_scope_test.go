package store

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
)

func TestRegisteredRuntimeSourceAndScenarioResultReferences(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const name, service, route = "fixture private source", "fixture-private-service", "/fixture-private-route/{id}"
	hash := func(v string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(v))) }
	token := hash(f.ws.Slug)
	src, err := f.repo.CreateRuntimeSourceResult(ctx, f.ws.ID, f.user.ID, name, service, "gateway", token)
	must(err)
	if src.Name != operationsSourceLabel(src.ID) || !strings.HasPrefix(src.Service, "~") {
		t.Fatal("source creation response exposed the registered identity")
	}
	var registeredService string
	must(f.pool.QueryRow(ctx, "SELECT service FROM plume.runtime_security_sources WHERE id=$1", src.ID).Scan(&registeredService))
	if registeredService != service {
		t.Fatal("source registration identity changed")
	}
	_, err = f.pool.Exec(ctx, "UPDATE plume.runtime_security_sources SET findings_warning='scope_limited',findings_warning_at=now() WHERE id=$1", src.ID)
	must(err)
	sources, err := f.repo.ListRuntimeSources(ctx, f.ws.ID)
	must(err)
	if len(sources) != 1 || src.Service != sources[0].Service || src.Name != sources[0].Name || sources[0].FindingsWarning != "scope_limited" {
		t.Fatal("source list and issuance projection disagree")
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	_, err = f.repo.DeliverRuntimeBatch(ctx, "gateway", token, hash("batch"), []runtimesecurity.Observation{{Method: "GET", Route: route, Status: 200, ObservedAt: now}})
	must(err)
	routes, err := f.repo.RuntimePosture(ctx, f.ws.ID)
	must(err)
	if len(routes) != 1 || routes[0].Service != src.Service || routes[0].Source != src.Name || !strings.HasPrefix(routes[0].Route, "/~") {
		t.Fatal("route and source selectors do not share a scope")
	}
	signed := RuntimeEvidenceScope{SourceID: src.ID, Service: src.Service, Method: "GET", Route: routes[0].Route, From: now.Add(-time.Hour), To: now.Add(time.Millisecond)}
	run, err := f.repo.CreateScenarioCheckRun(ctx, f.ws.ID, f.user.ID, ScenarioCheckRunInput{Scenario: "personal", Scope: &signed})
	must(err)
	assertResult := func(r ScenarioCheckRun) {
		t.Helper()
		data, err := json.Marshal(r)
		must(err)
		for _, raw := range []string{name, service, "fixture-private-route"} {
			if strings.Contains(string(data), raw) {
				t.Fatal("private registration label in scenario result")
			}
		}
		if r.Scope == nil || r.Scope.Service != signed.Service || r.Scope.Route != signed.Route || r.Scope.SourceID != src.ID {
			t.Fatal("scenario result lost the exact scope")
		}
	}
	assertResult(run)
	findings := make(map[string]bool)
	evidence := make(map[string]bool)
	for _, f := range run.Findings {
		findings[f.ID] = true
	}
	for _, e := range run.Evidence {
		evidence[e.ID] = true
	}
	for _, req := range run.ReportRequirements {
		for _, ref := range req.FindingIDs {
			if !findings[ref] {
				t.Fatal("detached report finding reference")
			}
		}
		for _, ref := range req.EvidenceRefs {
			if !evidence[ref] {
				t.Fatal("detached report evidence reference")
			}
		}
	}
	var persisted ScenarioCheckRun
	must(f.pool.QueryRow(ctx, "SELECT snapshot FROM plume.scenario_check_runs WHERE id=$1", run.ID).Scan(&persisted))
	assertResult(persisted)
	detail, err := f.repo.GetScenarioCheckRun(ctx, f.ws.ID, f.user.ID, run.ID)
	must(err)
	assertResult(detail)
	if len(detail.Findings) == 0 || len(detail.Evidence) == 0 || run.SnapshotDigest != ScenarioCheckRunSnapshotDigest(detail) {
		t.Fatal("frozen result or evidence lost integrity")
	}
	raw := signed
	raw.Service, raw.Route = service, route
	for _, filter := range []RuntimeEvidenceScope{signed, raw} {
		list, err := f.repo.ListScenarioCheckRuns(ctx, f.ws.ID, f.user.ID, ScenarioCheckRunFilter{Scope: &filter})
		must(err)
		if len(list) != 1 || list[0].ID != run.ID || list[0].SnapshotDigest != run.SnapshotDigest {
			t.Fatal("scope filter did not round-trip")
		}
		assertResult(list[0])
	}

	// Simulate the previous engine's immutable snapshot using the same registered source.
	previous := detail
	previous.EngineVersion = "results-v3"
	previous.Scope = &raw
	previous.Findings[0].Remediation.Target = &ControlActionInput{Kind: "block_api", RuntimeSourceID: src.ID, Method: "GET", Route: route}
	previous.SnapshotDigest = ScenarioCheckRunSnapshotDigest(previous)
	_, err = f.pool.Exec(ctx, `UPDATE plume.scenario_check_runs SET snapshot=$2,snapshot_digest=$3 WHERE id=$1`, run.ID, previous, previous.SnapshotDigest)
	must(err)
	historical, err := f.repo.GetScenarioCheckRun(ctx, f.ws.ID, f.user.ID, run.ID)
	must(err)
	assertResult(historical)
	if historical.Findings[0].Remediation.Target.Route != signed.Route {
		t.Fatal("legacy remediation target and runtime scope disagree")
	}
	if historical.OriginalSnapshotDigest != previous.SnapshotDigest || historical.SnapshotDigest != ScenarioCheckRunSnapshotDigest(historical) {
		t.Fatal("historical result and original digest are not linked")
	}
	var storedService, storedDigest string
	must(f.pool.QueryRow(ctx, `SELECT snapshot#>>'{scope,service}',snapshot_digest FROM plume.scenario_check_runs WHERE id=$1`, run.ID).Scan(&storedService, &storedDigest))
	if storedService != service || storedDigest != previous.SnapshotDigest {
		t.Fatal("historical read changed the original")
	}
	list, err := f.repo.ListScenarioCheckRuns(ctx, f.ws.ID, f.user.ID, ScenarioCheckRunFilter{Scope: &signed})
	must(err)
	if len(list) != 1 || list[0].SnapshotDigest != historical.SnapshotDigest {
		t.Fatal("legacy list did not resolve the issued scope")
	}
	retest, err := f.repo.CreateScenarioCheckRun(ctx, f.ws.ID, f.user.ID, ScenarioCheckRunInput{Scenario: "personal", PreviousRunID: &run.ID, Scope: &signed})
	must(err)
	assertResult(retest)
	if retest.RetestState != "same_source_observation" {
		t.Fatal("historical retest lost the observation link")
	}
	other := assessmentSourceTestStore(t)
	otherSource, err := other.repo.CreateRuntimeSourceResult(ctx, other.ws.ID, other.user.ID, name, service, "gateway", hash(other.ws.Slug))
	must(err)
	if otherSource.Service == signed.Service {
		t.Fatal("service reference is shared across workspaces")
	}
	cross := signed
	cross.SourceID = otherSource.ID
	_, err = other.repo.CreateScenarioCheckRun(ctx, other.ws.ID, other.user.ID, ScenarioCheckRunInput{Scenario: "personal", Scope: &cross})
	if !errors.Is(err, ErrInvalid) {
		t.Fatal("foreign workspace scope accepted")
	}

	signed.Route = "/~invalid"
	_, err = f.repo.CreateScenarioCheckRun(ctx, f.ws.ID, f.user.ID, ScenarioCheckRunInput{Scenario: "personal", Scope: &signed})
	if !errors.Is(err, ErrInvalid) {
		t.Fatal("unissued route accepted")
	}
}
