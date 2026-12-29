package httpapi

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestSpearHTTP(t *testing.T) {
	c, other := newContractClient(t), newContractClient(t)
	const path = "/spear"
	c.call("GET", path, nil, nil, 401)
	c.call("GET", path, nil, other.cookie, 404)
	c.call("GET", path+"?workspace=other", nil, c.cookie, 400)
	c.call("POST", path, "{}", &http.Cookie{Name: c.cookie.Name, Value: "invalid"}, 401)
	c.call("POST", path, "{}", other.cookie, 404)
	c.call("POST", path+"?force=1", "{}", c.cookie, 400)
	for _, body := range []string{
		`{}`, `null`, `{"action":"execute","id":1}`,
		`{"action":"request","caseId":1,"credentialId":1,"revision":1,"scope":"dedicated_noncritical"}`,
		`{"action":"approve","id":1,"scope":"dedicated_noncritical"}`,
		`{"action":"approve","id":1}`, `{"action":"enable"}`,
		`{"action":"stop","id":0}`, `{"action":"stop","id":1,"id":2}`,
		`{"action":"stop","id":1,"scope":"dedicated_noncritical"}`,
		`{"action":"stop","id":1,"credentialId":1}`,
		`{"action":"stop","id":1,"gates":[{"key":"identity","passed":true}]}`,
		`{"action":"stop","id":1,"threshold":1}`,
		`{"action":"stop","id":1,"target":"example.invalid"}`,
		`{"action":"stop","id":1,"force":true}`,
	} {
		c.call("POST", path, body, c.cookie, 400)
	}

	ctx := t.Context()
	cfg, err := c.repo.SaveGatewayConfig(ctx, c.ws.ID, c.owner.ID, 0, gatewayHTTPConfig())
	if err != nil {
		t.Fatal(err)
	}
	cred, token, err := c.repo.CreateGatewayCredential(ctx, c.ws.ID, c.owner.ID, "app", "dedicated")
	if err != nil {
		t.Fatal(err)
	}
	read := func(cookie *http.Cookie) store.SpearView {
		t.Helper()
		w := c.call("GET", path, nil, cookie, 200)
		if w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), token) || strings.Contains(w.Body.String(), sessionHash(token)) {
			t.Fatal("unsafe spear response")
		}
		for _, retired := range []string{`"candidates":`, `"canApprove":`} {
			if strings.Contains(w.Body.String(), retired) {
				t.Fatalf("retired control %s is still advertised", retired)
			}
		}
		return contractDecode[store.SpearView](t, w)
	}
	var observed time.Time
	if err := c.pool.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&observed); err != nil {
		t.Fatal(err)
	}
	r := aisecurity.Result{
		EventID: strings.Repeat("a", 32), ObservedAt: observed.UTC(), Stage: "decision", Kind: "model",
		Decision: "deny", Code: "context_instruction_input_denied", Execution: aisecurity.Execution{Outcome: "not_attempted"},
	}
	if _, err = c.repo.ReceiveGatewayResult(ctx, c.ws.Slug, aisecurity.ResultEnvelope{Version: 1, Result: r}); err != nil {
		t.Fatal(err)
	}
	if v := read(c.cookie); v.Records == nil || len(v.Records) != 0 {
		t.Fatal("unbound denial must leave the record list empty")
	}
	r.EventID = strings.Repeat("b", 32)
	proof := aisecurity.GatewayDenialProof(sessionHash(token), c.ws.Slug, cfg.CatalogDigest, cred.ID, cfg.Revision, r)
	if _, err = c.repo.ReceiveGatewayResultWithProof(ctx, c.ws.Slug, aisecurity.ResultEnvelope{Version: 1, Result: r}, proof); err != nil {
		t.Fatal(err)
	}
	var caseID, revision int64
	if err = c.pool.QueryRow(ctx, `SELECT id,revision FROM plume.ai_defense_cases
		WHERE workspace_id=$1 AND credential_id=$2 AND origin='gateway' AND signal='injection'`,
		c.ws.ID, cred.ID).Scan(&caseID, &revision); err != nil {
		t.Fatal(err)
	}
	// Even a valid previous-version request for a real signed denial must
	// not let an owner enroll a static credential or start a review.
	c.call("POST", path, map[string]any{"action": "request", "scope": "dedicated_noncritical",
		"caseId": caseID, "credentialId": cred.ID, "revision": revision}, c.cookie, 400)
	if v := read(c.cookie); len(v.Records) != 0 {
		t.Fatal("static credential or retired request started a guard")
	}

	// A hold executed under schema 149 must stay releasable after upgrade.
	// The HTTP API cannot create it. Exercise the worker separately in store tests.
	reviewer := c.role("reviewer")
	legacyHold := func() int64 {
		t.Helper()
		var id int64
		var decision store.SpearDecision
		for _, key := range []string{"owner", "review", "gateway", "credential", "incident", "fresh", "volume", "diversity", "quiet", "budget"} {
			decision.Gates = append(decision.Gates, store.SpearGate{Key: key, Passed: true})
		}
		err := c.pool.QueryRow(ctx, `WITH held AS (
		  INSERT INTO plume.ai_defense_holds(workspace_id,case_id,credential_id,actor_id,until_at)
		  VALUES($1,$2,$3,0,statement_timestamp()+interval '5 minutes') RETURNING id,started_at
		)
		INSERT INTO plume.spear_guards(workspace_id,case_id,credential_id,gateway_revision,catalog_digest,
		  tenant_revision,requested_by,approved_by,created_at,expires_at,armed_at,executed_at,hold_id,snapshot)
		SELECT $1,$2,$3,$4,$5,1,$6,$7,started_at-interval '2 minutes',started_at+interval '8 minutes',
		  started_at-interval '1 minute',started_at,id,$8 FROM held RETURNING id`,
			c.ws.ID, caseID, cred.ID, cfg.Revision, cfg.CatalogDigest, c.owner.ID, reviewer, decision).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	id := legacyHold()
	if v := read(c.cookie); len(v.Records) != 1 || v.Records[0].ID != id || v.Records[0].Automatic || v.Records[0].State != "active" || !v.Records[0].CanStop {
		t.Fatal("legacy hold lost its origin or emergency release capability")
	}
	stop := map[string]any{"action": "stop", "id": id}
	other.call("POST", path, stop, other.cookie, 404)
	c.call("POST", path, map[string]any{"action": "approve", "scope": "dedicated_noncritical", "id": id}, c.viewerCookie, 400)
	c.call("POST", path, map[string]any{"action": "execute", "id": id}, c.cookie, 400)
	for _, role := range []string{"viewer", "operator"} {
		c.role(role)
		v := read(c.viewerCookie)
		if len(v.Records) != 1 || v.Records[0].CanStop {
			t.Fatal("read-only member received control capability")
		}
		c.call("POST", path, stop, c.viewerCookie, 403)
	}
	c.role("reviewer")
	if v := read(c.viewerCookie); len(v.Records) != 1 || !v.Records[0].CanStop {
		t.Fatal("reviewer cannot release an active hold")
	}
	c.call("POST", path, stop, c.viewerCookie, 204)
	if v := read(c.cookie); len(v.Records) != 1 || v.Records[0].State != "released" || v.Records[0].CanStop {
		t.Fatal("a released hold must be terminal")
	}
	newID := legacyHold()
	c.call("POST", path, stop, c.cookie, 409)
	c.call("POST", path, map[string]any{"action": "stop", "id": newID}, c.cookie, 204)
}
