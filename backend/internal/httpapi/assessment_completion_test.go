package httpapi

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestAssessmentBatchCompletion(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	ws, owner := f.ws.ID, f.owner.ID
	asset, e := f.repo.CreateAsset(ctx, ws, "fixture", "sample", "example")
	must(e)
	act, e := f.repo.CreateActivity(ctx, ws, owner, store.ActivityInput{AssetID: asset.ID, Name: "private-activity", Kind: "internal", Purpose: "synthetic"})
	must(e)
	templates, e := f.repo.ListAssessmentTemplates(ctx, ws, owner)
	must(e)
	in := store.AssessmentInput{ActivityID: act.ID, DueAt: time.Now().Add(2 * time.Hour)}
	for _, v := range templates {
		if v.Kind == "pia" {
			in.TemplateRevisionID = v.ID
		}
	}
	d, e := f.repo.CreateAssessment(ctx, ws, owner, in)
	must(e)
	path := fmt.Sprintf("/api/v1/workspaces/%s/assessments/%d/completion", f.ws.Slug, d.ID)
	call := func(method, body string, want int) store.AssessmentCompletionPlan {
		t.Helper()
		r := identityHTTPRequest(t, f.handler, method, path, body, f.cookie, "", want)
		if strings.Contains(r.Body.String(), "private-") {
			t.Fatal("raw field in plan")
		}
		var p store.AssessmentCompletionPlan
		if want == 200 {
			must(json.Unmarshal(r.Body.Bytes(), &p))
		}
		return p
	}
	identityHTTPRequest(t, f.handler, "GET", path, "", f.viewerCookie, "", 403)
	call("POST", `{"revision":1,"note":"private-notes"}`, 400)
	call("POST", `{"revision":1,"apply":true,"applicable":false}`, 422)
	c, e := f.repo.CreateCheck(ctx, ws, owner, store.CheckInput{AssetID: asset.ID, ActivityID: &act.ID, RequirementCode: "P04", OwnerTeam: "Gov", Note: "Synthetic scope"})
	must(e)
	insert := func(at time.Time) int64 {
		var id int64
		must(f.pool.QueryRow(ctx, `INSERT INTO plume.check_evidence(check_id,kind,source_system,source_record,summary,observed_at,created_by)VALUES($1,'observation','private-source','fixture','private-label',$2,$3) RETURNING id`, c.ID, at, owner).Scan(&id))
		return id
	}
	old := insert(time.Now().Add(-time.Hour))
	id := insert(time.Now().UTC())
	yes := true
	request := store.AssessmentCompletion{Revision: d.Revision, Applicable: &yes, Evidence: []store.AssessmentEvidenceGroup{{Questions: []int{3, 5}, EvidenceIDs: []int64{id}}}}
	send := func(want int) store.AssessmentCompletionPlan {
		t.Helper()
		return call("POST", gatewayHTTPJSON(t, request), want)
	}
	send(422)
	_, e = f.pool.Exec(ctx, `UPDATE plume.checks SET status='verified' WHERE id=$1`, c.ID)
	must(e)
	before := call("GET", "", 200)
	for _, m := range before.Missing {
		if slices.Contains(m.EvidenceIDs, old) {
			t.Fatal("pre-change evidence suggested")
		}
	}
	request.Evidence[0].EvidenceIDs[0] = old
	send(422)
	request.Evidence[0].EvidenceIDs[0] = id
	request.Evidence[0].Questions = []int{3, 3}
	send(400)
	request.Evidence[0].Questions = []int{2}
	send(400)
	request.Evidence[0].Questions = []int{3, 5}
	preview := send(200)
	if preview.Applied || len(preview.Missing) != len(before.Missing)-3 || !slices.Equal(preview.Updated, []int{1, 3, 5}) {
		t.Fatal("incorrect preview", preview)
	}
	if current := call("GET", "", 200); current.Revision != before.Revision || len(current.Missing) != len(before.Missing) {
		t.Fatal("preview wrote answers")
	}
	request.Apply = true
	written := send(200)
	if !written.Applied || written.Revision != d.Revision+1 {
		t.Fatal("completion was not applied once")
	}
	send(409)
	d2, e := f.repo.Assessment(ctx, ws, owner, d.ID)
	must(e)
	if d2.Status != "draft" || len(d2.Checks) != 1 || len(d2.Answers) != len(d.Answers)+3 || d2.Answers[0].Value != d.Answers[0].Value || d2.ReviewerID != 0 || d2.Events[0].Action != "answers_saved" {
		t.Fatal("draft integrity lost")
	}
}
