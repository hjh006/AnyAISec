package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestRuntimeBaselineRequiresExplicitUnambiguousDecisions(t *testing.T) {
	const operation = `{"method":"GET","routeRef":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","deprecated":false}`
	body := `{"keyRef":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","complete":true,"operations":[` + operation + `]}`
	got, err := decodeRuntimeBaseline([]byte(body))
	if err != nil || got.KeyRef != strings.Repeat("a", 32) || !got.Complete || len(got.Operations) != 1 || got.Operations[0].Deprecated {
		t.Fatal("complete projection rejected", err)
	}
	for _, bad := range []string{
		strings.Replace(body, `,"deprecated":false`, "", 1),
		strings.Replace(body, `"deprecated":false`, `"deprecated":null`, 1),
		strings.Replace(body, `"deprecated":false`, `"deprecated":"false"`, 1),
		strings.Replace(body, `"deprecated":false`, `"deprecated":true,"deprecated":false`, 1),
		strings.Replace(body, `"operations"`, `"Operations"`, 1),
		strings.Replace(body, `"method":`, `"path":"/synthetic-private","method":`, 1),
		body + body,
	} {
		if _, err := decodeRuntimeBaseline([]byte(bad)); err == nil {
			t.Error("accepted an incomplete or ambiguous approval")
		}
	}
}

func TestRuntimeBaselineOwnerEnrollmentAndRetirementHTTP(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	token := runtimesecurity.SourceTokenPrefix + strings.Repeat("C", 43)
	source, err := f.repo.CreateRuntimeSource(t.Context(), f.ws.ID, f.owner.ID, "Synthetic gateway", "synthetic-test", "gateway", sessionHash(token))
	if err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/v1/workspaces/%s/api-security/runtime/sources/%d/contract", f.ws.Slug, source.ID)
	first := path + "?expectedRevision=0"
	body := `{"keyRef":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","complete":true,"operations":[{"method":"GET","routeRef":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","deprecated":false}]}`
	call := func(method, p, b string, c *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		return identityHTTPRequest(t, f.handler, method, p, b, c, "", status)
	}
	call("GET", path, "", f.cookie, 404)
	call("GET", path, "", f.viewerCookie, 403)
	call("PUT", first, body, f.viewerCookie, 403)
	r := httptest.NewRequest("PUT", first, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "https://app.example.invalid")
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("source token could manage a contract: %d", w.Code)
	}
	for _, q := range []string{"", "?expectedRevision=", "?expectedRevision=-1", "?expectedRevision=0&expectedRevision=0", "?expectedRevision=0&unknown=1"} {
		call("PUT", path+q, body, f.cookie, 400)
	}
	call("PUT", first, strings.Replace(body, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "/synthetic-private", 1), f.cookie, 400)
	call("PUT", first, strings.Replace(body, `"complete":true`, `"complete":false`, 1), f.cookie, 400)
	call("PUT", first, `{"openapi":"3.1.0","paths":{"/synthetic-private":{}}}`, f.cookie, 400)
	call("PUT", first, strings.Repeat(" ", (128<<10)+1), f.cookie, 413)
	check := func(w *httptest.ResponseRecorder, revision int64, active bool) {
		t.Helper()
		var saved store.RuntimeRouteBaselineRecord
		if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil || saved.SourceID != source.ID || saved.Revision != revision || saved.Active != active {
			t.Fatal("wrong approved source/revision/state", err)
		}
	}
	check(call("PUT", first, body, f.cookie, 200), 1, true)
	check(call("PUT", first, body, f.cookie, 200), 1, true)
	check(call("GET", path, "", f.cookie, 200), 1, true)
	changed := strings.Replace(body, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "cccccccccccccccccccccccccccccccc", 1)
	call("PUT", first, changed, f.cookie, 409)
	check(call("PUT", path+"?expectedRevision=1", changed, f.cookie, 200), 2, true)
	call("PUT", first, body, f.cookie, 409)
	call("DELETE", path+"?expectedRevision=2", `{"note":"private"}`, f.cookie, 400)
	check(call("DELETE", path+"?expectedRevision=2", "", f.cookie, 200), 3, false)
	check(call("DELETE", path+"?expectedRevision=2", "", f.cookie, 200), 3, false)
	check(call("GET", path, "", f.cookie, 200), 3, false)
	if err := f.repo.RevokeRuntimeSource(t.Context(), f.ws.ID, f.owner.ID, source.ID); err != nil {
		t.Fatal(err)
	}
	call("PUT", path+"?expectedRevision=3", body, f.cookie, 422)
}

func TestLifecycleContractsVersionedOpenAPI(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	ctx := t.Context()
	token := sessionHash("source-" + f.ws.Slug)
	src, e := f.repo.CreateRuntimeSource(ctx, f.ws.ID, f.owner.ID, "test gateway", "synthetic-service", "gateway", token)
	if e != nil {
		t.Fatal(e)
	}
	base := fmt.Sprintf("/api/v1/workspaces/%s/api-security/runtime/sources/%d/contract", f.ws.Slug, src.ID)
	key := []byte(strings.Repeat("R", 32))
	epoch, ref := runtimesecurity.GatewayContractRefs(key, "/private/{id}")
	payload := func(v int) string {
		out := runtimesecurity.GatewayContractResult{Complete: true, KeyRef: epoch, Review: &runtimesecurity.ContractScan{
			Engine: runtimesecurity.ContractEngine, Digest: fmt.Sprintf("%064x", v), VersionRef: fmt.Sprintf("%064x", v+1), Operations: map[string]runtimesecurity.OperationScan{}}}
		other := "PUT"
		if v > 1 {
			other = "POST"
		}
		for _, method := range []string{"GET", other} {
			out.Operations = append(out.Operations, runtimesecurity.GatewayContractOperation{Method: method, RouteRef: ref})
			op := runtimesecurity.OperationScan{Digest: fmt.Sprintf("%064x", v+9), Auth: "required", Rules: []string{}}
			if method == "GET" && v == 2 {
				op.Auth = "anonymous"
				op.Sensitive = 1
				op.Rules = []string{"sensitive_response_auth"}
			}
			out.Review.Operations[method+":"+ref] = op
		}
		raw, _ := json.Marshal(out)
		return string(raw)
	}
	get := func(q string) store.ContractHistory {
		t.Helper()
		w := identityHTTPRequest(t, f.handler, "GET", base+"/history"+q, "", f.cookie, "", 200)
		return contractDecode[store.ContractHistory](t, w)
	}
	put := func(rev int, body string, status int) {
		t.Helper()
		identityHTTPRequest(t, f.handler, "PUT", fmt.Sprintf("%s?expectedRevision=%d", base, rev), body, f.cookie, "", status)
	}
	identityHTTPRequest(t, f.handler, "GET", base+"/history", "", nil, "", 401)
	identityHTTPRequest(t, f.handler, "GET", base+"/history", "", f.viewerCookie, "", 403)
	put(0, strings.Replace(payload(1), "required", "untrusted-identifier", 1), 400)
	put(0, strings.Replace(payload(1), `"auth"`, `"raw":"private","auth"`, 1), 400)
	put(0, payload(1), 200)
	if first := get(""); first.Comparison != "first" || first.Revision != 1 {
		t.Fatal(first.Comparison)
	}
	send := func(n int) {
		t.Helper()
		var at time.Time
		if err := f.pool.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&at); err != nil {
			t.Fatal(err)
		}
		_, err := f.repo.DeliverRuntimeBatch(ctx, "gateway", token, fmt.Sprintf("%064x", n), []runtimesecurity.Observation{{Method: "GET", Route: runtimesecurity.GatewayRouteResult(key, "/private/{id}"), GatewayRouteVerified: true, GatewayKeyRef: epoch, GatewayContractRouteRef: ref, GatewayEventID: fmt.Sprintf("%032x", n), Status: 200, ObservedAt: at}})
		if err != nil {
			t.Fatal(err)
		}
	}
	// Use the source clock for observations after registration.
	send(100)
	if get("").Operations[0].SeenAt == nil {
		t.Fatal("current evidence missing")
	}
	put(1, payload(2), 200)
	put(1, payload(2), 200)
	put(0, payload(1), 409)
	now := get("")
	if now.Revision != 2 || now.Comparison != "comparable" || len(now.Operations) != 3 || now.Operations[0].Status != "changed" || now.Operations[0].WorkID == 0 || now.Operations[0].SeenAt != nil || now.Operations[1].Status != "added" || now.Operations[2].Status != "removed" {
		t.Fatalf("wrong comparison %+v", now)
	}
	if old := get("?revision=1"); old.Revision != 1 || old.Operations[0].SeenAt != nil {
		t.Fatal("old revision reused active evidence")
	}
	send(101)
	if next := get(""); next.Operations[0].SeenAt == nil || next.Operations[0].WorkID != now.Operations[0].WorkID {
		t.Fatal("link to current observation or work item lost")
	}
	identityHTTPRequest(t, f.handler, "GET", base+"/history?revision=3", "", f.cookie, "", 404)
	identityHTTPRequest(t, f.handler, "GET", base+"/history?revision=01", "", f.cookie, "", 400)
	if contractBinaries() == "" {
		return
	}
	project := func(body string) string {
		t.Helper()
		raw := string(runCustomerTool(t, "result-projector", []string{"SCARLET_OTLP_PRIVACY_KEY=" + string(key)}, []byte(body), true, "-kind", "openapi_contract"))
		for _, s := range []string{"private-company", "/private", "internal-release", "private-address"} {
			if strings.Contains(raw, s) {
				t.Fatal("raw OpenAPI metadata in result")
			}
		}
		return raw
	}
	const first = `{"openapi":"3.1.0","info":{"title":"private-company","version":"internal-release-1"},"paths":{"/private/{id}":{"parameters":[{"name":"id","in":"path","required":true,"schema":{"type":"string"}}],"get":{"responses":{"200":{"description":"ok","content":{"application/json":{"schema":{"type":"object","properties":{"private-address":{"type":"string","format":"uuid"}}}}}}}},"put":{"responses":{"204":{"description":"ok"}}}}}}`
	second := strings.NewReplacer("internal-release-1", "internal-release-2", `"put"`, `"post"`, `"uuid"`, `"email"`).Replace(first)
	put(2, project(first), 200)
	put(3, project(second), 200)
	final := get("")
	if final.Revision != 4 || final.Comparison != "comparable" || len(final.Operations) != 3 || final.Operations[0].Status != "changed" || final.Operations[1].Status != "added" || final.Operations[2].Status != "removed" {
		t.Fatal("customer OpenAPI diff lost")
	}
	send(102)
	if get("").Operations[0].SeenAt == nil {
		t.Fatal("customer and gateway route references differ")
	}
}
