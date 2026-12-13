package store

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestHistoryScenariosAnchorsAndDecisions(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx, ws, actor := t.Context(), f.ws.ID, f.user.ID
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	tx, err := f.pool.Begin(ctx)
	must(err)
	defer tx.Rollback(ctx)
	const marker = "fixture-private-scenario"
	now := time.Now().UTC().Truncate(time.Microsecond)
	newFixture := func(version string) ScenarioCheckRun {
		t.Helper()
		evidence := scenarioCanonicalJSON(json.RawMessage(`{"inspection":{"record":"fixture-private-scenario"},"current":false,"sourceRevision":32}`))
		r := ScenarioCheckRun{EngineVersion: version, Scenario: "personal", Task: "pia", Status: "completed", Mode: "stored_observations", AssetID: 7, AssetName: marker,
			CreatedAt: now, CreatedBy: actor, Actor: marker, Outcome: "non_compliant", RetestState: "not_retested", Counts: ScenarioCheckCounts{NonCompliant: 1},
			Warnings: []string{marker}, Findings: []ScenarioCheckFinding{{ID: "pg_public_select", Observed: marker, RuleVersion: marker, RequirementCode: "G03",
				Outcome: "non_compliant", EvidenceRefs: []string{"postgres_inspection"}, Remediation: ScenarioCheckRemediation{Advice: marker}}},
			Evidence:           []ScenarioCheckEvidence{{ID: "postgres_inspection", Source: "postgresql", Record: marker, Snapshot: evidence, ObservedAt: &now, Digest: assessmentDigest(evidence)}},
			ReportRequirements: []ScenarioCheckReportRequirement{{Key: "technical_check_report", Title: marker, Status: "available", FindingIDs: []string{"pg_public_select"}, EvidenceRefs: []string{"postgres_inspection"}}}}
		must(tx.QueryRow(ctx, `INSERT INTO plume.scenario_check_runs(workspace_id,asset_id,scenario,task,created_by,snapshot,snapshot_digest)
			VALUES($1,7,'personal','pia',$2,'{}','') RETURNING id`, ws, actor).Scan(&r.ID))
		r.SnapshotDigest = ScenarioCheckRunSnapshotDigest(r)
		return r
	}
	save := func(r ScenarioCheckRun) {
		t.Helper()
		_, err := tx.Exec(ctx, "UPDATE plume.scenario_check_runs SET snapshot=$2,snapshot_digest=$3 WHERE id=$1", r.ID, r, r.SnapshotDigest)
		must(err)
	}
	one, two := newFixture("existing-detectors-adapter-v1"), newFixture("existing-detectors-adapter-v2")
	two.PreviousRunID = &one.ID
	two.RetestState = "same_source_observation"
	two.SnapshotDigest = ScenarioCheckRunSnapshotDigest(two)
	save(one)
	save(two)
	for _, want := range []int64{2, 0} {
		n, err := projectHistoryScenarios(ctx, tx, ws)
		must(err)
		if n != want {
			t.Fatalf("converted %d histories, want %d", n, want)
		}
	}
	for _, old := range []ScenarioCheckRun{one, two} {
		var r ScenarioCheckRun
		var before, after string
		var clean bool
		must(tx.QueryRow(ctx, `SELECT s.snapshot,h.source_digest,h.result_digest,strpos(s.snapshot::text,$3)=0 FROM plume.scenario_check_runs s
			JOIN plume.history_result_receipts h ON h.workspace_id=s.workspace_id AND h.kind='scenario' AND h.record_id=s.id
			WHERE s.workspace_id=$1 AND s.id=$2 AND s.snapshot_digest=h.result_digest`, ws, old.ID, marker).Scan(&r, &before, &after, &clean))
		if !clean || before != old.SnapshotDigest || r.OriginalSnapshotDigest != before || after == before || after != ScenarioCheckRunSnapshotDigest(r) || after != r.SnapshotDigest {
			t.Fatal("text survived or a digest anchor was lost")
		}
		if r.CreatedBy != actor || r.Counts != old.Counts || r.Outcome != old.Outcome || r.RetestState != old.RetestState || len(r.Findings) != 1 || r.Findings[0].Outcome != "non_compliant" || r.Findings[0].Remediation.Executable || len(r.Evidence) != 1 || r.Findings[0].EvidenceRefs[0] != r.Evidence[0].ID || r.ReportRequirements[0].FindingIDs[0] != r.Findings[0].ID {
			t.Fatal("historical outcome or references changed")
		}
		if old.PreviousRunID != nil && (r.PreviousRunID == nil || *r.PreviousRunID != *old.PreviousRunID) {
			t.Fatal("lost retest")
		}
	}
	r := newFixture("existing-detectors-adapter-v2")
	r.AssetName = "tampered"
	save(r)
	if _, err := projectHistoryScenarios(ctx, tx, ws); !errors.Is(err, ErrReportArchiveIntegrity) {
		t.Fatal("damaged snapshot was accepted")
	}
	r.Evidence[0].Digest = strings.Repeat("0", 64)
	r.SnapshotDigest = ScenarioCheckRunSnapshotDigest(r)
	save(r)
	if _, err := projectHistoryScenarios(ctx, tx, ws); !errors.Is(err, ErrReportArchiveIntegrity) {
		t.Fatal("damaged evidence was accepted")
	}
	r.Evidence[0].Digest = assessmentDigest(r.Evidence[0].Snapshot)
	r.Findings[0].Remediation.Executable = true
	r.SnapshotDigest = ScenarioCheckRunSnapshotDigest(r)
	save(r)
	if _, err := projectHistoryScenarios(ctx, tx, ws); !errors.Is(err, ErrConflict) {
		t.Fatal("executable result was silently changed")
	}
	var n int
	must(tx.QueryRow(ctx, "SELECT count(*) FROM plume.history_result_receipts WHERE workspace_id=$1 AND kind='scenario' AND record_id=$2", ws, r.ID).Scan(&n))
	if n != 0 {
		t.Fatal("failed verification left a receipt")
	}
}
