package httpapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestCMDBCustomerAutomationHTTP(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	base := "/api/v1/workspaces/" + f.ws.Slug
	key := make([]byte, 32)
	reg, e := store.CMDBRegistration("site", key)
	if e != nil {
		t.Fatal(e)
	}
	j, _ := json.Marshal(reg)
	identityHTTPRequest(t, f.handler, "POST", base+"/automation/jobs", string(j), f.viewerCookie, "", 403)
	response := identityHTTPRequest(t, f.handler, "POST", base+"/automation/jobs", string(j), f.cookie, "", 201)
	var created struct {
		Job   store.AutomationJob `json:"job"`
		Token string              `json:"token"`
	}
	if json.Unmarshal(response.Body.Bytes(), &created) != nil || created.Token == "" || created.Job.Source != reg.Source {
		t.Fatal("registration")
	}
	preflight := automationRunPath + "/preflight"
	bodyCheck := fmt.Sprintf(`{"bindingDigest":"%s"}`, store.InventoryBindingDigest("cmdb", reg.Source))
	w := identityHTTPRequest(t, f.handler, "POST", preflight, bodyCheck, nil, created.Token, 204)
	if w.Body.Len() > 0 || w.Header().Get("X-Scarlet-Inventory") != "authorized-v1" {
		t.Fatal("preflight protocol")
	}
	identityHTTPRequest(t, f.handler, "POST", preflight, `{"bindingDigest":"private-canary"}`, nil, created.Token, 400)
	identityHTTPRequest(t, f.handler, "POST", preflight, `{"bindingDigest":"`+strings.Repeat("b", 64)+`"}`, nil, created.Token, 401)
	identityHTTPRequest(t, f.handler, "POST", preflight, bodyCheck, f.cookie, created.Token, 403)
	const marker = "private-canary"
	raw := `{"version":1,"source":"site","records":[{"sourceRef":"private-canary","name":"private-canary","kind":"application"}]}`
	p, _, err := store.ProjectCMDBDocument([]byte(raw), "site", key, false, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	pb, _ := json.Marshal(p)
	identityHTTPRequest(t, f.handler, "POST", base+"/catalog/cmdb", raw, f.cookie, "", 400)
	identityHTTPRequest(t, f.handler, "POST", base+"/catalog/cmdb", strings.Replace(string(pb), `"version"`, `"VERSION":2,"version"`, 1), f.cookie, "", 400)
	path := "/api/v1/automation/runs"
	body := fmt.Sprintf(`{"provider":"cmdb","observedAt":"%s","runId":"0123456789abcdef0123456789abcdef","cmdb":%s}`, time.Now().UTC().Format(time.RFC3339), pb)
	send := func(s string, status int) string {
		t.Helper()
		out := identityHTTPRequest(t, f.handler, "POST", path, s, nil, created.Token, status).Body.String()
		if strings.Contains(out, marker) || strings.Contains(out, created.Token) {
			t.Fatal("raw material in response")
		}
		return out
	}
	identityHTTPRequest(t, f.handler, "POST", path, body, f.cookie, created.Token, 403)
	for _, bad := range []string{
		strings.Replace(body, string(pb), raw, 1),
		strings.Replace(body, `"sourceRef"`, `"SourceRef":"private-canary","sourceRef"`, 1),
		strings.Replace(body, `"kind"`, `"assetId":1,"kind"`, 1),
		strings.Replace(body, `"kind"`, `"extra":"private-canary","kind"`, 1),
		strings.Replace(body, `"provider"`, `"errorCode":"collection_failed","provider"`, 1),
		strings.Replace(body, `"provider"`, `"assets":{},"provider"`, 1),
		strings.Replace(body, `"provider":"cmdb"`, `"provider":"postgresql"`, 1),
	} {
		send(bad, 400)
	}
	if !strings.Contains(send(body, 200), `"createdCount":1`) || !strings.Contains(send(body, 200), `"replayed":true`) {
		t.Fatal("missing job receipt")
	}
	jobPath := fmt.Sprintf("%s/automation/jobs/%d", base, created.Job.ID)
	runs := identityHTTPRequest(t, f.handler, "GET", jobPath+"/runs", "", f.viewerCookie, "", 200).Body.String()
	if strings.Count(runs, `"runId"`) != 1 || strings.Contains(runs, marker) || strings.Contains(runs, created.Token) {
		t.Fatal("unexpected run history")
	}
	identityHTTPRequest(t, f.handler, "DELETE", jobPath, "", f.cookie, "", 204)
	send(body, 401)
	identityHTTPRequest(t, f.handler, "POST", preflight, bodyCheck, nil, created.Token, 401)
}
