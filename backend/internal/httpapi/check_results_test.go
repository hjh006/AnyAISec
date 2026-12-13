package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestCheckResultsKeepPrivateFieldsOutsideResults(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	ctx := t.Context()
	const marker = "private-check-canary"
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	asset, e := f.repo.CreateAsset(ctx, f.ws.ID, marker, marker, marker)
	must(e)
	activity, e := f.repo.CreateActivity(ctx, f.ws.ID, f.owner.ID, store.ActivityInput{AssetID: asset.ID, Name: marker, Kind: "sharing", Purpose: marker, Recipient: marker})
	must(e)
	base := "/api/v1/workspaces/" + f.ws.Slug + "/checks"
	fetch := func(method, path, body string, cookie *http.Cookie, code int) string {
		t.Helper()
		out := identityHTTPRequest(t, f.handler, method, path, body, cookie, "", code).Body.String()
		if strings.Contains(out, marker) {
			t.Fatalf("private fixture in %s %s", method, path)
		}
		return out
	}
	var check store.Check
	body := gatewayHTTPJSON(t, store.CheckInput{AssetID: asset.ID, ActivityID: &activity.ID, RequirementCode: "G03", OwnerTeam: marker, Note: marker})
	must(json.Unmarshal([]byte(fetch("POST", base, body, f.cookie, 201)), &check))
	if check.ID < 1 || check.AssetID != asset.ID || check.Activity == nil || check.Activity.ID != activity.ID || check.Requirement.Title == "" {
		t.Fatal("missing check association or requirement")
	}
	var private bool
	must(f.pool.QueryRow(ctx, `SELECT strpos(note||owner_team,$2)>0 FROM plume.checks WHERE id=$1`, check.ID, marker).Scan(&private))
	if private {
		t.Fatal("manual check persisted input text")
	}
	path := fmt.Sprintf("%s/%d", base, check.ID)
	const ticket = "99f567aa-4d28-4f6e-9dc9-bda6ab643774"
	fetch("POST", path+"/evidence/results", gatewayHTTPJSON(t, map[string]any{"kind": "observation", "observedAt": time.Now().UTC(), "ticketRef": ticket}), f.cookie, 204)
	_, e = f.pool.Exec(ctx, `UPDATE plume.checks SET owner_team=$2,note=$2 WHERE id=$1`, check.ID, marker)
	must(e)
	_, e = f.pool.Exec(ctx, `UPDATE plume.check_events SET note=$2 WHERE check_id=$1`, check.ID, marker)
	must(e)
	var ev, job, run int64
	must(f.pool.QueryRow(ctx, `INSERT INTO plume.check_evidence(check_id,kind,source_system,source_record,summary,observed_at,created_by) VALUES($1,'observation',$2,$2,$2,now(),$3) RETURNING id`, check.ID, marker, f.owner.ID).Scan(&ev))
	must(f.pool.QueryRow(ctx, `INSERT INTO plume.automation_jobs(workspace_id,actor_id,provider,source,token_digest) VALUES($1,$2,'postgresql',$3,$4) RETURNING id`, f.ws.ID, f.owner.ID, marker, sessionHash(f.ws.Slug)).Scan(&job))
	must(f.pool.QueryRow(ctx, `INSERT INTO plume.automation_runs(job_id,run_id,payload_digest,status,observed_at) VALUES($1,$2,$3,'success',now()) RETURNING id`, job, marker, sessionHash(marker)).Scan(&run))
	pg := store.PostgresObservation{Assessment: "review_required", Scope: marker, Schema: marker, Database: marker, Table: marker, ColumnCount: 7, GrantCount: 2, SelectGrants: []store.PostgresSelectGrant{{Grantee: marker, Column: marker}}, AssessmentReasons: []string{"public_select", marker}}
	_, e = f.pool.Exec(ctx, `INSERT INTO plume.postgres_check_evidence(evidence_id,automation_run_id,cycle_id,fact_digest,observation) VALUES($1,$2,0,$3,$4)`, ev, run, sessionHash(marker), pg)
	must(e)
	for _, view := range []string{base, base + fmt.Sprintf("?assetId=%d", asset.ID), base + fmt.Sprintf("?activityId=%d", activity.ID), path, path + "/export"} {
		out := fetch("GET", view, "", f.viewerCookie, 200)
		if view == path || view == path+"/export" {
			var detail struct {
				Evidence       []store.Evidence
				Events         []store.CheckEvent
				CanAddEvidence bool
			}
			must(json.Unmarshal([]byte(out), &detail))
			if len(detail.Evidence) != 2 || detail.Evidence[0].ID != ev || detail.Evidence[0].Postgres.ColumnCount != 7 || detail.Evidence[0].AutomationRunID != fmt.Sprintf("run:%d", run) || detail.Evidence[1].SourceRecord != ticket || len(detail.Events) == 0 || detail.CanAddEvidence {
				t.Fatal("result lost evidence, counts, run, ticket, history, or viewer permission boundary")
			}
		}
	}
	must(f.pool.QueryRow(ctx, `SELECT e.summary=$2 AND p.observation->>'schema'=$2 FROM plume.check_evidence e JOIN plume.postgres_check_evidence p ON p.evidence_id=e.id WHERE e.id=$1`, ev, marker).Scan(&private))
	if !private {
		t.Fatal("historical evidence was rewritten by a read")
	}
}
