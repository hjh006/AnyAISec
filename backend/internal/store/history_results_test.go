package store

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestHistoryResultTransaction(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx, ws, user := t.Context(), f.ws.ID, f.user.ID
	const private = "HISTORY-CANARY-NOT-FOR-STORAGE"
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	exec := func(query string, args ...any) { t.Helper(); _, err := f.pool.Exec(ctx, query, args...); must(err) }
	asset, err := f.repo.CreateAsset(ctx, ws, "fixture", "QA", "QA")
	must(err)
	activity, err := f.repo.CreateActivity(ctx, ws, user, ActivityInput{AssetID: asset.ID, Name: "fixture", Purpose: "fixture", Kind: "ai"})
	must(err)
	templates, err := f.repo.ListAssessmentTemplates(ctx, ws, user)
	must(err)
	var template int64
	for _, v := range templates {
		if v.Kind == "ai" {
			template = v.ID
		}
	}
	a, err := f.repo.CreateAssessment(ctx, ws, user, AssessmentInput{ActivityID: activity.ID, TemplateRevisionID: template, DueAt: time.Now().Add(time.Hour), RefreshMinutes: 5})
	must(err)
	activity.Name, activity.Purpose = private, private
	exec("UPDATE plume.activities SET name=$1,purpose=$1 WHERE id=$2", private, activity.ID)
	exec("INSERT INTO plume.activity_changes(workspace_id,activity_id,revision,actor_id,before_snapshot,after_snapshot) VALUES($1,$2,1,$3,$4,$4)", ws, activity.ID, user, activity)
	a.Activity = activity
	a.Title = private
	a.Basis = private
	a.Status = "submitted"
	a.ReviewNote = private
	a.Facts = []AssessmentFact{{Key: "activity_purpose", State: "known", Source: "activity", Value: private}}
	exec(`UPDATE plume.assessments SET status='submitted',activity_snapshot=$2,activity_digest=$3,title=$4,review_note=$4,frozen_report=$5,facts=$6 WHERE id=$1`, a.ID, activity, assessmentDigest(activity.ActivityInput), private, a, a.Facts)
	exec(`INSERT INTO plume.assessment_events(assessment_id,actor_id,action,note,snapshot)VALUES($1,$2,'submit',$3,$4)`, a.ID, user, private, a)
	graph := DataFlowGraph{Scope: DataFlowFilter{Service: private}, Nodes: []DataFlowNode{{ID: "table:1", Kind: "table", Label: private}}}
	var flow int64
	must(f.pool.QueryRow(ctx, "INSERT INTO plume.data_flow_snapshots(workspace_id,actor_id,origin,scope,digest,payload)VALUES($1,$2,$3,$4,$5,$6) RETURNING id", ws, user, private, graph.Scope, flowDigest(graph), graph).Scan(&flow))
	must(pgx.BeginFunc(ctx, f.pool, func(tx pgx.Tx) error {
		return identityAudit(ctx, tx, ws, user, "identity.settings", "config", map[string]int{"summaryVersion": 1})
	}))
	var run int64
	must(f.pool.QueryRow(ctx, `WITH j AS(INSERT INTO plume.automation_jobs(workspace_id,actor_id,provider,source,token_digest)
 VALUES($1,$2,'postgresql','fixture',$3) RETURNING id)
 INSERT INTO plume.automation_runs(job_id,run_id,payload_digest,status,observed_at) SELECT id,'history-test',$3,'success',clock_timestamp() FROM j RETURNING id`, ws, user, assessmentDigest(f.ws.Slug)).Scan(&run))
	t.Cleanup(func() {
		_, _ = f.pool.Exec(context.Background(), "UPDATE plume.automation_report_archives SET legal_hold=false,retention_state='rotation_allowed' WHERE automation_run_id=$1", run)
		_, _ = f.pool.Exec(context.Background(), "DELETE FROM plume.automation_report_archives WHERE automation_run_id=$1", run)
	})
	report := ComplianceReport{Workspace: ReportWorkspace{Name: private}, GeneratedAt: time.Now().UTC(), Scope: ReportScope{Activity: &activity}}
	var original string
	must(f.pool.QueryRow(ctx, `INSERT INTO plume.automation_report_archives(automation_run_id,generated_at,status,summary,report)
 VALUES($1,now(),'ready',jsonb_build_object('counts',$2::jsonb->'counts','identification',null),$2) RETURNING content_digest`, run, report).Scan(&original))
	verify := func(clean bool) {
		t.Helper()
		var raw string
		must(f.pool.QueryRow(ctx, `SELECT concat(to_jsonb(a),to_jsonb(h),to_jsonb(s),to_jsonb(e),to_jsonb(f),to_jsonb(r))
    FROM plume.activities a JOIN plume.activity_changes h ON h.activity_id=a.id
    JOIN plume.assessments s ON s.activity_id=a.id JOIN plume.assessment_events e ON e.assessment_id=s.id AND e.action='submit'
    JOIN plume.data_flow_snapshots f ON f.id=$2 JOIN plume.automation_report_archives r ON r.automation_run_id=$3 WHERE a.id=$1`, activity.ID, flow, run).Scan(&raw))
		if strings.Contains(raw, private) == clean {
			t.Fatal("unexpected private text persistence state")
		}
	}
	result, err := f.repo.ProjectHistory(ctx, f.ws.Slug, false)
	must(err)
	if result.Applied || result.GatewayEvents != 1 || result.Changed["reports"] != 1 {
		t.Fatal(result)
	}
	verify(false)
	exec("UPDATE plume.ai_gateway_audit_heads SET sequence=2 WHERE workspace_id=$1", ws)
	if _, err = f.repo.ProjectHistory(ctx, f.ws.Slug, true); err == nil {
		t.Fatal("invalid chain accepted")
	}
	exec("UPDATE plume.ai_gateway_audit_heads SET sequence=1 WHERE workspace_id=$1", ws)
	exec("UPDATE plume.data_flow_snapshots SET digest=$2 WHERE id=$1", flow, strings.Repeat("0", 64))
	if _, err = f.repo.ProjectHistory(ctx, f.ws.Slug, true); err == nil {
		t.Fatal("invalid snapshot accepted")
	}
	var saved string
	must(f.pool.QueryRow(ctx, "SELECT name FROM plume.activities WHERE id=$1", activity.ID).Scan(&saved))
	if saved != private {
		t.Fatal("failed transaction partially committed")
	}
	exec("UPDATE plume.data_flow_snapshots SET digest=$2 WHERE id=$1", flow, flowDigest(graph))
	exec("UPDATE plume.automation_report_archives SET legal_hold=true WHERE automation_run_id=$1", run)
	held, err := f.repo.ProjectHistory(ctx, f.ws.Slug, false)
	must(err)
	if held.Held != 1 || held.Changed["reports"] != 0 {
		t.Fatal("held report modified")
	}
	exec("UPDATE plume.automation_report_archives SET legal_hold=false WHERE automation_run_id=$1", run)
	result, err = f.repo.ProjectHistory(ctx, f.ws.Slug, true)
	must(err)
	if !result.Applied || result.GatewayEvents != 1 {
		t.Fatal(result)
	}
	verify(true)
	current, err := f.repo.Assessment(ctx, ws, user, a.ID)
	must(err)
	if current.Stale || current.Status != "submitted" || current.Revision != a.Revision {
		t.Fatal("changed assessment status or revision")
	}
	if _, err = f.pool.Exec(ctx, "UPDATE plume.automation_report_archives SET report='{}' WHERE automation_run_id=$1", run); err == nil {
		t.Fatal("archive lost immutability")
	}
	var next string
	must(f.pool.QueryRow(ctx, `SELECT result_digest FROM plume.history_result_receipts WHERE kind='report' AND workspace_id=$1 AND record_id=$2 AND source_digest=$3`, ws, run, original).Scan(&next))
	b, info, err := f.repo.ReportArchiveVerifiedBytes(ctx, ws, user, run)
	must(err)
	if !json.Valid(b) || info.ContentDigest != next || original == next {
		t.Fatal("report digest bridge is invalid")
	}
	if _, err = f.pool.Exec(ctx, "DELETE FROM plume.history_result_receipts WHERE workspace_id=$1", ws); err == nil {
		t.Fatal("receipt deleted")
	}
	result, err = f.repo.ProjectHistory(ctx, f.ws.Slug, true)
	must(err)
	for step, count := range result.Changed {
		if count != 0 {
			t.Fatal("not idempotent", step, count)
		}
	}
}

func TestHistoricalAssessmentPreservesSchedulePresence(t *testing.T) {
	var a assessmentRecord
	a.ID = 5
	a.Kind = "ai"
	a.TemplateRevisionID = 4
	a.ActivityID = 8
	tpl := AssessmentTemplate{ID: 4}
	for _, properties := range []string{`{"status":"approved"}`, `{"status":"approved","refreshMode":"interval","nextRefreshAt":"2026-12-14T14:28:00Z"}`} {
		raw, err := historicalAssessmentSnapshot(json.RawMessage(properties), a, tpl)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err = json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"refreshMode", "nextRefreshAt"} {
			if _, ok := fields[name]; ok != strings.Contains(properties, name) {
				t.Fatal("changed legacy schedule shape", name)
			}
		}
		again, err := historicalAssessmentSnapshot(raw, a, tpl)
		if err != nil || string(again) != string(raw) {
			t.Fatal("unstable snapshot", err)
		}
	}
}

func TestHistoryMaintenanceLeavesWorkspaceAvailable(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx, ws := t.Context(), f.ws.ID
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	// Simulate a concurrent insert referencing the workspace.
	if _, err = tx.Exec(ctx, "SELECT id FROM plume.workspaces WHERE id=$1 FOR KEY SHARE", ws); err != nil {
		t.Fatal(err)
	}
	for _, apply := range []bool{false, true} {
		if _, err = f.repo.ProjectHistory(ctx, f.ws.Slug, apply); err != nil {
			t.Fatal("workspace lock interfered with ingestion", err)
		}
	}
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('plume:project-history',$1))", ws); err != nil {
		t.Fatal(err)
	}
	if _, err = f.repo.ProjectHistory(ctx, f.ws.Slug, true); err == nil {
		t.Fatal("concurrent projection allowed")
	}
}
