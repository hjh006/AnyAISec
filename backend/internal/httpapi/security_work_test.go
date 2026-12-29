package httpapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestSecurityWorkHTTP(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	path := "/api/v1/workspaces/" + f.ws.Slug + "/ai-defense/work"
	var caseID int64
	if err := f.pool.QueryRow(t.Context(), `INSERT INTO plume.ai_defense_cases(workspace_id,lane,origin,source_id,operation,signal,priority,hits,first_seen,last_seen)VALUES($1,'ai','runtime',33,'tool','blocked',1,1,now(),now()) RETURNING id`, f.ws.ID).Scan(&caseID); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"?priority=0", "?priority=4", "?priority=1&priority=2", "?priority=p1", "?mine=1", "?state=other", "?kind=other", "?page=0", "?limit=101", "?caseId=-1", "?state=open&state=assigned", "?runId=1&other="} {
		identityHTTPRequest(t, f.handler, "GET", path+q, "", f.cookie, "", 400)
	}
	identityHTTPRequest(t, f.handler, "GET", path, "", nil, "", 401)
	body := fmt.Sprintf(`{"kind":"defense","id":%d}`, caseID)
	identityHTTPRequest(t, f.handler, "POST", path, body, f.viewerCookie, "", 403)
	identityHTTPRequest(t, f.handler, "POST", path, `{"kind":"defense","id":6,"note":"x"}`, f.cookie, "", 400)
	res := identityHTTPRequest(t, f.handler, "POST", path, body, f.cookie, "", 200)
	var w store.SecurityWork
	if err := json.Unmarshal(res.Body.Bytes(), &w); err != nil || w.ID == 0 || w.State != "open" {
		t.Fatal(w, err)
	}
	identityHTTPRequest(t, f.handler, "POST", path, body, f.cookie, "", 200)
	res = identityHTTPRequest(t, f.handler, "GET", path+fmt.Sprintf("?caseId=%d&kind=defense&state=active&priority=1", caseID), "", f.viewerCookie, "", 200)
	var page store.SecurityWorkPage
	if err := json.Unmarshal(res.Body.Bytes(), &page); err != nil || page.Total != 1 || len(page.Assignees) > 0 || res.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("read", err, page)
	}
	res = identityHTTPRequest(t, f.handler, "GET", path+"?priority=2", "", f.cookie, "", 200)
	var lower store.SecurityWorkPage
	if err := json.Unmarshal(res.Body.Bytes(), &lower); err != nil || lower.Total != 0 || len(lower.Items) != 0 || lower.Overdue != 0 {
		t.Fatal("priority filter returned an inconsistent page")
	}
	detail := fmt.Sprintf("%s/%d", path, w.ID)
	actions := detail + "/actions"
	identityHTTPRequest(t, f.handler, "GET", detail, "", f.viewerCookie, "", 200)
	identityHTTPRequest(t, f.handler, "POST", fmt.Sprintf("/api/v1/workspaces/%s/ai-defense/cases/%d/actions", f.ws.Slug, caseID), `{"action":"benign","revision":1}`, f.cookie, "", 409)
	const claim = `{"action":"claim","revision":1}`
	identityHTTPRequest(t, f.handler, "POST", actions, claim, f.viewerCookie, "", 403)
	identityHTTPRequest(t, f.handler, "POST", actions, claim, f.cookie, "", 204)
	identityHTTPRequest(t, f.handler, "POST", actions, claim, f.cookie, "", 409)
	for _, resolution := range []string{"no_effect", "corrected", "verified_effect", "other"} {
		request := fmt.Sprintf(`{"action":"submit","revision":2,"resolution":"%s","evidenceDigest":"%s"}`, resolution, strings.Repeat("b", 64))
		identityHTTPRequest(t, f.handler, "POST", actions, request, f.cookie, "", 400)
	}
	identityHTTPRequest(t, f.handler, "POST", actions, `{"action":"submit","revision":2,"resolution":"remediated","evidenceDigest":"`+strings.Repeat("c", 64)+`"}`, f.cookie, "", 204)
	const approve = `{"action":"approve","revision":3}`
	identityHTTPRequest(t, f.handler, "POST", actions, approve, f.cookie, "", 403)
	if _, err := f.pool.Exec(t.Context(), `UPDATE plume.memberships SET role='reviewer' WHERE workspace_id=$1 AND role='viewer'`, f.ws.ID); err != nil {
		t.Fatal(err)
	}
	identityHTTPRequest(t, f.handler, "POST", actions, approve, f.viewerCookie, "", 204)
	res = identityHTTPRequest(t, f.handler, "GET", detail, "", f.cookie, "", 200)
	var out store.WorkDetail
	if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil || out.Item.State != "closed" || out.Item.SubmittedBy == out.Item.ReviewedBy || len(out.Events) != 4 {
		t.Fatal(out, err)
	}
}
