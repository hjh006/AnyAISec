package store_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/jackc/pgx/v5/pgxpool"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

func TestCatalogGraphAndClassificationCheckLifecycle(t *testing.T) {
	dsn := os.Getenv("PLUME_STORE_TEST_DSN")
	if dsn == "" {
		t.Skip("set PLUME_STORE_TEST_DSN to a disposable PostgreSQL database")
	}
	ctx := t.Context()
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(pool.Close)
	repo := store.New(pool)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(repo.Migrate(ctx))
	slug := fmt.Sprintf("catalog-linked-%d", time.Now().UnixNano())
	must(repo.Bootstrap(ctx, slug, "unused", slug, "Catalog linked test"))
	must(repo.ProvisionReviewer(ctx, slug, slug+"-reviewer", "unused"))
	owner, e := repo.FindUser(ctx, slug)
	must(e)
	reviewer, e := repo.FindUser(ctx, slug+"-reviewer")
	must(e)
	ws, e := repo.Membership(ctx, owner.ID, slug)
	must(e)
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = pool.Exec(c, `DELETE FROM plume.workspaces WHERE id=$1`, ws.ID)
		_, _ = pool.Exec(c, `DELETE FROM plume.users WHERE username=ANY($1)`, []string{slug, slug + "-reviewer"})
	})
	token := fmt.Sprintf("%x", sha256.Sum256([]byte(slug)))
	config := store.DiscoverySourceInput{Source: "shared-catalog", Provider: "mysql", System: "mysql", Database: "inventory", Scopes: []string{}, IntervalMinutes: 15, Enabled: true}
	for _, invalid := range []store.DiscoverySourceInput{
		{Database: "客户13900123456", Provider: "mysql"},
		{Database: "inventory", Provider: "mysql", Scopes: []string{"private@example.invalid"}},
		{Database: "inventory", Provider: "openmetadata", Service: "password=fixture"},
	} {
		candidate := config
		candidate.Database, candidate.Provider = invalid.Database, invalid.Provider
		candidate.Scopes, candidate.Service = invalid.Scopes, invalid.Service
		if _, err := repo.SaveDiscoverySource(ctx, ws.ID, owner.ID, 0, candidate, token); !errors.Is(err, store.ErrInvalid) {
			t.Fatal("sensitive discovery configuration was not rejected")
		}
	}
	config.Service = "unused-private-service"
	source, e := repo.SaveDiscoverySource(ctx, ws.ID, owner.ID, 0, config, token)
	must(e)
	var service string
	must(pool.QueryRow(ctx, "SELECT service FROM plume.discovery_sources WHERE id=$1", source.ID).Scan(&service))
	if service != "" || source.Service != "" {
		t.Fatal("unused OpenMetadata service was retained for MySQL")
	}
	table := collector.DiscoveryTable{Database: "inventory", Schema: "inventory", Name: "customers", PermissionsStatus: "current_account_visible_grants", Fields: []collector.DiscoveryField{{Name: "email", Type: "varchar", Hits: []collector.DiscoveryHit{{RuleKey: "builtin.email", RuleVersion: 1, Category: "email", Method: "bounded_customer_sample", MatchCount: 1, ScannedCount: 1}}}}, ScannedRows: 1, Warnings: []string{}}
	counter := 0
	run := func(tables []collector.DiscoveryTable, status string) {
		t.Helper()
		must(repo.QueueDiscoverySource(ctx, ws.ID, owner.ID, source.ID, source.Revision, "collect"))
		counter++
		claim, e := repo.ClaimDiscovery(ctx, token, fmt.Sprintf("%032x", counter))
		must(e)
		if claim == nil {
			t.Fatal("no lease")
		}
		input := store.DiscoverySubmission{SourceID: source.ID, Revision: source.Revision, RunRef: claim.RunRef, Status: status, ObservedAt: time.Now().UTC(), Result: collector.DiscoveryResult{Tables: tables, Coverage: collector.DiscoveryCoverage{Metadata: "observed", Content: "bounded_sample", Permissions: "current_account_visible_grants", Lineage: "unknown"}}}
		if status == "error" {
			input.ErrorCode = "collection_failed"
		}
		_, e = repo.SubmitDiscovery(ctx, token, store.CatalogFixtureResult(t, claim.Config, input))
		must(e)
	}
	run([]collector.DiscoveryTable{table}, "success")
	entries, e := repo.ListCatalogEntries(ctx, ws.ID, "table", "")
	must(e)
	if len(entries) != 1 {
		t.Fatal("no table")
	}
	assetID := entries[0].AssetID
	binding, err := repo.GetAssetClassification(ctx, ws.ID, reviewer.ID, assetID)
	must(err)
	if binding.Collection == nil || binding.Collection.Kind != "discovery" || binding.Collection.SourceID != source.ID || binding.Collection.Revision != source.Revision || binding.Collection.State != "ready" || binding.Automatic == nil {
		t.Fatalf("unexpected classification binding %+v", binding.Collection)
	}
	if e = repo.QueueDiscoverySource(ctx, ws.ID, reviewer.ID, source.ID, source.Revision, "collect"); !errors.Is(e, store.ErrForbidden) {
		t.Fatal("reviewer queued collection", e)
	}
	var basis, historicalBasis string
	must(pool.QueryRow(ctx, `SELECT a.classification_basis,h.basis FROM plume.assets a
		JOIN plume.asset_classification_history h ON h.asset_id=a.id AND h.revision=a.classification_revision
		WHERE a.id=$1`, assetID).Scan(&basis, &historicalBasis))
	if basis != "依据源内格式统计自动分类" || historicalBasis != basis {
		t.Fatal("automatic classification stored the source label or lost its result")
	}
	var checkID int64
	must(pool.QueryRow(ctx, `SELECT check_id FROM plume.catalog_check_bindings WHERE workspace_id=$1 AND asset_id=$2`, ws.ID, assetID).Scan(&checkID))
	detail, e := repo.CheckDetail(ctx, ws.ID, owner.ID, checkID)
	must(e)
	if len(detail.Evidence) != 1 || detail.Evidence[0].Catalog == nil || detail.CanSubmit {
		t.Fatal("automatic origin must await manual classification and a newer positive source run")
	}
	classify := func(category, level string) {
		t.Helper()
		classification, e := repo.GetAssetClassification(ctx, ws.ID, owner.ID, assetID)
		must(e)
		_, e = repo.UpdateAssetClassification(ctx, ws.ID, owner.ID, assetID, store.AssetClassificationInput{Revision: classification.Revision, Category: category, BusinessLevel: level, StatutoryCategory: "general", Basis: "confirmed using business purpose and retained source evidence"})
		must(e)
	}

	must(repo.QueueDiscoverySource(ctx, ws.ID, owner.ID, source.ID, source.Revision, "collect"))
	counter++
	beforeManual, e := repo.ClaimDiscovery(ctx, token, fmt.Sprintf("%032x", counter))
	must(e)
	classify("personal", "internal")
	if e = repo.SubmitCheck(ctx, ws.ID, owner.ID, checkID); !errors.Is(e, store.ErrEvidenceRequired) {
		t.Fatalf("old pre-manual source evidence accepted: %v", e)
	}

	_, e = repo.SubmitDiscovery(ctx, token, store.CatalogFixtureResult(t, beforeManual.Config, store.DiscoverySubmission{SourceID: source.ID, Revision: source.Revision, RunRef: beforeManual.RunRef, Status: "success", ObservedAt: time.Now().UTC(), Result: collector.DiscoveryResult{Tables: []collector.DiscoveryTable{table}, Coverage: collector.DiscoveryCoverage{Metadata: "observed", Content: "bounded_sample"}}}))
	must(e)
	detail, e = repo.CheckDetail(ctx, ws.ID, owner.ID, checkID)
	must(e)
	if detail.CanSubmit {
		t.Fatal("collection leased before manual confirmation was accepted as fresh source evidence")
	}
	run([]collector.DiscoveryTable{table}, "success")
	detail, e = repo.CheckDetail(ctx, ws.ID, owner.ID, checkID)
	must(e)
	if !detail.CanSubmit {
		t.Fatal("new compatible positive source not submittable")
	}
	must(repo.SubmitCheck(ctx, ws.ID, owner.ID, checkID))
	detail, e = repo.CheckDetail(ctx, ws.ID, reviewer.ID, checkID)
	must(e)
	must(repo.ReviewCheck(ctx, ws.ID, reviewer.ID, checkID, detail.ReviewRevision, "changes", "refresh source after remediation"))
	stamp := time.Now().UTC()
	must(repo.AddEvidence(ctx, ws.ID, owner.ID, checkID, store.EvidenceInput{Kind: "remediation", SourceSystem: "classification governance", SourceRecord: "remediation-1", Summary: "confirmed classification and source access scope", ObservedAt: stamp}))
	must(repo.AddEvidence(ctx, ws.ID, owner.ID, checkID, store.EvidenceInput{Kind: "retest", SourceSystem: "manual", SourceRecord: "manual-retest", Summary: "cannot replace fresh collector evidence", ObservedAt: time.Now().UTC()}))
	if e = repo.SubmitCheck(ctx, ws.ID, owner.ID, checkID); !errors.Is(e, store.ErrEvidenceRequired) {
		t.Fatalf("manual retest bypassed source guard %v", e)
	}
	run(nil, "error")
	if e = repo.SubmitCheck(ctx, ws.ID, owner.ID, checkID); !errors.Is(e, store.ErrEvidenceRequired) {
		t.Fatalf("failed source accepted %v", e)
	}
	run([]collector.DiscoveryTable{table}, "success")
	must(repo.SubmitCheck(ctx, ws.ID, owner.ID, checkID))
	detail, e = repo.CheckDetail(ctx, ws.ID, reviewer.ID, checkID)
	must(e)
	if !detail.CanVerify {
		t.Fatal("fresh positive retest not reviewable")
	}
	must(repo.ReviewCheck(ctx, ws.ID, reviewer.ID, checkID, detail.ReviewRevision, "verified", "independent current source review"))
	sourceToken := fmt.Sprintf("%x", sha256.Sum256([]byte(slug+"-runtime")))
	runtimeSource, e := repo.CreateRuntimeSource(ctx, ws.ID, owner.ID, "OTLP fixture", "Catalog API", "otlp", sourceToken)
	must(e)
	projected := projectCatalogTrace(t, source.ID, source.Revision, table.Name)
	wrong := projected
	wrong.Route = "/wrong-system"
	wrong.DatabaseTargets = append([]runtimesecurity.DatabaseTarget(nil), projected.DatabaseTargets...)
	wrong.DatabaseTargets[0].System = "postgresql"
	stale := projected
	stale.Route = "/stale-revision"
	stale.DatabaseTargets = append([]runtimesecurity.DatabaseTarget(nil), projected.DatabaseTargets...)
	stale.DatabaseTargets[0].CatalogRevision++
	_, e = repo.DeliverRuntimeBatch(ctx, "otlp", sourceToken, fmt.Sprintf("%x", sha256.Sum256([]byte("cross-system-fixture"))), []runtimesecurity.Observation{projected, wrong, stale})
	must(e)
	_ = runtimeSource
	graph, e := repo.DataFlows(ctx, ws.ID, owner.ID, store.DataFlowFilter{})
	must(e)
	tableNode := "table:" + fmt.Sprint(assetID)
	edges := 0
	for _, edge := range graph.Edges {
		if edge.Relation == "database_target" && edge.To == tableNode {
			edges++
		}
	}
	if edges != 1 {
		t.Fatalf("cross-system or MySQL namespace canonicalization wrong edges=%d", edges)
	}
	investigation, e := repo.InvestigateDataFlows(ctx, ws.ID, owner.ID, store.DataFlowFilter{Focus: tableNode})
	must(e)
	if len(investigation.Items) != 1 || investigation.Items[0].Route == projected.Route || investigation.Items[0].SourceID != runtimeSource.ID || len(investigation.Items[0].DatabaseTargets) != 1 || investigation.Items[0].DatabaseTargets[0].System != "mysql" || investigation.Items[0].DatabaseTargets[0].CatalogRevision != source.Revision {
		t.Fatalf("table focus leaked wrong system: %+v", investigation.Items)
	}

	// A legacy managed-PG directory and a new native-PG source can share an alias.
	// Two different Asset IDs are ambiguous even when every table name matches.
	legacyConfig := store.ManagedPostgresInput{Host: "sample-db", Port: 5432, Database: "inventory", User: "reader", Schemas: []string{"inventory"}, IntervalMinutes: 15, Enabled: true, EncryptedPassword: []byte("fixture-ciphertext")}
	legacy, e := repo.CreateManagedPostgresJob(ctx, ws.ID, owner.ID, "pg-alias", fmt.Sprintf("%x", sha256.Sum256([]byte(slug+"-legacy"))), legacyConfig)
	must(e)
	must(repo.QueueManagedPostgresJob(ctx, ws.ID, owner.ID, legacy.ID))
	legacyClaim, e := repo.ClaimManagedPostgresJob(ctx, "catalog-pg-alias", time.Minute)
	must(e)
	if legacyClaim == nil || legacyClaim.JobID != legacy.ID {
		t.Fatal("legacy fixture lease mismatch")
	}
	pgHandle := store.CatalogFixtureRef("table", "postgresql", "inventory", table.Schema, table.Name)
	_, e = repo.FinishManagedPostgresJob(ctx, *legacyClaim, store.AutomationDelivery{Digest: fmt.Sprintf("%x", sha256.Sum256([]byte("legacy-alias-facts"))), ObservedAt: time.Now().UTC(), Assets: []store.CollectedAsset{{SourceRef: "inventory." + pgHandle, Name: pgHandle}}, PostgresTables: []collector.PostgreSQLTable{{Asset: collector.Asset{SourceRef: "inventory." + pgHandle, Name: pgHandle}, Schema: "inventory", Columns: []collector.PostgreSQLColumn{{Name: "email", Type: "text", Ordinal: 1}}, Grants: []collector.PostgreSQLGrant{}, Warnings: []string{}}}})
	must(e)
	nativeToken := fmt.Sprintf("%x", sha256.Sum256([]byte(slug+"-native-pg")))
	native, e := repo.SaveDiscoverySource(ctx, ws.ID, owner.ID, 0, store.DiscoverySourceInput{Source: "pg-alias", Provider: "postgresql", System: "postgresql", Database: "inventory", Scopes: []string{"inventory"}, IntervalMinutes: 15, Enabled: true}, nativeToken)
	must(e)
	nativeClaim, e := repo.ClaimDiscovery(ctx, nativeToken, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	must(e)
	_, e = repo.SubmitDiscovery(ctx, nativeToken, store.CatalogFixtureResult(t, nativeClaim.Config, store.DiscoverySubmission{SourceID: native.ID, Revision: native.Revision, RunRef: nativeClaim.RunRef, Status: "success", ObservedAt: time.Now().UTC(), Result: collector.DiscoveryResult{Tables: []collector.DiscoveryTable{table}, Coverage: collector.DiscoveryCoverage{Metadata: "observed", Content: "bounded_sample"}}}))
	must(e)
	_, e = repo.DeliverRuntimeBatch(ctx, "otlp", sourceToken, fmt.Sprintf("%x", sha256.Sum256([]byte("ambiguous-pg-alias"))), []runtimesecurity.Observation{{Method: "GET", Route: "/ambiguous-pg", Status: 200, ObservedAt: time.Now().UTC(), DatabaseTargets: []runtimesecurity.DatabaseTarget{{System: "postgresql", Source: "pg-alias", Database: "inventory", Schema: "inventory", Table: pgHandle, Operation: "SELECT"}}}})
	must(e)
	graph, e = repo.DataFlows(ctx, ws.ID, owner.ID, store.DataFlowFilter{})
	must(e)
	ambiguous := false
	for _, warning := range graph.Warnings {
		if warning == "ambiguous_database_target" {
			ambiguous = true
		}
	}
	if !ambiguous {
		t.Fatal("PG legacy/native alias was not marked ambiguous")
	}
	for _, edge := range graph.Edges {
		if edge.Relation == "database_target" && edge.To != tableNode {
			t.Fatal("ambiguous PG alias produced a precise edge")
		}
	}
	report, e := repo.ComplianceReport(ctx, ws.ID, owner.ID, 0)
	must(e)
	if report.CatalogDiscovery == nil || len(report.CatalogDiscovery.Assessments) == 0 {
		t.Fatal("catalog assessment references missing from report")
	}
	table.Fields[0].Hits = append(table.Fields[0].Hits, collector.DiscoveryHit{RuleKey: "builtin.financial_account", RuleVersion: 1, Category: "financial_account", Method: "source_aggregate", MatchCount: 1, ScannedCount: 1})
	run([]collector.DiscoveryTable{table}, "success")
	var newCheck int64
	must(pool.QueryRow(ctx, `SELECT max(check_id) FROM plume.catalog_check_bindings WHERE workspace_id=$1 AND asset_id=$2`, ws.ID, assetID).Scan(&newCheck))
	if newCheck == checkID {
		t.Fatal("verified check did not reopen on higher positive conflict")
	}
	classification, e := repo.GetAssetClassification(ctx, ws.ID, owner.ID, assetID)
	must(e)
	if classification.Asset.Category != "personal" || classification.Origin != "manual" {
		t.Fatal("source overrode manual classification")
	}
	revised := source.DiscoverySourceInput
	revised.Provider = "openmetadata"
	revised.Service = "service"
	_, e = repo.SaveDiscoverySource(ctx, ws.ID, owner.ID, source.ID, revised, "")
	if !errors.Is(e, store.ErrConflict) {
		t.Fatalf("provider identity switch must be rejected: %v", e)
	}
	run([]collector.DiscoveryTable{}, "success")
	investigation, e = repo.InvestigateDataFlows(ctx, ws.ID, owner.ID, store.DataFlowFilter{Focus: tableNode})
	must(e)
	if len(investigation.Items) > 0 {
		t.Fatal("omitted table remained investigable")
	}
	report, e = repo.ComplianceReport(ctx, ws.ID, owner.ID, 0)
	must(e)
	for _, evidence := range report.CatalogDiscovery.Assessments {
		if evidence.Assessment.AssetID == assetID && evidence.Current {
			t.Fatal("omitted source table evidence remained current in report")
		}
	}
	t.Log("verified canonical cross-system graph/focus, source-backed G02 evidence, fresh manual confirmation, remediation source retest, independent review, report assessment references, verified conflict reopening and immutable provider identity")
}

// Exercise the customer trace path and the server parser before ingesting the
// result into the real catalog graph, including a table and a statement marker.
func projectCatalogTrace(t *testing.T, sourceID, revision int64, table string) runtimesecurity.Observation {
	t.Helper()
	attr := func(key, value string) *commonpb.KeyValue {
		return &commonpb.KeyValue{Key: key, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: value}}}
	}
	traceID := bytes.Repeat([]byte{1}, 16)
	spanID := bytes.Repeat([]byte{2}, 8)
	now := uint64(time.Now().UnixNano())
	server := &tracepb.Span{TraceId: traceID, SpanId: spanID, Kind: tracepb.Span_SPAN_KIND_SERVER, EndTimeUnixNano: now, Attributes: []*commonpb.KeyValue{attr("http.request.method", "GET"), attr("http.route", "/privateTest"), {Key: "http.response.status_code", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: 200}}}}}
	client := &tracepb.Span{TraceId: traceID, ParentSpanId: spanID, SpanId: bytes.Repeat([]byte{3}, 8), Kind: tracepb.Span_SPAN_KIND_CLIENT, EndTimeUnixNano: now, Attributes: []*commonpb.KeyValue{attr("db.system.name", "mysql"), attr("db.namespace", "inventory"), attr("scarlet.data.source", "localOnlySource"), attr("db.collection.name", table), attr("db.operation.name", "SELECT"), attr("db.statement", "localOnlySQL")}}
	raw, err := proto.Marshal(&tracepb.TracesData{ResourceSpans: []*tracepb.ResourceSpans{{ScopeSpans: []*tracepb.ScopeSpans{{Spans: []*tracepb.Span{server, client}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	scope := runtimesecurity.CatalogTraceScope{SourceID: sourceID, Revision: revision, Provider: "mysql", System: "mysql", Source: "localOnlySource", Database: "inventory"}
	config, err := json.Marshal([]runtimesecurity.CatalogTraceScope{scope})
	if err != nil {
		t.Fatal(err)
	}
	mapping, err := runtimesecurity.NewCatalogTraceMapping(config, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	safe, err := runtimesecurity.ProjectOTLPWithCatalog(raw, bytes.Repeat([]byte{4}, 32), mapping)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"localOnlySource", table, "privateTest", "localOnlySQL", "inventory"} {
		if bytes.Contains(safe, []byte(marker)) {
			t.Fatal("trace packet contains an original value")
		}
	}
	rows, err := runtimesecurity.ParseOTLPResults(safe)
	if err != nil || len(rows) != 1 || len(rows[0].DatabaseTargets) != 1 || rows[0].DatabaseTargets[0].CatalogSourceID != sourceID {
		t.Fatal("missing approved catalog target", err)
	}
	return rows[0]
}
