package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/receipt"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestAIIntakeBatchOnlyFillsPublishedGaps(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	c := aisecurity.DefaultConfig()
	c.Applications = []aisecurity.Application{{ID: "hidden-disabled"}, {ID: "private-app", Enabled: true}, {ID: "private-b", Enabled: true}}
	_, e := f.pool.Exec(ctx, `INSERT INTO plume.ai_security_configurations(workspace_id,revision,configuration,updated_by,published_revision,published_configuration,published_digest,published_by,published_at) VALUES ($1,3,$2,$3,2,$4,$5,$3,now())`, f.ws.ID, aisecurity.DefaultConfig(), f.owner.ID, c, aisecurity.ConfigDigest(c))
	must(e)
	path := "/api/v1/workspaces/" + f.ws.Slug + "/ai-security/automation/intake"
	register := func(req receipt.AIIntakeRegistration, want int) receipt.AIIntakePlan {
		t.Helper()
		r := identityHTTPRequest(t, f.handler, "POST", path, gatewayHTTPJSON(t, req), f.cookie, "", want)
		if strings.Contains(r.Body.String(), "private-") || strings.Contains(r.Body.String(), "tokenDigest") {
			t.Fatal("customer fields in result")
		}
		var plan receipt.AIIntakePlan
		if want == 200 {
			must(json.Unmarshal(r.Body.Bytes(), &plan))
		}
		return plan
	}
	identityHTTPRequest(t, f.handler, "POST", path, "{}", f.viewerCookie, "", 403)
	identityHTTPRequest(t, f.handler, "POST", path, `{"token":"private"}`, f.cookie, "", 400)
	pending := register(receipt.AIIntakeRegistration{}, 200)
	if len(pending.NeedsBinding) != 2 || pending.NeedsBinding[0] != 2 || pending.PublishedRevision != 2 {
		t.Fatal("wrong scope", pending)
	}
	key, e := sessionToken()
	must(e)
	token := aiSecurityRuntimePrefix + key
	req := receipt.AIIntakeRegistration{PublishedRevision: 2, Bindings: []receipt.AIIntakeBinding{{Application: 2, TokenDigest: sessionHash(token)}}}
	preflight := func(code int) {
		identityHTTPRequest(t, f.handler, "POST", feedPreflightPath, gatewayHTTPJSON(t, agentpoll.PreflightRequest{Scope: agentpoll.Scope{Channel: "ai_receipts"}, Nonce: strings.Repeat("f", 32)}), nil, token, code)
	}
	register(req, 200)
	preflight(401)
	req.Apply = true
	req.PublishedRevision = 3
	register(req, 409)
	req.PublishedRevision = 2
	req.Bindings = append(req.Bindings, receipt.AIIntakeBinding{Application: 1, TokenDigest: strings.Repeat("d", 64)})
	register(req, 400)
	preflight(401)
	req.Bindings = req.Bindings[:1]
	replies := make(chan receipt.AIIntakePlan, 4)
	for range 4 {
		go func() {
			p, err := f.repo.RegisterAIIntake(ctx, f.ws.ID, f.owner.ID, req)
			if err != nil {
				t.Error(err)
			}
			replies <- p
		}()
	}
	created := 0
	for range 4 {
		v := <-replies
		if len(v.Assignments) != 1 || v.Assignments[0].SourceID < 1 {
			t.Fatal("no receipt source")
		}
		if v.Assignments[0].Created {
			created++
		}
	}
	if created != 1 {
		t.Fatalf("allocated %d sets of credentials", created)
	}
	preflight(204)
	p := register(req, 200)
	if len(p.NeedsBinding) != 1 || p.NeedsBinding[0] != 3 || p.Assignments[0].Created {
		t.Fatal("allocation not idempotent", p)
	}
	req.Bindings[0].TokenDigest = strings.Repeat("c", 64)
	register(req, 409)
	var n int
	must(f.pool.QueryRow(ctx, `SELECT count(*) FROM plume.ai_security_runtime_sources WHERE workspace_id=$1 AND last_seen IS NULL AND receipt_count=0`, f.ws.ID).Scan(&n))
	if n != 1 {
		t.Fatal("registration created activity")
	}
	_, e = f.pool.Exec(ctx, `UPDATE plume.ai_security_runtime_sources SET receipt_count=20000 WHERE workspace_id=$1`, f.ws.ID)
	must(e)
	preflight(401)
	must(f.repo.RevokeAISecurityRuntimeSource(ctx, f.ws.ID, f.owner.ID, p.Assignments[0].SourceID))
	preflight(401)
}
