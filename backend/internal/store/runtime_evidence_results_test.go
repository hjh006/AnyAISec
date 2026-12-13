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

func TestRuntimeEvidenceResultAndInvestigationPersistence(t *testing.T) {
	f := assessmentSourceTestStore(t)
	other := assessmentSourceTestStore(t)
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	digest := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(f.ws.Slug+s))) }
	const priv = "syntheticPrivateMarker"
	const service = "service-" + priv
	const route = "/" + priv + "/{id}"
	const ip = "192.0.2.210"
	token := digest("gateway")
	source, e := f.repo.CreateRuntimeSource(ctx, f.ws.ID, f.user.ID, priv, service, "gateway", token)
	must(e)
	now := time.Now().UTC().Add(-time.Second)
	_, e = f.repo.DeliverRuntimeBatch(ctx, "gateway", token, digest("row"), []runtimesecurity.Observation{
		{Method: "POST", Route: route, Status: 201, ObservedAt: now, ClientIP: ip, SubjectRef: strings.Repeat("e", 64), AuthState: "authenticated", Transport: "https", DataFields: []runtimesecurity.DataField{{Name: priv, Location: "request", Category: "email", Method: "format", Count: 2, Observed: 3}}},
		{Method: "POST", Route: "/other", Status: 202, ObservedAt: now, ClientIP: "192.0.2.211"},
	})
	must(e)
	scope := RuntimeEvidenceScope{SourceID: source.ID, Service: service, Method: "POST", Route: route, From: now.Add(-time.Minute), To: time.Now().UTC()}
	clean := func(v any) {
		t.Helper()
		data, e := json.Marshal(v)
		must(e)
		for _, bad := range []string{priv, ip, `"clientIp"`, `"valueFingerprint"`} {
			if strings.Contains(string(data), bad) {
				t.Fatalf("private evidence returned via %T", v)
			}
		}
	}
	view, e := f.repo.RuntimeEvidenceResult(ctx, f.ws.ID, f.user.ID, scope)
	must(e)
	clean(view)
	if view.Total != 1 || len(view.Items) != 1 || view.Items[0].Observation.Status != 201 || len(view.Items[0].Observation.DataFields) != 1 || view.Items[0].Observation.DataFields[0].Count != 2 || !strings.HasPrefix(view.Scope.Service, "~") || !strings.HasPrefix(view.Scope.Route, "/~") {
		t.Fatal("lost bounded results")
	}
	issued := view.Scope
	view, e = f.repo.RuntimeEvidenceResult(ctx, f.ws.ID, f.user.ID, issued)
	must(e)
	if view.Total != 1 || view.Scope != issued {
		t.Fatal("scoped result did not round trip")
	}
	if _, e = f.repo.RuntimeEvidenceResult(ctx, other.ws.ID, other.user.ID, issued); !errors.Is(e, ErrInvalid) {
		t.Fatalf("foreign selector %v", e)
	}
	if _, e = f.repo.RuntimeEvidenceResult(ctx, f.ws.ID, other.user.ID, issued); !errors.Is(e, ErrNotFound) {
		t.Fatalf("foreign actor %v", e)
	}
	malformed := issued
	malformed.Service = "bad" + string(rune(0))
	if _, e = f.repo.RuntimeEvidenceResult(ctx, f.ws.ID, f.user.ID, malformed); !errors.Is(e, ErrInvalid) {
		t.Fatal("invalid service reached alias lookup")
	}
	malformed = issued
	malformed.Route = strings.Repeat("x", 201)
	if _, e = f.repo.CreateOperationsReport(ctx, f.ws.ID, f.user.ID, OperationsReportInput{Title: "synthetic report", Scope: malformed}); !errors.Is(e, ErrInvalid) {
		t.Fatal("oversized route reached report registry")
	}
	narrow := scope
	narrow.ClientIP = ip
	if _, e = f.repo.RuntimeEvidenceResult(ctx, f.ws.ID, f.user.ID, narrow); !errors.Is(e, ErrInvalid) {
		t.Fatal("public IP selector accepted")
	}
	target := scope
	target.Route = ""
	target.SubjectRef = strings.Repeat("e", 64)
	subjectView, e := f.repo.RuntimeEvidenceResult(ctx, f.ws.ID, f.user.ID, target)
	must(e)
	if subjectView.Total != 1 || subjectView.Scope.SubjectRef != "" || subjectView.Items[0].Observation.SubjectRef != "" {
		t.Fatal("source-bound subject filter lost accuracy or exposed subject")
	}
	target.SourceID = 0
	if _, e = f.repo.RuntimeEvidenceResult(ctx, f.ws.ID, f.user.ID, target); !errors.Is(e, ErrInvalid) {
		t.Fatal("subject lookup accepted without source")
	}
	protected, e := f.repo.RuntimeEvidence(ctx, f.ws.ID, f.user.ID, narrow)
	must(e)
	if protected.Total != 1 || protected.Items[0].Observation.ClientIP != ip {
		t.Fatal("internal evidence matching changed")
	}

	rep, e := f.repo.CreateOperationsReport(ctx, f.ws.ID, f.user.ID, OperationsReportInput{Title: priv, Scope: issued})
	must(e)
	clean(rep)
	if rep.Window.Total != 1 || rep.Scope.Route != issued.Route || rep.ResultVersion != 2 {
		t.Fatal("wrong frozen projection")
	}
	var stored, storedService string
	must(f.pool.QueryRow(ctx, `SELECT snapshot::text,service FROM plume.operations_investigation_reports WHERE id=$1`, rep.ID).Scan(&stored, &storedService))
	clean(stored)
	if storedService != issued.Service {
		t.Fatal("area index stored original service")
	}
	legacy := OperationsInvestigationReport{ResultVersion: 1, ID: rep.ID, CreatedAt: now, Scope: scope, Window: protected, Title: priv, Coverage: []string{priv}, MissingConditions: []string{priv}, Analysis: []ScenarioCheckFinding{{ID: priv, Title: priv, Outcome: "non_compliant", EvidenceRefs: []string{priv}, Expected: priv, Observed: priv, Coverage: priv, RuleVersion: "over_collection/v1/id2"}}, Evidence: []ScenarioCheckEvidence{{ID: priv, Source: "runtime_policy", Scope: priv, Record: "runtime-policy:2/revision:1", Snapshot: json.RawMessage(`{"matched":1,"requests":2,"observed":2,"private":"syntheticPrivateMarker"}`)}}}
	legacy.SnapshotDigest = OperationsReportSnapshotDigest(legacy)
	_, e = f.pool.Exec(ctx, `UPDATE plume.operations_investigation_reports SET snapshot=$2,snapshot_digest=$3,service=$4 WHERE id=$1`, rep.ID, legacy, legacy.SnapshotDigest, service)
	must(e)
	historical, e := f.repo.GetOperationsReport(ctx, f.ws.ID, f.user.ID, rep.ID)
	must(e)
	clean(historical)
	if historical.ArchiveDigest != legacy.SnapshotDigest || historical.SnapshotDigest != OperationsReportSnapshotDigest(historical) || historical.SnapshotDigest == legacy.SnapshotDigest || historical.Analysis[0].Outcome != "non_compliant" || historical.Analysis[0].EvidenceRefs[0] != historical.Evidence[0].ID {
		t.Fatal("legacy evidence identity, relationship or integrity lost")
	}
	rows, e := f.repo.ListOperationsReports(ctx, f.ws.ID, f.user.ID, issued)
	must(e)
	clean(rows)
	if len(rows) != 1 || rows[0].SnapshotDigest != historical.SnapshotDigest || rows[0].ArchiveDigest != legacy.SnapshotDigest {
		t.Fatal("filtered legacy summary lost frozen scope")
	}
	var unchanged bool
	must(f.pool.QueryRow(ctx, `SELECT snapshot_digest=$2 AND snapshot->>'title'=$3 FROM plume.operations_investigation_reports WHERE id=$1`, rep.ID, legacy.SnapshotDigest, priv).Scan(&unchanged))
	if !unchanged {
		t.Fatal("reading rewrote archived source evidence")
	}

	schedule, e := f.repo.SaveOperationsReportSchedule(ctx, f.ws.ID, f.user.ID, 0, OperationsReportScheduleInput{Title: priv, Period: "daily", Scope: issued, Enabled: true})
	must(e)
	clean(schedule)
	var storedScope RuntimeEvidenceScope
	must(f.pool.QueryRow(ctx, `SELECT scope FROM plume.operations_report_schedules WHERE id=$1`, schedule.ID).Scan(&storedScope))
	clean(storedScope)
	if storedScope.Service != issued.Service || storedScope.Route != issued.Route {
		t.Fatal("schedule did not persist issued references")
	}
	// Historical sensitive schedules retain the exact private predicate internally.
	// A public editor can pause or reschedule without removing it.
	narrow.From, narrow.To = time.Time{}, time.Time{}
	_, e = f.pool.Exec(ctx, `UPDATE plume.operations_report_schedules SET scope=$2,title=$3 WHERE id=$1`, schedule.ID, narrow, priv)
	must(e)
	plans, e := f.repo.ListOperationsReportSchedules(ctx, f.ws.ID, f.user.ID)
	must(e)
	clean(plans)
	if len(plans) != 1 || !plans[0].RestrictedScope {
		t.Fatal("lost hidden historic scope constraint")
	}
	edit := plans[0].OperationsReportScheduleInput
	edit.Enabled = false
	edited, e := f.repo.SaveOperationsReportSchedule(ctx, f.ws.ID, f.user.ID, schedule.ID, edit)
	must(e)
	clean(edited)
	if !edited.RestrictedScope {
		t.Fatal("hidden selector removed by edit")
	}
	must(f.pool.QueryRow(ctx, `SELECT scope FROM plume.operations_report_schedules WHERE id=$1`, schedule.ID).Scan(&storedScope))
	if storedScope.ClientIP != ip {
		t.Fatal("scope widened on round trip")
	}
	edit = edited.OperationsReportScheduleInput
	edit.Scope.Route = ""
	if _, e = f.repo.SaveOperationsReportSchedule(ctx, f.ws.ID, f.user.ID, schedule.ID, edit); !errors.Is(e, ErrConflict) {
		t.Fatalf("silently widened protected scope: %v", e)
	}
}

func TestLegacyScheduleLiteralCannotSelectAnotherServiceReference(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	var key flowResultKey
	must(f.pool.QueryRow(ctx, `SELECT data_flow_result_key FROM plume.workspaces WHERE id=$1`, f.ws.ID).Scan(&key))
	real := "synthetic service"
	lookalike := key.service(real)
	hash := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(f.ws.Slug+s))) }
	add := func(name, service string) int64 {
		source, e := f.repo.CreateRuntimeSource(ctx, f.ws.ID, f.user.ID, name, service, "gateway", hash(name))
		must(e)
		when := time.Now().UTC().Truncate(24 * time.Hour).Add(-time.Hour)
		_, e = f.repo.DeliverRuntimeBatch(ctx, "gateway", hash(name), hash("row"), []runtimesecurity.Observation{{Method: "GET", Route: "/r", Status: 201, ObservedAt: when}})
		must(e)
		return source.ID
	}
	first := add("first", real)
	second := add("second", lookalike)
	before := time.Now().UTC().Truncate(24 * time.Hour)
	scope := RuntimeEvidenceScope{Service: lookalike, From: before.Add(-24 * time.Hour), To: before}
	ordinary, e := f.repo.CreateOperationsReport(ctx, f.ws.ID, f.user.ID, OperationsReportInput{Title: "ordinary", Scope: scope})
	must(e)
	if ordinary.Window.Total != 1 || ordinary.Window.Items[0].SourceID != first {
		t.Fatal("issued reference did not identify original service")
	}
	scope.Service = key.service(lookalike)
	schedule, e := f.repo.SaveOperationsReportSchedule(ctx, f.ws.ID, f.user.ID, 0, OperationsReportScheduleInput{Title: "historic", Period: "daily", Timezone: "UTC", Scope: scope, Enabled: true})
	must(e)
	scope.Service = lookalike
	scope.From, scope.To = time.Time{}, time.Time{}
	_, e = f.pool.Exec(ctx, `UPDATE plume.operations_report_schedules SET scope=$2 WHERE id=$1`, schedule.ID, scope)
	must(e)
	plans, e := f.repo.ListOperationsReportSchedules(ctx, f.ws.ID, f.user.ID)
	must(e)
	if len(plans) != 1 || plans[0].Scope.Service != key.service(lookalike) {
		t.Fatal("historical literal was interpreted as an issued service")
	}
	report, e := f.repo.RunOperationsReportSchedule(ctx, f.ws.ID, f.user.ID, schedule.ID)
	must(e)
	if report.Window.Total != 1 || report.Window.Items[0].SourceID != second {
		t.Fatal("legacy schedule crossed into another service")
	}
	filter := RuntimeEvidenceScope{Service: key.service(lookalike)}
	reports, e := f.repo.ListOperationsReports(ctx, f.ws.ID, f.user.ID, filter)
	must(e)
	if len(reports) != 1 || reports[0].ID != report.ID {
		t.Fatal("list treated a legacy literal as a second result reference")
	}
}
