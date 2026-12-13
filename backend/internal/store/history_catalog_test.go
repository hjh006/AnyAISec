package store

import (
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
)

func TestHistoryResultCatalogBatches(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx, ws := t.Context(), f.ws.ID
	_, run := f.discovery(t, "mysql")
	for i := 0; i < 2; i++ {
		run("collect", "success", []collector.DiscoveryTable{assessmentSourceTable("customers", "email")})
	}
	const marker = "fixture-private-catalog-comment"
	exec := func(q string) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, q, ws, marker); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE plume.catalog_history SET metadata=jsonb_set(metadata,'{observed,comment}',to_jsonb($2::text)) WHERE workspace_id=$1`)
	exec(`UPDATE plume.catalog_entries SET metadata=jsonb_set(metadata,'{comment}',to_jsonb($2::text)) WHERE workspace_id=$1`)
	exec(`UPDATE plume.catalog_classification_assessments SET assessment=jsonb_set(
       jsonb_set(assessment,'{fields,0,comment}',to_jsonb($2::text)),'{appliedRules,0,expression}',to_jsonb($2::text))
       WHERE workspace_id=$1`)
	verify := func(want bool) {
		t.Helper()
		var found bool
		var n, bad int
		err := f.pool.QueryRow(ctx, `SELECT EXISTS(
    SELECT FROM plume.catalog_entries WHERE workspace_id=$1 AND strpos(metadata::text,$2)>0 UNION ALL
    SELECT FROM plume.catalog_history WHERE workspace_id=$1 AND strpos(metadata::text,$2)>0 UNION ALL
    SELECT FROM plume.catalog_classification_assessments WHERE workspace_id=$1 AND strpos(assessment::text,$2)>0
  ),count(*),count(*) FILTER(WHERE (assessment->>'runId')::bigint IS DISTINCT FROM run_id OR
       fact_digest IS DISTINCT FROM assessment->>'factDigest' OR (assessment->>'assetId')::bigint IS DISTINCT FROM asset_id)
      FROM plume.catalog_classification_assessments WHERE workspace_id=$1`, ws, marker).Scan(&found, &n, &bad)
		if err != nil || found != want || n != 2 || bad != 0 {
			t.Fatalf("catalog verification: marker=%v count=%d invalid=%d error=%v", found, n, bad, err)
		}
	}
	verify(true)
	preview, err := f.repo.ProjectHistory(ctx, f.ws.Slug, false)
	if err != nil || preview.Changed["catalog"] < 4 {
		t.Fatalf("catalog preview %v %v", preview, err)
	}
	verify(true)
	result, err := f.repo.ProjectHistory(ctx, f.ws.Slug, true)
	if err != nil || result.Changed["catalog"] != preview.Changed["catalog"] {
		t.Fatalf("catalog result %v %v", result, err)
	}
	verify(false)
	// A valid replacement origin is still selected by the legacy candidate
	// filter, but must not count as another change in a rehearsal.
	if _, err = f.pool.Exec(ctx, "UPDATE plume.catalog_history SET origin='historical' WHERE workspace_id=$1", ws); err != nil {
		t.Fatal(err)
	}
	preview, err = f.repo.ProjectHistory(ctx, f.ws.Slug, false)
	if err != nil || preview.Changed["catalog"] != 0 {
		t.Fatal("false positive in clean rehearsal", preview, err)
	}
	again, err := f.repo.ProjectHistory(ctx, f.ws.Slug, true)
	if err != nil || again.Changed["catalog"] != 0 {
		t.Fatalf("catalog rewrite %v %v", again, err)
	}
}

func TestCatalogRuleComparisonAfterHistoryProjection(t *testing.T) {
	rules := []collector.DiscoveryRule{{Key: "custom", Version: 2, Kind: "dictionary", Dictionary: []string{"private"}, Name: "private"}}
	a := catalogAssessmentResult(CatalogClassificationAssessment{AppliedRules: rules})
	if !a.matchesRules(rules) || len(a.AppliedRules[0].Dictionary) != 0 || a.AppliedRules[0].Name != "" {
		t.Fatal("result lost original rule binding or retained parameters")
	}
	rules[0].Dictionary = []string{"changed"}
	if a.matchesRules(rules) {
		t.Fatal("rule change went undetected")
	}
}

func TestHistoryRuleParametersAreRemovedWithoutChangingReferences(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	ws := f.ws.ID
	if _, e := f.pool.Exec(ctx, `INSERT INTO plume.discovery_rule_versions(workspace_id,rule_key,version,name,kind,target,category,expression,dictionary,status,created_by)
		VALUES($1,'customer.approved',1,'private name','keyword','metadata','business','private token','[]','retired',$2),
		($1,'customer.approved',2,'private label','dictionary','content','business','','["private marker"]','published',$2)`, ws, f.user.ID); e != nil {
		t.Fatal(e)
	}
	check := func(apply bool, want, remain int) {
		t.Helper()
		result, err := f.repo.ProjectHistory(ctx, f.ws.Slug, apply)
		if err != nil || result.Changed["discoveryRules"] != int64(want) {
			t.Fatal(result, err)
		}
		var rows, private, active int
		err = f.pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE name<>rule_key OR dictionary<>'[]' OR expression<>''),
		count(*) FILTER(WHERE status='published' AND version=2 AND category='business' AND kind='dictionary')
		FROM plume.discovery_rule_versions WHERE workspace_id=$1 AND rule_key='customer.approved'`, ws).Scan(&rows, &private, &active)
		if err != nil || rows != 2 || private != remain || active != 1 {
			t.Fatal("changed a reference or kept parameters", err)
		}
	}
	check(false, 2, 2)
	check(true, 2, 0)
	check(true, 0, 0)
}
