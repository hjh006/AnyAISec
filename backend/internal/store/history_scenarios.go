package store

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

// Only the pre-results adapters with no executable scope or remediation links
// are eligible. A projection never gains the authority of a current engine.
func projectHistoryScenarios(ctx context.Context, tx pgx.Tx, ws int64) (int64, error) {
	ids, err := historyIDs(ctx, tx, `SELECT id FROM plume.scenario_check_runs WHERE workspace_id=$1
		AND snapshot->>'engineVersion' IN ('existing-detectors-adapter-v1','existing-detectors-adapter-v2')
		ORDER BY id FOR UPDATE`, ws)
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	key, err := loadFlowResultKey(ctx, tx, ws)
	if err != nil {
		return 0, err
	}
	var changed int64
	for _, id := range ids {
		var r ScenarioCheckRun
		var stored, before, after string
		var linked bool
		err := tx.QueryRow(ctx, `SELECT s.snapshot,s.snapshot_digest,coalesce(h.source_digest,''),coalesce(h.result_digest,''),
			EXISTS(SELECT FROM plume.scenario_check_remediations l WHERE l.workspace_id=s.workspace_id AND l.run_id=s.id)
			FROM plume.scenario_check_runs s LEFT JOIN plume.history_result_receipts h
			ON h.workspace_id=s.workspace_id AND h.kind='scenario' AND h.record_id=s.id
			WHERE s.workspace_id=$1 AND s.id=$2 AND s.asset_id=(s.snapshot->>'assetId')::bigint
			AND coalesce(s.activity_id,0)=coalesce((s.snapshot->>'activityId')::bigint,0)
			AND s.scenario=s.snapshot->>'scenario' AND s.task=coalesce(s.snapshot->>'task','')
			AND s.created_by=(s.snapshot->>'createdBy')::bigint`, ws, id).Scan(&r, &stored, &before, &after, &linked)
		if err != nil {
			return 0, err
		}
		if r.ID != id || r.SnapshotDigest != stored || ScenarioCheckRunSnapshotDigest(r) != stored {
			return 0, ErrReportArchiveIntegrity
		}
		if after != "" || r.OriginalSnapshotDigest != "" {
			if before != r.OriginalSnapshotDigest || after != stored {
				return 0, ErrReportArchiveIntegrity
			}
			continue
		}
		if linked || r.Scope != nil || len(r.Actions) != 0 {
			return 0, ErrConflict
		}
		out, err := historyScenarioResult(key, r)
		if err != nil {
			return 0, err
		}
		if err = historyReceipt(ctx, tx, ws, "scenario", id, stored, out.SnapshotDigest); err != nil {
			return 0, err
		}
		var saved ScenarioCheckRun
		if err = tx.QueryRow(ctx, `UPDATE plume.scenario_check_runs SET snapshot=$3,snapshot_digest=$4
			WHERE workspace_id=$1 AND id=$2 AND snapshot_digest=$5 RETURNING snapshot`, ws, id, out, out.SnapshotDigest, stored).Scan(&saved); err != nil {
			return 0, err
		}
		if saved.SnapshotDigest != out.SnapshotDigest || ScenarioCheckRunSnapshotDigest(saved) != out.SnapshotDigest {
			return 0, ErrReportArchiveIntegrity
		}
		changed++
	}
	return changed, nil
}

// Keep the frozen decisions, dates and identifier relationships. Re-evaluating
// today’s controls or templates would change the meaning of a historical run.
func historyScenarioResult(k flowResultKey, r ScenarioCheckRun) (ScenarioCheckRun, error) {
	if !validScenarioTask(r.Scenario, r.Task) || r.Scenario == "" || r.Status != "completed" || r.Mode != "stored_observations" ||
		resultEnum(r.Outcome, "compliant", "non_compliant", "needs_verification") == "" ||
		(r.RetestState != "" && resultEnum(r.RetestState, "not_retested", "same_source_observation", "new_source_observation") == "") {
		return ScenarioCheckRun{}, ErrReportArchiveIntegrity
	}
	out := scenarioPublicView(k, r)
	out.OriginalSnapshotDigest = r.SnapshotDigest
	ref := func(domain, value string) string {
		if domain == "finding" && resultEnum(value, "pg_public_select", "classification_consistency", "protection_coverage") != "" ||
			domain == "evidence" && resultEnum(value, "postgres_inspection", "classification", "classification_engine", "catalog_assessment") != "" {
			return value
		}
		return k.ref("history-scenario-"+domain, value)
	}
	refs := func(domain string, ids []string) []string {
		v := make([]string, len(ids))
		for i, id := range ids {
			v[i] = ref(domain, id)
		}
		return v
	}
	for _, f := range r.Findings {
		if f.Remediation.Executable || f.Remediation.Target != nil || f.ActionID != nil {
			return ScenarioCheckRun{}, ErrConflict
		}
		if resultEnum(f.Outcome, "compliant", "non_compliant", "needs_verification") == "" {
			return ScenarioCheckRun{}, ErrReportArchiveIntegrity
		}
		out.Findings = append(out.Findings, ScenarioCheckFinding{ID: ref("finding", f.ID), Outcome: f.Outcome, CheckID: f.CheckID,
			RequirementCode: resultEnum(f.RequirementCode, "G02", "G03"), RuleVersion: ref("rule", f.RuleVersion), EvidenceRefs: refs("evidence", f.EvidenceRefs)})
	}
	for _, e := range r.Evidence {
		if e.Digest != assessmentDigest(scenarioCanonicalJSON(e.Snapshot)) {
			return ScenarioCheckRun{}, ErrReportArchiveIntegrity
		}
		// The v1/v2 payloads embed whole asset records and inspections. Read
		// only result fields. Never infer an observation ID from the live DB.
		var data struct {
			Revision          int64  `json:"revision,omitempty"`
			CurrentRevision   int64  `json:"currentRevision,omitempty"`
			SourceRevision    *int64 `json:"sourceRevision,omitempty"`
			Current           *bool  `json:"current,omitempty"`
			Complete          *bool  `json:"complete,omitempty"`
			Usable            *bool  `json:"usable,omitempty"`
			ManuallyConfirmed *bool  `json:"manuallyConfirmed,omitempty"`
			RulesCurrent      *bool  `json:"rulesCurrent,omitempty"`
			Stale             *bool  `json:"stale,omitempty"`
			Comparison        string `json:"comparison,omitempty"`
		}
		if err := json.Unmarshal(e.Snapshot, &data); err != nil {
			return ScenarioCheckRun{}, err
		}
		data.Comparison = resultEnum(data.Comparison, "matched", "conflict", "insufficient", "unreviewed")
		raw, err := json.Marshal(data)
		if err != nil {
			return ScenarioCheckRun{}, err
		}
		snapshot := scenarioCanonicalJSON(raw)
		out.Evidence = append(out.Evidence, ScenarioCheckEvidence{ID: ref("evidence", e.ID), Source: resultEnum(e.Source, "postgresql", "discovery", "classification_snapshot", "classification_engine", "api_validation", "runtime", "runtime_policy", "openapi"),
			Record: ref("record", e.Record), ObservedAt: e.ObservedAt, Digest: assessmentDigest(snapshot), Snapshot: snapshot})
	}
	for _, rule := range r.ReportRequirements {
		out.ReportRequirements = append(out.ReportRequirements, ScenarioCheckReportRequirement{
			Key: ref("requirement", rule.Key), Status: resultEnum(rule.Status, "available", "partial", "missing"),
			Applicability: resultEnum(rule.Applicability, "applicable", "conditional"), FindingIDs: refs("finding", rule.FindingIDs), EvidenceRefs: refs("evidence", rule.EvidenceRefs)})
	}
	out.SnapshotDigest = ScenarioCheckRunSnapshotDigest(out)
	return out, nil
}
