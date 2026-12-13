package store

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
	"strings"

	"github.com/jackc/pgx/v5"
)

func createOperationsReportTx(ctx context.Context, tx pgx.Tx, ws, actor int64, input OperationsReportInput, scheduleID *int64, period, timezone string, storedRawSelectors bool) (OperationsInvestigationReport, error) {
	out := OperationsInvestigationReport{Title: strings.TrimSpace(input.Title), CreatedBy: actor, Scope: input.Scope, Findings: []RuntimeFinding{}, Actions: []ControlAction{}, Evidence: []ScenarioCheckEvidence{}, Coverage: []string{}, MissingConditions: []string{}, Analysis: []ScenarioCheckFinding{}, ScheduleID: scheduleID, Period: period, Timezone: timezone}
	if !validCheckText(out.Title, 120) {
		return out, ErrInvalid
	}
	role, e := checkRole(ctx, tx, ws, actor, false)
	if e != nil {
		return out, e
	}
	if !checkEditor(role) {
		return out, ErrForbidden
	}
	if !storedRawSelectors {
		out.Scope, e = resolveEvidenceResultScope(ctx, tx, ws, input.Scope)
		if e != nil {
			return out, e
		}
	}
	out.Scope, e = normalizeRuntimeEvidenceScope(out.Scope)
	if e != nil {
		return out, e
	}
	if scheduleID != nil {
		var existing int64
		e = tx.QueryRow(ctx, `SELECT id FROM plume.operations_investigation_reports WHERE workspace_id=$1 AND schedule_id=$2 AND period_start=$3 AND period_end=$4`, ws, *scheduleID, out.Scope.From, out.Scope.To).Scan(&existing)
		if e == nil {
			return readOperationsReport(ctx, tx, ws, existing)
		}
		if e != pgx.ErrNoRows {
			return out, e
		}
	}
	if e = registeredReportScope(ctx, tx, ws, out.Scope); e != nil {
		return out, e
	}
	out.Window, e = readRuntimeEvidenceWindow(ctx, tx, ws, out.Scope, 200)
	if e != nil {
		return out, e
	}
	if e = tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&out.CreatedAt); e != nil {
		return out, e
	}
	rows, e := tx.Query(ctx, `SELECT f.id,f.service,f.method,f.route,f.rule,f.source_id,f.source,f.baseline_scan_id,f.check_id,c.status,f.first_seen,f.last_positive_at,f.previous_check_id,f.retest_at,NULLIF(f.detection,'{}') FROM plume.runtime_findings f JOIN plume.checks c ON c.id=f.check_id AND c.workspace_id=f.workspace_id WHERE f.workspace_id=$1 AND ($2::bigint=0 OR COALESCE((f.detection->>'sourceId')::bigint,f.source_id)=$2) AND ($3='' OR f.service=$3) AND f.last_positive_at >= $4 AND f.first_seen <= $5 AND ($6='' OR f.method=$6) AND ($7='' OR f.route_key=$7) AND ($8='' OR f.detection->>'subjectRef'=$8) AND ($9='' OR f.detection#>>'{policy,clientIp}'=$9) ORDER BY f.last_positive_at DESC,f.id DESC LIMIT 201`, ws, out.Scope.SourceID, out.Scope.Service, out.Scope.From, out.Scope.To, out.Scope.Method, runtimeRoute(out.Scope.Route), out.Scope.SubjectRef, out.Scope.ClientIP)
	if e != nil {
		return out, e
	}
	out.Findings, e = pgx.CollectRows(rows, func(row pgx.CollectableRow) (RuntimeFinding, error) {
		var f RuntimeFinding
		e := row.Scan(&f.ID, &f.Service, &f.Method, &f.Route, &f.Rule, &f.SourceID, &f.Source, &f.BaselineScanID, &f.CheckID, &f.CheckStatus, &f.FirstSeen, &f.LastSeen, &f.PreviousCheckID, &f.RetestAt, &f.Detection)
		return f, e
	})
	if e != nil {
		return out, e
	}
	findingsTruncated := len(out.Findings) > 200
	if findingsTruncated {
		out.Findings = out.Findings[:200]
	}
	checkIDs := []int64{}
	for _, f := range out.Findings {
		checkIDs = append(checkIDs, f.CheckID)
	}
	rows, e = tx.Query(ctx, controlActionSelect+` WHERE a.workspace_id=$1 AND a.check_id=ANY($2) ORDER BY a.id DESC LIMIT 200`, ws, checkIDs)
	if e != nil {
		return out, e
	}
	out.Actions, e = pgx.CollectRows(rows, func(row pgx.CollectableRow) (ControlAction, error) { return scanControlAction(row) })
	if e != nil {
		return out, e
	}
	scopeRun := ScenarioCheckRun{Scope: &out.Scope, CreatedAt: out.CreatedAt, CreatedBy: actor, Evidence: []ScenarioCheckEvidence{}, Findings: []ScenarioCheckFinding{}}
	if e = applyScenarioRuntimeEvidence(ctx, tx, ws, &scopeRun); e != nil {
		return out, e
	}
	out.Analysis = scopeRun.Findings
	out.Evidence = scopeRun.Evidence
	key, e := loadFlowResultKey(ctx, tx, ws)
	if e != nil {
		return out, e
	}
	out = operationsReportResult(key, out)
	if findingsTruncated {
		out.MissingConditions = append(out.MissingConditions, "风险记录匹配后超过200项，导出仅含节选。")
	}
	if e = tx.QueryRow(ctx, `INSERT INTO plume.operations_investigation_reports(workspace_id,title,created_by,source_id,service,snapshot,snapshot_digest,schedule_id,period_start,period_end) VALUES($1,$2,$3,NULLIF($4,0),$5,'{}','',$6,$7,$8) RETURNING id`, ws, out.Title, actor, out.Scope.SourceID, out.Scope.Service, scheduleID, out.Scope.From, out.Scope.To).Scan(&out.ID); e != nil {
		return out, e
	}
	out.SnapshotDigest = OperationsReportSnapshotDigest(out)
	encoded, e := json.Marshal(out)
	if e != nil {
		return out, e
	}
	if len(encoded) > 8<<20 {
		return out, ErrInvalid
	}
	_, e = tx.Exec(ctx, `UPDATE plume.operations_investigation_reports SET snapshot=$3,snapshot_digest=$4 WHERE workspace_id=$1 AND id=$2`, ws, out.ID, encoded, out.SnapshotDigest)
	if e != nil {
		return out, e
	}
	summary, e := json.Marshal(operationsReportSummary(out))
	if e != nil {
		return out, e
	}
	// A separate update follows the archive invalidation trigger in this transaction.
	_, e = tx.Exec(ctx, `UPDATE plume.operations_investigation_reports SET list_summary=$3,list_signature=$4 WHERE workspace_id=$1 AND id=$2`, ws, out.ID, summary, key.mac("index", "operations-report", summary))
	return out, e
}

func operationsReportSummary(r OperationsInvestigationReport) OperationsInvestigationReport {
	r.Window.Items = nil
	r.Findings = nil
	r.Actions = nil
	r.Evidence = nil
	r.Analysis = nil
	return r
}

func runtimeRoute(route string) string { return runtimesecurity.RouteKey(route) }

func OperationsReportSnapshotDigest(report OperationsInvestigationReport) string {
	report.SnapshotDigest = ""
	report.Evidence = append([]ScenarioCheckEvidence(nil), report.Evidence...)
	for i := range report.Evidence {
		report.Evidence[i].Snapshot = scenarioCanonicalJSON(report.Evidence[i].Snapshot)
	}
	return assessmentDigest(report)
}
func readOperationsReport(ctx context.Context, tx pgx.Tx, ws, id int64) (OperationsInvestigationReport, error) {
	var report OperationsInvestigationReport
	var archiveDigest string
	e := tx.QueryRow(ctx, `SELECT snapshot,snapshot_digest FROM plume.operations_investigation_reports WHERE workspace_id=$1 AND id=$2`, ws, id).Scan(&report, &archiveDigest)
	if e != nil {
		return report, e
	}
	key, e := loadFlowResultKey(ctx, tx, ws)
	if e != nil {
		return report, e
	}
	return frozenOperationsReportResult(key, id, archiveDigest, report)
}
func frozenOperationsReportResult(key flowResultKey, id int64, archiveDigest string, report OperationsInvestigationReport) (OperationsInvestigationReport, error) {
	for i := range report.Evidence {
		report.Evidence[i].Snapshot = scenarioCanonicalJSON(report.Evidence[i].Snapshot)
	}
	if report.ResultVersion == 2 {
		if report.ID != id || !digestPattern.MatchString(archiveDigest) || report.SnapshotDigest != archiveDigest || OperationsReportSnapshotDigest(report) != archiveDigest {
			return OperationsInvestigationReport{}, ErrConflict
		}
		return report, nil
	}
	report = operationsReportResult(key, report)
	report.ID = id
	if digestPattern.MatchString(archiveDigest) {
		report.ArchiveDigest = archiveDigest
	}
	report.SnapshotDigest = OperationsReportSnapshotDigest(report)
	return report, nil
}
func (s *Store) CreateOperationsReport(ctx context.Context, ws, actor int64, input OperationsReportInput) (OperationsInvestigationReport, error) {
	var out OperationsInvestigationReport
	e := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		var e error
		out, e = createOperationsReportTx(ctx, tx, ws, actor, input, nil, "", "", false)
		return e
	})
	return out, storeError(e)
}
func (s *Store) GetOperationsReport(ctx context.Context, ws, actor, id int64) (OperationsInvestigationReport, error) {
	var out OperationsInvestigationReport
	e := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		var e error
		out, e = readOperationsReport(ctx, tx, ws, id)
		return e
	})
	return out, storeError(e)
}
func (s *Store) ListOperationsReports(ctx context.Context, ws, actor int64, scope RuntimeEvidenceScope) ([]OperationsInvestigationReport, error) {
	items := []OperationsInvestigationReport{}
	e := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		scope, e := resolveEvidenceResultScope(ctx, tx, ws, scope)
		if e != nil {
			return e
		}
		key, e := loadFlowResultKey(ctx, tx, ws)
		if e != nil {
			return e
		}
		display := projectEvidenceScope(key, scope, false)
		originalFrom, originalTo := scope.From, scope.To
		normalized, e := normalizeRuntimeEvidenceScope(scope)
		if e != nil {
			return e
		}
		scope.ClientIP = normalized.ClientIP
		var from, to any
		if !originalFrom.IsZero() {
			from = originalFrom
		}
		if !originalTo.IsZero() {
			to = originalTo
		}
		if scope.SourceID > 0 {
			var id int64
			if e = tx.QueryRow(ctx, `SELECT id FROM plume.runtime_security_sources WHERE workspace_id=$1 AND id=$2`, ws, scope.SourceID).Scan(&id); e != nil {
				return e
			}
		}
		rows, e := tx.Query(ctx, `SELECT id,snapshot_digest,doc,list_signature
			FROM (SELECT id,workspace_id,source_id,service,period_start,period_end,snapshot_digest,list_signature,
				COALESCE(list_summary,snapshot) AS doc FROM plume.operations_investigation_reports) reports
			WHERE workspace_id=$1 AND ($2::bigint=0 OR source_id=$2)
			  AND ($3='' OR service=CASE WHEN doc->>'resultVersion'='2' THEN $10 ELSE $3 END)
			  AND ($4='' OR doc#>>'{scope,method}'=$4)
			  AND ($5='' OR doc#>>'{scope,route}'=CASE WHEN doc->>'resultVersion'='2' THEN $11 ELSE $5 END)
			  AND ($6='' OR doc#>>'{scope,subjectRef}'=$6) AND ($7='' OR doc#>>'{scope,clientIp}'=$7)
			  AND ($8::timestamptz IS NULL OR period_end>=$8) AND ($9::timestamptz IS NULL OR period_start<=$9)
			ORDER BY id DESC LIMIT 50`, ws, scope.SourceID, scope.Service, scope.Method, scope.Route, scope.SubjectRef, scope.ClientIP, from, to, display.Service, display.Route)
		if e != nil {
			return e
		}
		items, e = pgx.CollectRows(rows, func(row pgx.CollectableRow) (OperationsInvestigationReport, error) {
			var r OperationsInvestigationReport
			var id int64
			var archiveDigest string
			var signature []byte
			if e := row.Scan(&id, &archiveDigest, &r, &signature); e != nil {
				return OperationsInvestigationReport{}, e
			}
			if signature != nil {
				canonical, e := json.Marshal(r)
				if e != nil || r.ID != id || r.SnapshotDigest != archiveDigest || !hmac.Equal(signature, key.mac("index", "operations-report", canonical)) {
					return OperationsInvestigationReport{}, ErrConflict
				}
				return r, nil
			}
			r, e := frozenOperationsReportResult(key, id, archiveDigest, r)
			if e != nil {
				return OperationsInvestigationReport{}, e
			}
			return operationsReportSummary(r), nil
		})
		return e
	})
	return items, storeError(e)
}
