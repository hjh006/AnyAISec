package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aiagentinventory"
)

func TestFeedPreflightRequiresActiveOwnerAndMatchingBinding(t *testing.T) {
	f, other := newIdentityHTTPFixture(t), newIdentityHTTPFixture(t)
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	issue := func(prefix string) string { v, e := sessionToken(); must(e); return prefix + v }
	appToken, inventoryToken, opsToken := issue(""), issue(aiagentinventory.KubernetesTokenPrefix), issue(runtimesecurity.SourceTokenPrefix)
	asset, e := f.repo.CreateAsset(ctx, f.ws.ID, "Approved application", "support", "Operations")
	must(e)
	foreign, e := other.repo.CreateAsset(ctx, other.ws.ID, "Foreign application", "support", "Operations")
	must(e)
	app, e := f.repo.CreateApplicationSource(ctx, f.ws.ID, f.owner.ID, store.ApplicationSourceInput{Name: "application feed", AssetIDs: []int64{asset.ID}}, sessionHash(appToken))
	must(e)
	ref, e := aiagentinventory.NamespaceRef(make([]byte, 32), "approved")
	must(e)
	wrongRef, e := aiagentinventory.NamespaceRef(make([]byte, 32), "different")
	must(e)
	inv, e := f.repo.CreateAIAgentKubernetesSource(ctx, f.ws.ID, f.owner.ID, store.AIAgentKubernetesSourceInput{SourceID: "pilot", Namespace: ref}, sessionHash(inventoryToken))
	must(e)
	ops, e := f.repo.CreateOperationsSource(ctx, f.ws.ID, f.owner.ID, store.OperationsSourceInput{Name: "scans", Kind: "security_events", OwnerTeam: "Operations"}, sessionHash(opsToken))
	must(e)
	nonce := strings.Repeat("af", 16)
	body := func(scope agentpoll.Scope) string {
		b, err := json.Marshal(agentpoll.PreflightRequest{Scope: scope, Nonce: nonce})
		must(err)
		return string(b)
	}
	post := func(token string, scope agentpoll.Scope, want int) {
		t.Helper()
		r := identityHTTPRequest(t, f.handler, http.MethodPost, feedPreflightPath, body(scope), nil, token, want)
		if want == 204 {
			if r.Body.Len() != 0 || r.Header().Get("Cache-Control") != "no-store" || r.Header().Get(agentpoll.PreflightHeader) != "v1."+nonce {
				t.Fatal("unexpected preflight response")
			}
		} else if r.Header().Get(agentpoll.PreflightHeader) != "" || strings.Contains(r.Body.String(), token) || strings.Contains(r.Body.String(), ref) {
			t.Fatal("leaky rejection")
		}
	}
	application := agentpoll.Scope{Channel: "application"}
	inventory := agentpoll.Scope{Channel: "kubernetes", NamespaceRef: ref}
	artifact := agentpoll.Scope{Channel: "artifact", AssetID: asset.ID}
	all := func(want int) {
		t.Helper()
		post(appToken, application, want)
		post(inventoryToken, inventory, want)
		post(opsToken, artifact, want)
		post(opsToken, agentpoll.Scope{Channel: "artifact"}, want)
	}
	all(204)
	post(appToken, agentpoll.Scope{Channel: "application", AssetID: asset.ID}, 400)
	post(appToken, inventory, 401)
	post(opsToken, application, 401)
	post(inventoryToken, agentpoll.Scope{Channel: "kubernetes", NamespaceRef: "private-name"}, 400)
	post(inventoryToken, agentpoll.Scope{Channel: "kubernetes", NamespaceRef: wrongRef}, 401)
	post(opsToken, agentpoll.Scope{Channel: "artifact", AssetID: foreign.ID}, 401)
	post(opsToken, agentpoll.Scope{Channel: "artifact", AssetID: -1}, 400)
	for _, invalid := range []string{`{"channel":"application"}`, strings.Replace(body(application), nonce, "private", 1), strings.Replace(body(application), "{", `{"channel":"application",`, 1), strings.Replace(body(application), "{", `{"raw":"private",`, 1)} {
		identityHTTPRequest(t, f.handler, "POST", feedPreflightPath, invalid, nil, appToken, 400)
	}
	identityHTTPRequest(t, f.handler, "POST", feedPreflightPath, body(application), f.cookie, appToken, 403)
	identityHTTPRequest(t, f.handler, "POST", feedPreflightPath+"?other=x", body(application), nil, appToken, 400)
	var clean bool
	must(f.pool.QueryRow(ctx, `SELECT
  (SELECT latest_batch_id IS NULL FROM plume.application_sources WHERE id=$1)
  AND (SELECT deployment_count IS NULL FROM plume.ai_agent_kubernetes_sources WHERE workspace_id=$2 AND source_id=$3)
  AND (SELECT last_seen IS NULL FROM plume.operations_sources WHERE id=$4)
  AND NOT EXISTS(SELECT 1 FROM plume.ai_agent_inventory_sources WHERE workspace_id=$2)
  AND NOT EXISTS(SELECT 1 FROM plume.operations_security_events WHERE workspace_id=$2)`, app.ID, f.ws.ID, inv.SourceID, ops.ID).Scan(&clean))
	if !clean {
		t.Fatal("preflight created observations")
	}
	role := func(v string) {
		_, e := f.pool.Exec(ctx, "UPDATE plume.memberships SET role=$3 WHERE workspace_id=$1 AND user_id=$2", f.ws.ID, f.owner.ID, v)
		must(e)
	}
	role("operator")
	all(401)
	role("owner")
	all(204)
	must(f.repo.RevokeApplicationSource(ctx, f.ws.ID, f.owner.ID, app.ID))
	must(f.repo.RevokeAIAgentKubernetesSource(ctx, f.ws.ID, f.owner.ID, inv.SourceID))
	must(f.repo.RevokeOperationsSource(ctx, f.ws.ID, f.owner.ID, ops.ID))
	all(401)
}
