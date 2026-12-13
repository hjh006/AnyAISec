package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aiagentinventory"
)

func TestAIAgentKubernetesInventoryHTTP(t *testing.T) {
	f, _, _, _, _, _ := taskLeaseHTTPSetup(t)
	other := newIdentityHTTPFixture(t)
	base := "/api/v1/workspaces/" + f.ws.Slug + "/ai-security/inventory/agents"
	key := []byte(strings.Repeat("k", 32))
	scope, err := aiagentinventory.NamespaceRef(key, "pilot")
	if err != nil {
		t.Fatal(err)
	}
	registration := gatewayHTTPJSON(t, store.AIAgentKubernetesSourceInput{SourceID: "primary", Namespace: scope})
	identityHTTPRequest(t, f.handler, "POST", base+"/kubernetes", `{"sourceId":"primary","namespace":"private-customer"}`, f.cookie, "", http.StatusBadRequest)
	identityHTTPRequest(t, f.handler, "POST", base+"/kubernetes", registration, f.viewerCookie, "", http.StatusForbidden)
	created := identityHTTPRequest(t, f.handler, "POST", base+"/kubernetes", registration, f.cookie, "", http.StatusCreated)
	var issued struct {
		Source store.AIAgentKubernetesSource `json:"source"`
		Token  string                        `json:"token"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &issued); err != nil || issued.Source.SourceID != "k8s:primary" ||
		!strings.HasPrefix(issued.Token, aiagentinventory.KubernetesTokenPrefix) || issued.Source.ObservedAt != nil {
		t.Fatalf("invalid Kubernetes source registration, decode=%v", err)
	}
	input := `{"kind":"DeploymentList","apiVersion":"apps/v1","metadata":{},"items":[
		{"metadata":{"namespace":"pilot","uid":"u1","name":"billing-agent","labels":{"scarletplume.io/ai-agent":"true"},"annotations":{"scarletplume.io/environment":"test","scarletplume.io/application-id":"app","scarletplume.io/owner":"private-customer","ignored":"do-not-export"}},"spec":{"ignored":"do-not-export"}},
		{"metadata":{"namespace":"pilot","uid":"u2","name":"unmarked"}}
	]}`
	observation, err := aiagentinventory.ReadDeployments(strings.NewReader(input), "pilot", time.Now().UTC(), key, []string{"app"})
	if err != nil {
		t.Fatal(err)
	}
	report := gatewayHTTPJSON(t, observation)
	if strings.Contains(report, "do-not-export") || strings.Contains(report, "unmarked") || strings.Contains(report, "private-customer") || strings.Contains(report, "pilot") || strings.Contains(report, "billing-agent") {
		t.Fatal("unapproved deployment fields left the collector")
	}
	ingest := aiagentinventory.KubernetesPath
	identityHTTPRequest(t, f.handler, "POST", aiagentinventory.LegacyKubernetesPath, "{", nil, issued.Token, http.StatusGone)
	invalid := strings.Replace(report, `"applicationId":"app"`, `"applicationId":"private-not-in-catalog"`, 1)
	identityHTTPRequest(t, f.handler, "POST", ingest, invalid, nil, issued.Token, http.StatusBadRequest)
	invalid = strings.Replace(report, `"owner":"configured"`, `"owner":"private-customer"`, 1)
	identityHTTPRequest(t, f.handler, "POST", ingest, invalid, nil, issued.Token, http.StatusBadRequest)
	var rows int
	if err := f.pool.QueryRow(t.Context(), "SELECT count(*) FROM plume.ai_agent_inventory_sources WHERE workspace_id=$1", f.ws.ID).Scan(&rows); err != nil || rows != 0 {
		t.Fatal("rejected observations persisted")
	}
	identityHTTPRequest(t, f.handler, "POST", ingest, report, f.cookie, issued.Token, http.StatusForbidden)
	identityHTTPRequest(t, f.handler, "POST", ingest, report, nil, "", http.StatusUnauthorized)
	observation.Namespace, _ = aiagentinventory.NamespaceRef(key, "other")
	identityHTTPRequest(t, f.handler, "POST", ingest, gatewayHTTPJSON(t, observation), nil, issued.Token, http.StatusForbidden)
	observation.Namespace = scope
	expected, err := aiagentinventory.ResultReceipt(observation)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		ack := identityHTTPRequest(t, f.handler, "POST", ingest, report, nil, issued.Token, http.StatusNoContent)
		if ack.Header().Get(aiagentinventory.ResultReceiptHeader) != expected {
			t.Fatal("accepted result missing bound acknowledgement")
		}
	}
	observation.Namespace, observation.DeploymentCount = scope, 3
	identityHTTPRequest(t, f.handler, "POST", ingest, gatewayHTTPJSON(t, observation), nil, issued.Token, http.StatusConflict)
	identityHTTPRequest(t, f.handler, "POST", base+"/import", gatewayHTTPJSON(t, store.AIAgentInventoryManifest{
		SourceID: issued.Source.SourceID, Assets: observation.Assets, ObservedAt: time.Now().UTC(),
	}), f.cookie, "", http.StatusBadRequest)
	observe := func(f identityHTTPFixture, endpoint string) store.AIAgentInventory {
		t.Helper()
		response := identityHTTPRequest(t, f.handler, "GET", endpoint, "", f.cookie, "", http.StatusOK)
		var inventory store.AIAgentInventory
		if err := json.Unmarshal(response.Body.Bytes(), &inventory); err != nil || strings.Contains(response.Body.String(), issued.Token) {
			t.Fatal("invalid inventory response or credentials shown after issue")
		}
		return inventory
	}
	inventory := observe(f, base)
	if len(inventory.Kubernetes) != 1 || !inventory.Kubernetes[0].Active || inventory.Kubernetes[0].DeploymentCount == nil ||
		*inventory.Kubernetes[0].DeploymentCount != 2 || len(inventory.Sources) != 1 || inventory.Sources[0].Stale ||
		len(inventory.Sources[0].Assets) != 1 || inventory.Sources[0].Assets[0].ApplicationID != "app" {
		t.Fatalf("missing source scope or observation: %+v", inventory)
	}
	if unrelated := observe(other, "/api/v1/workspaces/"+other.ws.Slug+"/ai-security/inventory/agents"); len(unrelated.Kubernetes)+len(unrelated.Sources) != 0 {
		t.Fatal("source escaped workspace scope")
	}
	identityHTTPRequest(t, f.handler, "POST", base+"/kubernetes/k8s:primary/revoke", "", f.cookie, "", http.StatusNoContent)
	identityHTTPRequest(t, f.handler, "POST", ingest, report, nil, issued.Token, http.StatusUnauthorized)
	revoked := observe(f, base)
	if revoked.Kubernetes[0].Active || !revoked.Sources[0].Stale {
		t.Fatal("revoked source remained active")
	}
}

func TestLegacyKubernetesInventoryHiddenAndAllowsNewRegistration(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	ctx := t.Context()
	const marker = "historical-private-customer"
	_, err := f.pool.Exec(ctx, `INSERT INTO plume.ai_agent_kubernetes_sources(workspace_id,source_id,namespace,created_by,token_hash)
 SELECT $1,'k8s:old-'||i,$2,$3,lpad(to_hex(i),64,'0') FROM generate_series(1,20) i`, f.ws.ID, marker, f.owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.pool.Exec(ctx, `INSERT INTO plume.ai_agent_inventory_sources(workspace_id,source_id,observed_at,imported_by,assets)
 VALUES($1,'k8s:old-1',now(),$2,'[{"name":"historical-private-customer"}]')`, f.ws.ID, f.owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/workspaces/" + f.ws.Slug + "/ai-security/inventory/agents"
	r := identityHTTPRequest(t, f.handler, "GET", base, "", f.cookie, "", http.StatusOK)
	if strings.Contains(r.Body.String(), marker) {
		t.Fatal("legacy registration or snapshot exposed customer text")
	}
	var read store.AIAgentInventory
	if json.Unmarshal(r.Body.Bytes(), &read) != nil || len(read.Kubernetes) != 20 || read.Kubernetes[0].Active || len(read.Sources) != 1 || !read.Sources[0].Stale || len(read.Sources[0].Assets) != 0 {
		t.Fatal("legacy result not marked historical")
	}
	reg := store.AIAgentKubernetesSourceInput{SourceID: "upgraded", Namespace: "ns-" + strings.Repeat("a", 40)}
	identityHTTPRequest(t, f.handler, "POST", base+"/kubernetes", gatewayHTTPJSON(t, reg), f.cookie, "", http.StatusCreated)
}
