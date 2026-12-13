package httpapi

import (
	"strings"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestAISetupOwnerPreviewAndStrictInputs(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	base := "/api/v1/workspaces/" + f.ws.Slug + "/ai-security/automation/"
	c := aisecurity.DefaultConfig()
	c.Applications = []aisecurity.Application{{ID: "private-app", Enabled: true, PrincipalIDs: []string{"private-actor"}, ModelIDs: []string{"private-model"}}}
	c.Principals = []aisecurity.Principal{{ID: "private-actor", Enabled: true, ApplicationIDs: []string{"private-app"}}}
	c.Models = []aisecurity.Model{{ID: "private-model", EndpointRef: "private-route", Enabled: true, Region: "CN", Provider: "private-provider", ResponseFormat: "openai_chat", AllowedApplicationIDs: []string{"private-app"}}}
	_, e := f.pool.Exec(t.Context(), `INSERT INTO plume.ai_security_configurations(workspace_id,revision,configuration,updated_by,published_revision,published_configuration,published_digest,published_by,published_at) VALUES($1,2,$2,$3,2,$2,$4,$3,now())`, f.ws.ID, c, f.owner.ID, aisecurity.ConfigDigest(c))
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", "setup", "", 200}, {"GET", "setup?other=1", "", 400},
		{"POST", "prepare", `{"revision":2}`, 200},
		{"POST", "prepare", `{"revision":2,"apply":false,"apply":true}`, 400},
		{"POST", "prepare", `{"revision":2,"terms":[{"contract":"private-text"}]}`, 400},
		{"POST", "prepare", `{"revision":2,"leases":[{"principals":[1],"expiresAt":"2000-01-01T00:00:00Z"}]}`, 400},
		{"POST", "prepare", `{"revision":1,"apply":true}`, 409},
		{"POST", "gateway", `{"publishedRevision":2}`, 200},
		{"POST", "gateway", `{"publishedRevision":2,"apply":true}`, 422},
		{"POST", "gateway", `{"publishedRevision":2,"secret":"private-key"}`, 400},
		{"POST", "gateway", `{"publishedRevision":1,"apply":true}`, 409},
	} {
		r := identityHTTPRequest(t, f.handler, tc.method, base+tc.path, tc.body, f.cookie, "", tc.status)
		if strings.Contains(r.Body.String(), "private-") {
			t.Fatal("source details returned")
		}
	}
	for _, path := range []string{"setup", "prepare", "gateway"} {
		method := "POST"
		if path == "setup" {
			method = "GET"
		}
		identityHTTPRequest(t, f.handler, method, base+path, "", f.viewerCookie, "", 403)
	}
	var unchanged bool
	if e = f.pool.QueryRow(t.Context(), `SELECT revision=2 AND NOT EXISTS(SELECT FROM plume.ai_gateway_settings WHERE workspace_id=$1) FROM plume.ai_security_configurations WHERE workspace_id=$1`, f.ws.ID).Scan(&unchanged); e != nil || !unchanged {
		t.Fatal("preview mutated live settings", e)
	}
}
