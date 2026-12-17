package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aiobserve"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestTenantOwnerAndSiblingIsolationHTTP(t *testing.T) {
	f, b := newIdentityHTTPFixture(t), newIdentityHTTPFixture(t)
	base := "/api/v1/workspaces/" + f.ws.Slug + "/tenant"
	call := func(method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		return identityHTTPRequest(t, f.handler, method, base+path, body, f.cookie, "", status)
	}
	identityHTTPRequest(t, f.handler, "GET", base, "", b.cookie, "", 404)
	identityHTTPRequest(t, f.handler, "GET", base, "", f.viewerCookie, "", 403)
	identityHTTPRequest(t, f.handler, "GET", base+"/nodes", "", f.viewerCookie, "", 403)
	identityHTTPRequest(t, f.handler, "GET", base+"/nodes", "", b.cookie, "", 404)
	identityHTTPRequest(t, f.handler, "PUT", base, `{"name":"Demo","paused":true,"expectedRevision":1}`, f.viewerCookie, "", 403)
	var first store.TenantOverview
	if e := json.Unmarshal(call("GET", "", "", 200).Body.Bytes(), &first); e != nil || !first.Home || first.Usage == nil || first.Usage.Workspaces != 1 || len(first.Workspaces) != 1 || first.Revision != 1 {
		t.Fatal("unexpected home", e)
	}
	call("PUT", "", `{"expectedRevision":1,"name":"Tenant","paused":false,"modelLimit":99}`, 400)
	call("PUT", "", `{"expectedRevision":1,"name":"Tenant","paused":false,"paused":true}`, 400)
	call("POST", "/workspaces", `{"expectedRevision":1,"slug":"bad slug","name":"Child"}`, 400)
	childSlug := f.ws.Slug + "-branch"
	body := fmt.Sprintf(`{"expectedRevision":1,"slug":%q,"name":"Branch"}`, childSlug)
	var child store.Workspace
	if e := json.Unmarshal(call("POST", "/workspaces", body, 201).Body.Bytes(), &child); e != nil || child.Role != "owner" || child.Slug != childSlug {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if _, e := f.pool.Exec(context.Background(), `DELETE FROM plume.workspaces WHERE id=$1`, child.ID); e != nil {
			t.Error(e)
		}
	})
	call("POST", "/workspaces", body, 409)
	childBase := "/api/v1/workspaces/" + childSlug + "/tenant"
	r := identityHTTPRequest(t, f.handler, "GET", childBase, "", f.cookie, "", 200)
	var summary store.TenantOverview
	if json.Unmarshal(r.Body.Bytes(), &summary) != nil || summary.Home || summary.Usage != nil || len(summary.Workspaces) != 0 || summary.Name != first.Name {
		t.Fatal("leaked sibling directory or lost tenant")
	}
	identityHTTPRequest(t, f.handler, "GET", childBase, "", f.viewerCookie, "", 404)
	identityHTTPRequest(t, f.handler, "PUT", childBase, `{"expectedRevision":2,"name":"Sub","paused":true}`, f.cookie, "", 403)
	call("PUT", "", `{"expectedRevision":2,"name":"Tenant","paused":true}`, 204)
	call("PUT", "", `{"expectedRevision":2,"name":"Stale","paused":false}`, 409)
	call("POST", "/workspaces", `{"expectedRevision":3,"slug":"another","name":"Second"}`, 403)
	identityHTTPRequest(t, f.handler, "POST", childBase+"/nodes", `{"purpose":"gateway","name":"Paused","days":30}`, f.cookie, "", 403)
	if e := json.Unmarshal(call("GET", "", "", 200).Body.Bytes(), &summary); e != nil || !summary.Paused || summary.Usage.Workspaces != 2 || len(summary.Workspaces) != 2 {
		t.Fatal("tenant state", e)
	}
	call("PUT", "", `{"expectedRevision":3,"name":"Tenant","paused":false}`, 204)
	call("GET", "/nodes?before=-1", "", 400)
	if _, e := f.pool.Exec(t.Context(), `UPDATE plume.workspaces SET tenant_id=$2 WHERE id=$1`, child.ID, b.ws.ID); e == nil {
		t.Fatal("tenant reassignment allowed")
	}
}

func TestNodeDirectoryRotationScopeAndLegacyHTTP(t *testing.T) {
	f, b := newIdentityHTTPFixture(t), newIdentityHTTPFixture(t)
	base := "/api/v1/workspaces/" + f.ws.Slug + "/tenant"
	legacy := strings.Repeat("x", 43)
	t.Setenv("SCARLET_GATEWAY_CONTROL_TOKENS", gatewayHTTPJSON(t, map[string]string{f.ws.Slug: legacy}))
	call := func(method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		return identityHTTPRequest(t, f.handler, method, base+path, body, f.cookie, "", status)
	}
	type credential struct {
		Node  store.NodeIssue `json:"node"`
		Token string          `json:"token"`
	}
	issue := func(path, body string) credential {
		t.Helper()
		r := call("POST", path, body, 201)
		var c credential
		if json.Unmarshal(r.Body.Bytes(), &c) != nil || c.Node.ID < 1 || !strings.HasPrefix(c.Token, nodeCredentialPrefix) || r.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("bad one-time credential")
		}
		return c
	}
	gateway := issue("/nodes", `{"purpose":"gateway","name":"South","days":60}`)
	audit := issue("/nodes", `{"purpose":"audit","name":"Export","days":30}`)
	call("POST", "/nodes", `{"purpose":"audit","name":"south","days":3}`, 409)
	call("POST", "/nodes", `{"purpose":"admin","name":"Bad","days":3}`, 400)
	call("POST", "/nodes", `{"purpose":"gateway","name":"Bad","days":366}`, 400)
	ref := strings.Repeat("d", 64)
	beat := func(slug, key, identity string, want int) {
		t.Helper()
		request := httptest.NewRequest("POST", "/api/v1/internal/ai-gateway/heartbeat", strings.NewReader(
			fmt.Sprintf(`{"workspaceSlug":%q,"id":%q,"version":"scarlet-gateway-v4","status":"healthy","failures":0,"capabilities":[]}`, slug, identity)))
		request.Header.Set("X-Scarlet-Node-Protocol", "results-v1")
		request.Header.Set("Authorization", "Bearer "+key)
		request.Header.Set("Content-Type", "application/json")
		if key != legacy {
			request.Header.Set("X-Scarlet-Node-Ref", identity)
		}
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, request)
		if w.Code != want {
			t.Fatalf("heartbeat code=%d expected=%d %s", w.Code, want, w.Body.String())
		}
	}
	beat(f.ws.Slug, legacy, ref, 200)
	beat(f.ws.Slug, audit.Token, ref, 401)
	beat(b.ws.Slug, gateway.Token, ref, 401)
	beat(f.ws.Slug, gateway.Token, ref, 200)
	beat(f.ws.Slug, gateway.Token, strings.Repeat("a", 64), 401)
	export := "/api/v1/internal/ai-gateway/audit/export?workspaceSlug=" + f.ws.Slug
	identityHTTPRequest(t, f.handler, "GET", export, "", nil, gateway.Token, 401)
	identityHTTPRequest(t, f.handler, "GET", export, "", nil, audit.Token, 200)
	call("PUT", "/legacy-access", `{"expectedRevision":1,"enabled":false}`, 204)
	beat(f.ws.Slug, legacy, ref, 401)
	call("PUT", "/legacy-access", `{"expectedRevision":1,"enabled":true}`, 409)
	path := fmt.Sprintf("/nodes/%d", gateway.Node.ID)
	call("POST", path+"/rotate", `{"expectedRevision":1,"days":7,"graceMinutes":30}`, 400)
	next := issue(path+"/rotate", `{"expectedRevision":1,"days":7,"graceMinutes":10}`)
	if next.Node.Revision != 2 || next.Node.GraceUntil == nil || gateway.Token == next.Token {
		t.Fatal("rotation")
	}
	beat(f.ws.Slug, gateway.Token, ref, 200)
	beat(f.ws.Slug, next.Token, ref, 200)
	dir := call("GET", "/nodes", "", 200).Body.Bytes()
	var d store.NodeDirectory
	if e := json.Unmarshal(dir, &d); e != nil || !d.LegacyConfigured || d.LegacyAllowed || len(d.Items) != 2 || d.Items[1].Status != "healthy" || d.Items[1].CurrentUsedAt == nil {
		t.Fatal("bad directory", e)
	}
	for _, key := range []string{next.Token, gateway.Token, audit.Token, sessionHash(gateway.Token), legacy, ref} {
		if strings.Contains(string(dir), key) {
			t.Fatal("secret or private ref in node directory")
		}
	}
	final := issue(path+"/rotate", `{"expectedRevision":2,"days":30,"graceMinutes":0}`)
	beat(f.ws.Slug, next.Token, ref, 401)
	beat(f.ws.Slug, gateway.Token, ref, 401)
	beat(f.ws.Slug, final.Token, ref, 200)
	pinned, e := f.repo.AuthenticateNode(t.Context(), f.ws.Slug, sessionHash(final.Token), "gateway", ref, false)
	if e != nil {
		t.Fatal(e)
	}
	call("POST", path+"/revoke", `{"expectedRevision":2}`, 409)
	call("POST", path+"/revoke", `{"expectedRevision":3}`, 204)
	beat(f.ws.Slug, final.Token, ref, 401)
	if e = f.repo.GatewayHeartbeat(pinned, f.ws.Slug, store.GatewayNode{ID: ref, Status: "healthy"}); e == nil {
		t.Fatal("stale authority crossed revocation")
	}
	identityHTTPRequest(t, f.handler, "GET", export, "", nil, audit.Token, 200)
	call("POST", path+"/rotate", `{"expectedRevision":4,"days":5,"graceMinutes":0}`, 404)
	call("PUT", "/legacy-access", `{"expectedRevision":2,"enabled":true}`, 204)
	beat(f.ws.Slug, legacy, ref, 200)
	history, e := f.repo.GatewayAudit(t.Context(), f.ws.ID, f.owner.ID, 0, 100)
	if e != nil || !history.Valid {
		t.Fatal("audit integrity", e)
	}
	raw := gatewayHTTPJSON(t, history)
	for _, secret := range []string{gateway.Token, sessionHash(next.Token), final.Token, audit.Token} {
		if strings.Contains(raw, secret) {
			t.Fatal("credential material in audit")
		}
	}
}

func TestModelSaturationPreservesObservationsReceiptsAndAlertAcknowledgement(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	metrics := strings.Repeat("C", 36)
	traffic, e := NewTraffic(f.repo, `{"alertPull":4,"alertAck":4}`, metrics)
	if e != nil {
		t.Fatal(e)
	}
	h := NewWithTraffic(f.repo, "https://app.example.invalid", true, nil, nil, traffic)
	s := server{traffic: traffic, store: f.repo}
	for range 8 {
		release := s.take(httptest.NewRecorder(), modelLane)
		if release == nil {
			t.Fatal("unexpected early saturation")
		}
		defer release()
	}
	busy := httptest.NewRecorder()
	if s.take(busy, modelLane) != nil || busy.Code != 429 || busy.Header().Get("Retry-After") == "" {
		t.Fatal("expected retry hint")
	}
	t.Run("shared process", func(t *testing.T) {
		for i, workspace := range []identityHTTPFixture{f, newIdentityHTTPFixture(t)} {
			t.Run(fmt.Sprintf("tenant-%d", i), func(t *testing.T) {
				t.Parallel()
				exerciseTenantDelivery(t, workspace, h, &s, metrics, false)
			})
		}
	})
	t.Run("full pull lane", func(t *testing.T) {
		exerciseTenantDelivery(t, newIdentityHTTPFixture(t), h, &s, metrics, true)
	})
}

func exerciseTenantDelivery(t *testing.T, f identityHTTPFixture, h http.Handler, s *server, metrics string, fillPull bool) {
	t.Helper()
	ctx := t.Context()
	base := "/api/v1/workspaces/" + f.ws.Slug
	credential := func(path, body string) string {
		t.Helper()
		w := identityHTTPRequest(t, h, "POST", base+path, body, f.cookie, "", 201)
		var v struct {
			Token string `json:"token"`
		}
		if json.Unmarshal(w.Body.Bytes(), &v) != nil || v.Token == "" {
			t.Fatal("source setup failed")
		}
		return v.Token
	}
	observer := credential("/ai-defense/observers", `{"name":"fixture","mode":"listen","requireActivity":true}`)
	reader := credential("/ai-defense/alert-readers", `{"name":"siem","maxPriority":1}`)
	c := aisecurity.DefaultConfig()
	c.Applications = []aisecurity.Application{{ID: "app", Enabled: true}}
	digest := aisecurity.ConfigDigest(c)
	body, _ := json.Marshal(c)
	if _, err := f.pool.Exec(ctx, `INSERT INTO plume.ai_security_configurations(workspace_id,revision,configuration,updated_by,published_revision,published_configuration,published_digest,published_by,published_at) VALUES($1,1,$2,$3,1,$2,$4,$3,now())`, f.ws.ID, body, f.owner.ID, digest); err != nil {
		t.Fatal(err)
	}
	source := credential("/ai-security/runtime-sources", gatewayHTTPJSON(t, store.AISecurityRuntimeSourceInput{Name: "receipt", ApplicationID: "app", CatalogDigest: digest}))
	incoming := IngestOnly(h)
	identityHTTPRequest(t, incoming, "GET", base+"/tenant", "", f.cookie, "", 404)
	identityHTTPRequest(t, h, "GET", "/api/v1/internal/capacity", "", f.cookie, "", 404)
	m := identityHTTPRequest(t, incoming, "GET", "/api/v1/internal/capacity", "", nil, metrics, 200)
	if !strings.Contains(m.Body.String(), `"inUse":8`) || !strings.Contains(m.Body.String(), `"rejected":1`) {
		t.Fatal("missing admission metrics")
	}
	input := aiobserve.Batch{Version: 1, Events: []aiobserve.Event{{ID: strings.Repeat("e", 32), ObservedMS: time.Now().UnixMilli(), Format: "otlp_trace", Operation: "agent", Provider: "other", Framework: "langgraph", Signal: "injection", Outcome: "observed", Inspection: "metadata"}}}
	post := func(want int) {
		t.Helper()
		r := httptest.NewRequest("POST", aiObservationsPath, strings.NewReader(gatewayHTTPJSON(t, input)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+observer)
		r.Header.Set("X-Scarlet-Observation", strings.Repeat("7", 32))
		w := httptest.NewRecorder()
		incoming.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("observations %d expected %d %s", w.Code, want, w.Body.String())
		}
		if want == 429 && w.Header().Get("Retry-After") == "" {
			t.Fatal("missing observation retry")
		}
	}
	post(200)
	post(200)
	page := identityHTTPRequest(t, incoming, "GET", alertPath, "", nil, reader, 200)
	var events []store.AlertCloudEvent
	if json.Unmarshal(page.Body.Bytes(), &events) != nil || len(events) != 1 {
		t.Fatal("expected one event after replay")
	}
	if fillPull {
		for range cap(s.traffic.gates[pullLane].slots) {
			holdPull := s.take(httptest.NewRecorder(), pullLane)
			if holdPull == nil {
				t.Fatal("pull already busy")
			}
			defer holdPull()
		}
		if v := identityHTTPRequest(t, incoming, "GET", alertPath, "", nil, reader, 429); v.Header().Get("Retry-After") == "" {
			t.Fatal("missing pull retry")
		}
	}
	ack := fmt.Sprintf(`{"items":[{"caseId":%d,"revision":1}]}`, events[0].Data.CaseID)
	identityHTTPRequest(t, incoming, "POST", alertPath+"/ack", ack, nil, reader, 204)
	r := aisecurity.AuditRecord{EventID: strings.Repeat("a", 32), RequestID: "synthetic-http-receipt", Stage: "completed", ObservedAt: time.Now().UTC(), RuntimeProtocolVersion: aisecurity.RuntimeProtocolVersion, InspectionVersion: aisecurity.InspectionVersion, Decision: aisecurity.Decision{Outcome: "allow", Code: "allowed", CatalogVersion: c.Version, CatalogDigest: digest, RequestDigest: strings.Repeat("c", 64), Kind: "model", ApplicationID: "app", PrincipalID: "principal", Rules: []string{}, Categories: []string{}, Coverage: []string{}, AllowedDocumentIDs: []string{}}, Execution: aisecurity.Execution{Attempted: true, Outcome: "succeeded", HTTPStatus: 200}}
	identityHTTPRequest(t, incoming, "POST", aiSecurityRuntimePath, resultEnvelopeJSON(t, r, "", ""), nil, source, 200)
	view, e := f.repo.TenantOverview(ctx, f.ws.ID, f.owner.ID)
	if e != nil || view.Usage.Observations != 1 {
		t.Fatal("quota replay", e)
	}
	plan := view.TenantPlan
	plan.ObservationLimit = 1
	if e = f.repo.ConfigureTenantPlan(ctx, f.ws.Slug, view.Revision, plan); e != nil {
		t.Fatal(e)
	}
	post(200)
	input.Events[0].ID = strings.Repeat("b", 32)
	post(429)
	view, e = f.repo.TenantOverview(ctx, f.ws.ID, f.owner.ID)
	if e != nil || view.Usage.Observations != 1 {
		t.Fatal("rejected event charged", e)
	}
	t.Log("8/8 model slots held: observation=200 receipt=200 alert pull=200 ack=204; quota replay=200")
}

func TestTrafficLimitsFailClosed(t *testing.T) {
	for _, bad := range []string{`{}x`, `null`, `{"model":0}`, `{"model":7,"model":1}`, `{"receipt":513}`, `{"unknown":4}`} {
		if _, e := NewTraffic(nil, bad, ""); e == nil {
			t.Fatal("invalid limits accepted")
		}
	}
	if _, e := NewTraffic(nil, "", "short"); e == nil {
		t.Fatal("short token accepted")
	}
}

func TestRegisteredNodeWithOfficialController(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	ctx := t.Context()
	nodeID := "private-office-gateway"
	const token = nodeCredentialPrefix + "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	if _, e := f.repo.IssueNodeKey(ctx, f.ws.ID, f.owner.ID, 0, 0, "hq", "gateway", sessionHash(token), 30, 0); e != nil {
		t.Fatal(e)
	}
	server := httptest.NewServer(IngestOnly(f.handler))
	defer server.Close()
	options := aisecurity.GatewayControllerOptions{
		URL: server.URL, NodeID: nodeID, WorkspaceSlug: f.ws.Slug, Token: token, AllowLoopback: true,
		PrivacyKey: []byte(strings.Repeat("a", 32)), Catalog: func(context.Context) (aisecurity.Config, error) { return aisecurity.Config{}, nil },
	}
	c, e := aisecurity.NewGatewayController(options)
	if e != nil {
		t.Fatal(e)
	}
	if e = c.Heartbeat(ctx, nodeID, "healthy", 0); e != nil {
		t.Fatal(e)
	}
	if e = c.Heartbeat(ctx, "other-office", "healthy", 0); e == nil {
		t.Fatal("changed identity accepted")
	}
	var privateRef string
	if e = f.pool.QueryRow(ctx, `SELECT heartbeat_ref FROM plume.node_registrations WHERE workspace_id=$1 AND name='hq'`, f.ws.ID).Scan(&privateRef); e != nil || len(privateRef) != 64 || strings.Contains(privateRef, nodeID) {
		t.Fatal("raw node id leaked or missing", e)
	}
	options.PrivacyKey = []byte(strings.Repeat("b", 32))
	other, e := aisecurity.NewGatewayController(options)
	if e != nil {
		t.Fatal(e)
	}
	if e = other.Heartbeat(ctx, nodeID, "healthy", 0); e == nil {
		t.Fatal("different privacy key accepted")
	}
}

func TestAlertReaderAndMachineRouteIsolation(t *testing.T) {
	traffic, e := NewTraffic(nil, "", "")
	if e != nil {
		t.Fatal(e)
	}
	s := server{traffic: traffic}
	for i := range 2 {
		release := s.takeAlert(httptest.NewRecorder(), pullLane, "first")
		if release == nil {
			t.Fatalf("slot %d", i)
		}
		defer release()
	}
	w := httptest.NewRecorder()
	if s.takeAlert(w, pullLane, "first") != nil || w.Code != 429 || w.Header().Get("X-Scarlet-Limit") != "alertReader" {
		t.Fatal("unfair reader")
	}
	for _, p := range []struct{ lane, reader string }{{pullLane, "second"}, {ackLane, "first"}} {
		release := s.takeAlert(httptest.NewRecorder(), p.lane, p.reader)
		if release == nil {
			t.Fatal("reader starved", p)
		}
		release()
	}
	ingest := IngestOnly(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	for _, test := range []struct {
		path, header string
		status       int
	}{
		{endpointPolicyPath, "", 204}, {runtimeControlsPath, "", 204}, {alertPath, "", 204},
		{"/api/v1/session", "", 404}, {"/api/v1/workspaces/a/tenant", "", 404},
		{endpointPolicyPath, "Cookie", 404}, {alertPath, "Origin", 404},
	} {
		r := httptest.NewRequest("GET", test.path, nil)
		if test.header != "" {
			r.Header.Set(test.header, "unexpected")
		}
		w := httptest.NewRecorder()
		ingest.ServeHTTP(w, r)
		if w.Code != test.status {
			t.Fatal(test.path, test.header, w.Code)
		}
	}
}

func TestLegacyControlLookupRechecksConfiguration(t *testing.T) {
	first, second := strings.Repeat("a", 45), strings.Repeat("b", 45)
	key := "SCARLET_GATEWAY_CONTROL_TOKENS"
	t.Setenv(key, fmt.Sprintf(`{"hq":%q,"other":%q,"different":%q}`, first, first, second))
	if gatewayControlToken("hq") != "" || gatewayControlToken("other") != "" || gatewayControlToken("different") != second {
		t.Fatal("ambiguous credential")
	}
	t.Setenv(key, fmt.Sprintf(`{"hq":%q}`, first))
	if gatewayControlToken("hq") != first || gatewayControlToken("different") != "" {
		t.Fatal("stale config")
	}
	t.Setenv(key, fmt.Sprintf(`{"hq":%q,"hq":%q}`, first, second))
	if gatewayControlToken("hq") != "" {
		t.Fatal("duplicate alias accepted")
	}
}

func TestNodeInventoryFiltersUseStableWorkspaceCursor(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	base := "/api/v1/workspaces/" + f.ws.Slug + "/tenant/nodes"
	_, e := f.pool.Exec(t.Context(), `INSERT INTO plume.node_registrations(workspace_id,name,purpose,expires_at,revoked_at)
	SELECT $1, 'Edge-'||i, 'gateway',now()+(CASE WHEN i=2 THEN interval '2 days' WHEN i=3 THEN -interval '1 day' ELSE interval '2 months' END),
	CASE WHEN i=4 THEN now() END FROM generate_series(1,55) i`, f.ws.ID)
	if e != nil {
		t.Fatal(e)
	}
	load := func(query string, want int) store.NodeDirectory {
		t.Helper()
		r := identityHTTPRequest(t, f.handler, "GET", base+query, "", f.cookie, "", 200)
		var dir store.NodeDirectory
		if e := json.Unmarshal(r.Body.Bytes(), &dir); e != nil || len(dir.Items) != want {
			t.Fatalf("%s got %d, %v", query, len(dir.Items), e)
		}
		return dir
	}
	first := load("", 50)
	if first.NextCursor != first.Items[49].ID {
		t.Fatal("incorrect cursor")
	}
	second := load(fmt.Sprintf("?before=%d", first.NextCursor), 5)
	if second.NextCursor != 0 || second.Items[0].ID >= first.NextCursor {
		t.Fatal("page overlapped or missed last entry")
	}
	if load("?q=edGe-2&state=expiring", 1).Items[0].Name != "Edge-2" || load("?state=revoked", 1).Items[0].Name != "Edge-4" || load("?state=attention", 1).Items[0].Name != "Edge-3" {
		t.Fatal("wrong filter")
	}
	load("?q=%25", 0)
	for _, q := range []string{"?state=bad", "?q=x&q=y", "?q=%00", "?state=revoked&unknown=true"} {
		identityHTTPRequest(t, f.handler, "GET", base+q, "", f.cookie, "", 400)
	}
}
