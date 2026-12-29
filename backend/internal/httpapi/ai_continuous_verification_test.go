package httpapi

import (
	"encoding/json"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestContinuousVerificationAndBehaviorHTTP(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	base := "/api/v1/workspaces/" + f.ws.Slug + "/ai-security"
	verify := base + "/continuous-verification"
	behavior := base + "/agent-behavior"
	for _, path := range []string{verify, behavior} {
		identityHTTPRequest(t, f.handler, "GET", path, "", nil, "", 401)
		w := identityHTTPRequest(t, f.handler, "GET", path, "", f.viewerCookie, "", 200)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable workspace data")
		}
	}
	for _, query := range []string{"?hours=1", "?hours=", "?hours=24&hours=168", "?hours=024", "?workspace=other"} {
		identityHTTPRequest(t, f.handler, "GET", behavior+query, "", f.cookie, "", 400)
	}
	w := identityHTTPRequest(t, f.handler, "GET", behavior+"?hours=168", "", f.viewerCookie, "", 200)
	var report store.AgentBehaviorReport
	if e := json.Unmarshal(w.Body.Bytes(), &report); e != nil || report.Hours != 168 || report.Findings == nil || report.FindingCount != 0 {
		t.Fatal("empty behavior", report, e)
	}
	const plan = `{"enabled":true,"intervalHours":1,"expectedRevision":0}`
	identityHTTPRequest(t, f.handler, "POST", verify+"/run", "{}", f.viewerCookie, "", 403)
	identityHTTPRequest(t, f.handler, "PUT", verify, plan, f.viewerCookie, "", 403)
	for _, body := range []string{"null", `{"prompt":"forbidden"}`, "{}{}"} {
		identityHTTPRequest(t, f.handler, "POST", verify+"/run", body, f.cookie, "", 400)
	}
	for _, body := range []string{
		`{"enabled":true,"intervalHours":1}`,
		`{"enabled":true,"intervalHours":2,"expectedRevision":0}`,
		`{"enabled":null,"intervalHours":1,"expectedRevision":0}`,
		`{"enabled":true,"Enabled":false,"intervalHours":1,"expectedRevision":0}`,
		`{"enabled":true,"intervalHours":1,"expectedRevision":0,"other":0}`,
	} {
		identityHTTPRequest(t, f.handler, "PUT", verify, body, f.cookie, "", 400)
	}
	identityHTTPRequest(t, f.handler, "PUT", verify, plan, f.cookie, "", 200)
	identityHTTPRequest(t, f.handler, "PUT", verify, plan, f.cookie, "", 409)
	if _, e := f.pool.Exec(t.Context(), `UPDATE plume.memberships SET role='operator' WHERE workspace_id=$1 AND role='viewer'`, f.ws.ID); e != nil {
		t.Fatal(e)
	}
	identityHTTPRequest(t, f.handler, "PUT", verify, plan, f.viewerCookie, "", 403)
	w = identityHTTPRequest(t, f.handler, "POST", verify+"/run", "{}", f.viewerCookie, "", 200)
	var out store.ContinuousVerificationState
	if e := json.Unmarshal(w.Body.Bytes(), &out); e != nil || !out.Enabled || len(out.Runs) != 1 || out.Runs[0].Status != "unconfigured" || out.Runs[0].Evidence.Items == nil {
		t.Fatal("manual", out, e)
	}
	other := newIdentityHTTPFixture(t)
	identityHTTPRequest(t, f.handler, "GET", behavior, "", other.cookie, "", 404)
	identityHTTPRequest(t, f.handler, "POST", verify+"/run", "{}", other.cookie, "", 404)
}
