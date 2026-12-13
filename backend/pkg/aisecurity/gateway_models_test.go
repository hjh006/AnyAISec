package aisecurity

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func modelListRequest(h http.Handler, token, task string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if task != "" {
		r.Header.Set("X-Scarlet-Task-Id", task)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestGatewayModelListUsesLiveScopeWithoutExecution(t *testing.T) {
	var upstreamHits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamHits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(up.Close)
	c := fixture()
	for i := range c.Models {
		c.Models[i].ResponseFormat = "openai_chat"
		c.Models[i].UpstreamModel = "provider-secret-alias"
	}
	blocked := c.Models[0]
	blocked.ID, blocked.Region = "blocked-region", "US"
	missing := c.Models[0]
	missing.ID, missing.EndpointRef = "absent-target", "missing"
	c.Applications[0].ModelIDs = append(c.Applications[0].ModelIDs, blocked.ID, missing.ID)
	c.Models = append(c.Models, blocked, missing)
	catalog := func(context.Context) (Config, error) { return c, nil }
	var discoveryCalls atomic.Int32
	var liveMode atomic.Int32
	controller := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/internal/ai-gateway/resolve" {
			t.Errorf("discovery used side-effecting operation %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var request struct {
			TokenHash      string `json:"tokenHash"`
			ModelDiscovery bool   `json:"modelDiscovery"`
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil || request.TokenHash != tokenHash(aliceToken) {
			t.Error("discovery did not use the authenticated caller credential")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		digest := ConfigDigest(c)
		modelScope := ""
		if request.ModelDiscovery {
			discoveryCalls.Add(1)
			switch liveMode.Load() {
			case 0:
				modelScope = `,"modelIds":["enterprise","blocked-region","absent-target","unknown-model"]`
			case 1:
				modelScope = `,"modelIds":[]`
			case 2:
				digest = strings.Repeat("b", 64)
				modelScope = `,"modelIds":["enterprise"]`
			}
		}
		fmt.Fprintf(w, `{"credentialId":1,"configRevision":2,"applicationId":"app","principalId":"alice","catalogDigest":%q%s}`, digest, modelScope)
	}))
	t.Cleanup(controller.Close)
	client, err := NewGatewayController(GatewayControllerOptions{URL: controller.URL, Token: strings.Repeat("x", 32), WorkspaceSlug: "workspace", Catalog: catalog, AllowLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	runtime, _ := runtimeFixture(t, catalog, up.URL, func(_ context.Context, _ AuditRecord) error {
		t.Error("model discovery recorded an execution audit")
		return nil
	}, nil)
	options := runtime.(*runtimeHandler).options
	options.Authenticate = client.Authenticate
	gateway, err := NewGateway(GatewayOptions{Runtime: options, DiscoverModels: client.DiscoverModels, BeforeExecute: client.BeforeExecute})
	if err != nil {
		t.Fatal(err)
	}
	if got := modelListRequest(gateway, "", ""); got.Code != 401 || discoveryCalls.Load() != 0 {
		t.Fatal(got.Code, got.Body.String())
	}
	const listed = `{"data":[{"created":0,"id":"enterprise","object":"model","owned_by":"scarlet"}],"object":"list"}`
	for _, tc := range []struct {
		mode     int32
		status   int
		response string
	}{
		{0, 200, listed},
		{1, 200, `{"data":[],"object":"list"}`},
		{2, 503, "model_discovery_authorization_unavailable"},
		{3, 503, "model_discovery_authorization_unavailable"},
	} {
		liveMode.Store(tc.mode)
		got := modelListRequest(gateway, aliceToken, "")
		if got.Code != tc.status || !strings.Contains(got.Body.String(), tc.response) || got.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("mode %d: status=%d body=%s", tc.mode, got.Code, got.Body.String())
		}
	}
	misconfigured, err := NewGateway(GatewayOptions{Runtime: options, BeforeExecute: client.BeforeExecute})
	if err != nil {
		t.Fatal(err)
	}
	if got := modelListRequest(misconfigured, aliceToken, ""); got.Code != 503 || strings.Contains(got.Body.String(), `"id":"enterprise"`) {
		t.Fatalf("live authorization absent: status=%d body=%s", got.Code, got.Body.String())
	}
	if discoveryCalls.Load() != 4 || upstreamHits.Load() != 0 {
		t.Fatalf("discovery=%d upstream=%d", discoveryCalls.Load(), upstreamHits.Load())
	}
}

func TestGatewayModelListHonorsTaskAndCatalogChanges(t *testing.T) {
	c := fixture()
	c.Applications[0].RequireTask = true
	for i := range c.Models {
		c.Models[i].ResponseFormat = "openai_chat"
	}
	catalog := func(context.Context) (Config, error) { return c, nil }
	runtime, _ := runtimeFixture(t, catalog, "http://127.0.0.1:2222", nil, nil)
	options := runtime.(*runtimeHandler).options
	options.Targets["othermodel"] = options.Targets["model"]
	tasks := newTestTaskController()
	tasks.grant.ModelIDs = []string{"public"}
	options.TaskControl = tasks.call
	change := false
	discoveryCalls := 0
	gateway, err := NewGateway(GatewayOptions{Runtime: options, DiscoverModels: func(_ context.Context, _ Identity, _ string, _ string) ([]string, error) {
		discoveryCalls++
		if change {
			c.Models[1].Enabled = false
		}
		return []string{"enterprise", "public"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if got := modelListRequest(gateway, aliceToken, ""); got.Code != 403 || discoveryCalls != 0 {
		t.Fatal(got.Code, got.Body.String())
	}
	if got := modelListRequest(gateway, aliceToken, "task-other"); got.Code != 403 {
		t.Fatal(got.Code, got.Body.String())
	}
	if got := modelListRequest(gateway, aliceToken, "task-one"); got.Code != 200 || !strings.Contains(got.Body.String(), `"id":"public"`) || strings.Contains(got.Body.String(), `"id":"enterprise"`) {
		t.Fatal(got.Code, got.Body.String())
	}
	change = true
	if got := modelListRequest(gateway, aliceToken, "task-one"); got.Code != 503 || strings.Contains(got.Body.String(), `"id":"public"`) {
		t.Fatal(got.Code, got.Body.String())
	}
	if tasks.admissions != 0 || tasks.completions != 0 {
		t.Fatal("discovery consumed a task step")
	}
}
