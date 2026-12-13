package store

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestControlResultsHideHistoricalNotesAndResolveRegisteredSQLRole(t *testing.T) {
	f := newOperationsFixture(t)
	ctx, repo, ws := f.ctx, f.repo, f.workspace
	job, config, asset, _ := operationsPostgresFixture(t, f)
	token := operationsTestDigest(f.slug + "-executor")
	src, err := repo.CreateOperationsSource(ctx, ws.ID, f.owner.ID, OperationsSourceInput{Name: "fixture executor", Kind: "postgres_control", OwnerTeam: "QA", JobID: job.ID}, token)
	f.must(t, err)
	const grantee = "fixture-private-db-role"
	const note = "private-operator-reason-marker"
	grant := map[string]any{"privilege": "SELECT", "public": false, "grantable": false, "grantee": grantee}
	_, err = f.pool.Exec(ctx, `UPDATE plume.postgres_asset_inspections SET inspection=jsonb_set(inspection,'{grants}',(inspection->'grants')||jsonb_build_array($2::jsonb)) WHERE asset_id=$1`, asset.ID, grant)
	f.must(t, err)
	input := ControlActionInput{Kind: "revoke_select", OperationsSourceID: src.ID, AssetID: asset.ID, Role: grantee, Reason: note, DurationMinutes: 5}
	action, err := repo.CreateControlAction(ctx, ws.ID, f.owner.ID, input)
	f.must(t, err)
	assertPublic := func(a ControlAction) {
		t.Helper()
		blob, err := json.Marshal(a)
		f.must(t, err)
		for _, v := range []string{grantee, note, config.Host, config.Database, "actual_contacts", f.owner.Username, f.reviewer.Username} {
			if strings.Contains(string(blob), v) {
				t.Fatal("private value in human control response")
			}
		}
		if a.Spec.Role != action.Spec.Role || a.Spec.Table != action.Spec.Table || a.Actor != fmt.Sprintf("成员 #%d", f.owner.ID) {
			t.Fatal("control identity was lost")
		}
	}
	assertPublic(action)
	if !strings.HasPrefix(action.Spec.Role, "~") || !strings.HasPrefix(action.Spec.Table, "~") {
		t.Fatal("SQL target was not signed")
	}
	input.Role = action.Spec.Role
	retried, err := repo.CreateControlAction(ctx, ws.ID, f.owner.ID, input)
	f.must(t, err)
	assertPublic(retried)
	input.Role = "~unregistered"
	_, err = repo.CreateControlAction(ctx, ws.ID, f.owner.ID, input)
	f.want(t, err, ErrEvidenceRequired)
	approved, err := repo.ApproveControlAction(ctx, ws.ID, f.reviewer.ID, action.ID, action.Revision)
	f.must(t, err)
	assertPublic(approved)
	_, err = repo.ApproveControlAction(ctx, ws.ID, f.reviewer.ID, retried.ID, retried.Revision)
	f.want(t, err, ErrConflict)
	cmd, err := repo.ClaimPostgresControl(ctx, token, "fixture-secret-lease")
	f.must(t, err)
	if cmd == nil || cmd.ID != action.ID || cmd.Spec.Role != grantee || cmd.Spec.Table != "actual_contacts" || cmd.Spec.Host != config.Host {
		t.Fatal("executor did not receive the verified exact target")
	}
	rolled, err := repo.RollbackControlAction(ctx, ws.ID, f.owner.ID, approved.ID, approved.Revision, note)
	f.must(t, err)
	assertPublic(rolled)
	var leaked bool
	f.must(t, f.pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM plume.control_actions WHERE workspace_id=$1 AND strpos(reason,$2)>0) OR EXISTS(SELECT FROM plume.control_action_events WHERE workspace_id=$1 AND strpos(note,$2)>0)`, ws.ID, note).Scan(&leaked))
	if leaked {
		t.Fatal("free-form human notes were retained")
	}

	// Preserve a simulated legacy row while every browser path returns safe results.
	_, err = f.pool.Exec(ctx, `UPDATE plume.control_actions SET reason=$2,result=jsonb_build_object('phase',$2::text,'code',$2::text,'success',true) WHERE id=$1`, action.ID, note)
	f.must(t, err)
	_, err = f.pool.Exec(ctx, `UPDATE plume.control_action_events SET note=$2 WHERE action_id=$1`, action.ID, note)
	f.must(t, err)
	detail, err := repo.ControlAction(ctx, ws.ID, f.viewer.ID, action.ID)
	f.must(t, err)
	assertPublic(detail)
	if detail.Result == nil || detail.Result.Success || detail.Result.Code != "unknown" || len(detail.Events) != 3 {
		t.Fatal("historical receipt was interpreted as success or chronology lost")
	}
	page, err := repo.OperationsControlActionsPage(ctx, ws.ID, f.viewer.ID, OperationsControlPageQuery{OperationsPageQuery: OperationsPageQuery{Limit: 1}, Status: "rollback_requested"})
	f.must(t, err)
	if len(page.Items) != 1 || page.Items[0].ID != action.ID || page.Items[0].Result.Code != "unknown" {
		t.Fatal("historical result missing from filtered page")
	}
	assertPublic(page.Items[0])
	f.must(t, f.pool.QueryRow(ctx, `SELECT reason=$2 FROM plume.control_actions WHERE id=$1`, action.ID, note).Scan(&leaked))
	if !leaked {
		t.Fatal("historical read rewrote a stored record")
	}
}
