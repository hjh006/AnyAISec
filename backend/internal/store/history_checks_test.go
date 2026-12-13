package store

import (
	"strings"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationml"
	"github.com/hjh006/scarlet-plume/backend/pkg/datasafety"
)

func TestHistoryControlReasonPreservesOnlyRetryPrefix(t *testing.T) {
	key := flowResultKey(strings.Repeat("x", 32))
	for _, finding := range []string{"pg_public_select", "runtime_" + strings.Repeat("e", 32), "runtime_" + key.ref("scenario-finding", "test")} {
		prefix := "场景检查#15/" + finding + "："
		first := historyControlReason(key, prefix+"private")
		if first != prefix+"scenario_finding" || historyControlReason(key, first) != first {
			t.Fatal("lost retry prefix or failed to remove comment")
		}
	}
	for _, v := range []string{"场景检查#1/private：scenario_finding", "场景检查#1/runtime_~" + strings.Repeat("a", 38) + "：private", "private", "场景检查#private/pg_public_select：private"} {
		if historyControlReason(key, v) != "manual_request" {
			t.Fatal("invalid scenario fields were retained")
		}
	}
}

func TestProjectHistoryChecks(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx, ws, user := t.Context(), f.ws.ID, f.user.ID
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	tx, err := f.pool.Begin(ctx)
	must(err)
	defer tx.Rollback(ctx)
	insert := func(query string, args ...any) int64 {
		t.Helper()
		var id int64
		must(tx.QueryRow(ctx, query+" RETURNING id", args...).Scan(&id))
		return id
	}
	exec := func(query string, args ...any) { t.Helper(); _, err := tx.Exec(ctx, query, args...); must(err) }
	const marker = "history-private-fixture"
	asset := insert("INSERT INTO plume.assets(workspace_id,name,system) VALUES($1,'fixture','fixture')", ws)
	check := insert(`INSERT INTO plume.checks(workspace_id,asset_id,requirement_code,owner_team,note,created_by) VALUES($1,$2,'G03',$3,$3,$4)`, ws, asset, marker, user)
	exec("INSERT INTO plume.check_events(check_id,actor_id,action,note) SELECT $1,$2,'created',$3 FROM generate_series(1,258)", check, user, marker)
	finding := insert(`INSERT INTO plume.runtime_findings(workspace_id,check_id,source_id,source,baseline_scan_id,service,method,route_key,route,rule,first_seen,last_positive_at)
		VALUES($1,$2,1,'fixture',1,'fixture','GET','/fixture','/fixture','unregistered_success',now(),now())`, ws, check)
	exec(`INSERT INTO plume.runtime_risk_triage(workspace_id,finding_id,revision,actor_id,severity,owner_team,reason)
		VALUES($1,$2,1,$3,'medium',$4,$4)`, ws, finding, user, marker)
	exec(`INSERT INTO plume.check_evidence(check_id,created_by,observed_at,kind,source_system,source_record,summary)
		VALUES($1,$2,now(),'observation',$3,$3,$3),
			($1,$2,now(),'observation',$4,'runtime-receipt:34',$3),
			($1,$2,now(),'retest','安全事件集成','operations-event:19',$3),
			($1,$2,now(),'retest','API 运行时自动复测','API 扫描 #27',$3||' 返回 HTTP 410。')`, check, user, marker, aiRuntimeEvidenceSource)
	exec(`INSERT INTO plume.check_evidence(check_id,created_by,observed_at,kind,source_system,source_record,summary,feishu_snapshot_digest,feishu_member_present)
		VALUES($1,$2,now(),'observation',$3,$3,$3,repeat('a',64),false)`, check, user, marker)
	source := insert(`INSERT INTO plume.operations_sources(workspace_id,actor_id,name,kind,owner_team,token_digest)
		VALUES($1,$2,'fixture','postgres_control','security',repeat('b',64))`, ws, user)
	action := insert(`INSERT INTO plume.control_actions(workspace_id,actor_id,kind,operations_source_id,spec,reason,expires_at,receipt_digest,revision,lease_id)
		VALUES($1,$2,'revoke_select',$3,'{"role":"PUBLIC"}','场景检查#33/pg_public_select：'||$4,now(),repeat('a',64),2,'bound')`, ws, user, source, marker)
	exec(`INSERT INTO plume.control_action_events(workspace_id,actor_id,action_id,action,note) VALUES
		($1,$2,$3,'proposed',$4),($1,$2,$3,'rollback_requested',$4),($1,$2,$3,'approved',$4),($1,$2,$3,'applied','select_revoked')`, ws, user, action, marker)
	event := DataSecurityEvent{OperationsSecurityEvent: OperationsSecurityEvent{ID: 23, SourceID: 11, SecurityEventInput: SecurityEventInput{DataContext: &datasafety.Context{Kind: "endpoint", Channel: "file_copy", Operation: "copy", Enforcement: "allowed", Capture: "complete", Categories: []string{"phone"}, SubjectRef: strings.Repeat("a", 64), DeviceRef: strings.Repeat("b", 64)}}}}
	snapshot := dataSecuritySnapshot(DataSecurityWindow{Items: []DataSecurityEvent{event}, Total: 1})
	digest := classificationml.Digest(snapshot)
	caseID := insert(`INSERT INTO plume.data_security_cases(workspace_id,actor_id,title,scope,snapshot,snapshot_digest)
		VALUES($1,$2,$3,'{}',$4,$5)`, ws, user, marker, snapshot, digest)
	exec(`INSERT INTO plume.data_security_case_notes(workspace_id,case_id,actor_id,kind,snapshot)
		VALUES ($1,$2,$3,'feedback',jsonb_build_object('decision','false_positive','note',$4::text)),
		($1,$2,$3,'ai_reference',jsonb_build_object('profileId',1,'profileRevision',1,'protocol','responses','caseDigest',$5::text,
		'result',jsonb_build_object('severity','high','summary',$4::text,'evidenceIds',jsonb_build_array(23),'recommendations',jsonb_build_array($4::text))))`, ws, caseID, user, marker, digest)

	other := insert("INSERT INTO plume.workspaces(name,slug) VALUES('other',$1)", f.ws.Slug+"-other")
	otherCase := insert("INSERT INTO plume.data_security_cases(workspace_id,actor_id,title,scope,snapshot,snapshot_digest) VALUES($1,$2,$3,'{}','{}',repeat('b',64))", other, user, marker)
	for _, want := range []int64{272, 0} {
		n, err := projectHistoryChecks(ctx, tx, ws)
		must(err)
		if n != want {
			t.Fatalf("history changes = %d, want %d", n, want)
		}
	}
	assert := func(query string, args ...any) {
		t.Helper()
		var ok bool
		must(tx.QueryRow(ctx, query, args...).Scan(&ok))
		if !ok {
			t.Fatal("historical projection lost results or retained text", query)
		}
	}
	assert(`SELECT c.note=$2 AND c.owner_team=t.owner_team AND c.owner_team LIKE 'team-%' AND t.reason=$3 AND c.status='draft'
		FROM plume.checks c JOIN plume.runtime_findings f ON f.check_id=c.id JOIN plume.runtime_risk_triage t ON t.finding_id=f.id WHERE c.id=$1`, check, manualCheckNote, runtimeRiskReason(marker))
	assert("SELECT count(*)=258 AND bool_and(note='created') FROM plume.check_events WHERE check_id=$1", check)
	assert(`SELECT count(*)=5 AND bool_and(strpos(to_jsonb(e)::text,$2)=0) AND bool_or(source_record='runtime-receipt:34')
		AND bool_or(source_record='operations-event:19') AND bool_or(summary='复测返回 HTTP 410。')
		AND bool_or(source_record=repeat('a',64) AND source_record=feishu_snapshot_digest) FROM plume.check_evidence e WHERE check_id=$1`, check, marker)
	assert(`SELECT reason='场景检查#33/pg_public_select：scenario_finding' AND revision=2 AND lease_id='bound'
		AND receipt_digest=repeat('a',64) AND spec->>'role'='PUBLIC' FROM plume.control_actions WHERE id=$1`, action)
	assert("SELECT count(*)=4 AND bool_and(note<>$2) AND bool_or(note='select_revoked') FROM plume.control_action_events WHERE action_id=$1", action, marker)
	assert("SELECT snapshot=$2::jsonb AND snapshot_digest=$3 AND title='数据安全调查' FROM plume.data_security_cases WHERE id=$1", caseID, snapshot, digest)
	assert(`SELECT count(*)=2 AND bool_and(strpos(snapshot::text,$2)=0) AND bool_or(snapshot->>'decision'='false_positive') IS TRUE
		AND bool_or(snapshot#>>'{result,severity}'='high' AND snapshot#>>'{result,evidenceIds,0}'='23' AND snapshot->>'caseDigest'=$3) IS TRUE
		FROM plume.data_security_case_notes WHERE case_id=$1`, caseID, marker, digest)
	assert("SELECT title=$2 FROM plume.data_security_cases WHERE id=$1", otherCase, marker)
}

func TestDiscoveryCheckKeepsOnlyExactBuiltInGuidance(t *testing.T) {
	for _, v := range []struct{ note, want string }{
		{catalogCheckNote, catalogCheckNote},
		{catalogCheckNote + "synthetic", manualCheckNote},
		{"synthetic" + catalogCheckNote, manualCheckNote},
		{"untrusted", manualCheckNote},
	} {
		r := Check{Note: v.note}.Result()
		if r.Note != v.want || r.Result().Note != v.want {
			t.Fatal("unexpected automatic guidance projection")
		}
	}
}
