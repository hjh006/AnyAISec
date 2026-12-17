package store

import (
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
)

func TestCatalogPayloadSharingAndOnlineCompaction(t *testing.T) {
	f := assessmentSourceTestStore(t)
	other := assessmentSourceTestStore(t)
	ctx, ws := t.Context(), f.ws.ID
	_, run := f.discovery(t, "mysql")
	// Real claims, versioned rules, submissions and check evidence through the public store paths.
	for range 100 {
		run("collect", "success", []collector.DiscoveryTable{assessmentSourceTable("customers", "email")})
	}
	var receipts, bodies, runs, valid int
	err := f.pool.QueryRow(ctx, `SELECT count(*),count(distinct r.payload_id),count(distinct a.run_id),
 count(*) FILTER(WHERE (a.assessment->>'runId')::bigint=a.run_id AND a.assessment->>'factDigest'=a.fact_digest
 AND a.assessment ? 'observedAt' AND a.assessment ? 'collectionStartedAt' AND a.assessment ? 'appliedRules'
 AND NOT (r.assessment ? 'appliedRules'))
 FROM plume.catalog_assessment_receipts r JOIN plume.catalog_classification_assessments a USING(id)
 WHERE r.workspace_id=$1`, ws).Scan(&receipts, &bodies, &runs, &valid)
	if err != nil || receipts != 100 || bodies != 1 || runs != 100 || valid != 100 {
		t.Fatalf("receipts=%d bodies=%d runs=%d valid=%d error=%v", receipts, bodies, runs, valid, err)
	}
	must := func(q string) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, q, ws); err != nil {
			t.Fatal(err)
		}
	}
	// An equal digest alone must never substitute different content.
	must(`UPDATE plume.catalog_classification_assessments SET assessment=assessment||'{"extra":true}'::jsonb WHERE workspace_id=$1 AND id=(SELECT min(id) FROM plume.catalog_assessment_receipts WHERE workspace_id=$1)`)
	must(`UPDATE plume.catalog_classification_assessments SET classification_revision=classification_revision+1 WHERE workspace_id=$1 AND id=(SELECT max(id) FROM plume.catalog_assessment_receipts WHERE workspace_id=$1)`)
	if err = f.pool.QueryRow(ctx, `SELECT count(*) FROM plume.catalog_assessment_payloads WHERE workspace_id=$1`, ws).Scan(&bodies); err != nil || bodies != 3 {
		t.Fatalf("distinct snapshots %d %v", bodies, err)
	}
	// Simulate two inline historical receipts, preserving every field and FK.
	must(`UPDATE plume.catalog_assessment_receipts r SET payload_id=NULL,assessment=a.assessment FROM
 (SELECT * FROM plume.catalog_classification_assessments WHERE workspace_id=$1 ORDER BY id LIMIT 2) a WHERE r.id=a.id`)
	before := func() string {
		t.Helper()
		var hash string
		if e := f.pool.QueryRow(ctx, `SELECT md5(string_agg(to_jsonb(a)::text,'' ORDER BY id)) FROM plume.catalog_classification_assessments a WHERE workspace_id=$1`, ws).Scan(&hash); e != nil {
			t.Fatal(e)
		}
		return hash
	}
	sum := before()
	if v, e := f.repo.CompactAssessments(ctx, other.ws.Slug, 0, true); e != nil || v.Rows != 0 {
		t.Fatal("wrong scope", v, e)
	}
	if v, e := f.repo.CompactAssessments(ctx, f.ws.Slug, 0, false); e != nil || v.Rows != 2 || v.StoredBytes <= 0 || v.Applied {
		t.Fatal("preview", v, e)
	}
	if v, e := f.repo.CompactAssessments(ctx, f.ws.Slug, 0, true); e != nil || v.Rows != 2 || !v.Applied || v.More {
		t.Fatal("compact", v, e)
	}
	if v, e := f.repo.CompactAssessments(ctx, f.ws.Slug, 0, true); e != nil || v.Rows != 0 || sum != before() {
		t.Fatal("repeat", v, e)
	}
	if _, e := f.pool.Exec(ctx, `UPDATE plume.catalog_classification_assessments SET workspace_id=$2 WHERE workspace_id=$1`, ws, other.ws.ID); e == nil {
		t.Fatal("cross-tenant reassignment")
	}
	must(`DELETE FROM plume.catalog_classification_assessments WHERE workspace_id=$1`)
	if err = f.pool.QueryRow(ctx, `SELECT count(*) FROM plume.catalog_assessment_payloads WHERE workspace_id=$1`, ws).Scan(&bodies); err != nil || bodies != 0 {
		t.Fatal("stranded payloads", bodies, err)
	}
}
