package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestRuntimeGatewayResultsDoNotAdmitRawRoute(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	token := runtimesecurity.SourceTokenPrefix + strings.Repeat("A", 43)
	source, e := f.repo.CreateRuntimeSource(t.Context(), f.ws.ID, f.owner.ID, "Gateway", "service", "gateway", sessionHash(token))
	if e != nil {
		t.Fatal(e)
	}
	const rawRoute = "/customer-contract/{customer_id}"
	const rawID = "f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0"
	wire, e := json.Marshal([]map[string]any{{"eventId": rawID, "route": rawRoute, "status": 200, "observedAt": time.Now().UTC(), "method": "GET"}})
	if e != nil {
		t.Fatal(e)
	}
	post := func(path string, body []byte, origins ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(body)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		for _, o := range origins {
			r.Header.Add("Origin", o)
		}
		out := httptest.NewRecorder()
		f.handler.ServeHTTP(out, r)
		return out
	}
	const legacy = "/api/v1/runtime/gateway"
	const results = "/api/v1/runtime/gateway/results"
	if r := post(legacy, wire); r.Code != 410 {
		var accepted bool
		if e = f.pool.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM plume.runtime_security_routes WHERE source_id=$1 AND route=$2)`, source.ID, rawRoute).Scan(&accepted); e != nil {
			t.Fatal(e)
		}
		t.Fatalf("legacy gateway returned %d; raw route persisted=%v", r.Code, accepted)
	}
	if r := post(results, wire); r.Code != 400 {
		t.Fatalf("raw result accepted: %d", r.Code)
	}
	projected, e := runtimesecurity.ProjectGateway(wire, []byte(strings.Repeat("q", 32)))
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(string(projected), "customer") || strings.Contains(string(projected), rawID) {
		t.Fatal("private template or event identifier remained in customer projection")
	}
	for i := 0; i < 2; i++ {
		r := post(results, projected)
		var receipt store.RuntimeReceipt
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &receipt) != nil || receipt.Accepted != 1 || receipt.Replayed != (i != 0) {
			t.Fatalf("unexpected receipt %d", r.Code)
		}
	}
	for _, origin := range []string{"https://app.example.invalid", "https://browser.example.invalid"} {
		if r := post(results, projected, origin); r.Code != 403 {
			t.Fatal("browser origin accepted")
		}
	}
	changed := bytes.Replace(projected, []byte(`"status":200`), []byte(`"status":201`), 1)
	if r := post(results, changed); r.Code != 409 {
		t.Fatalf("changed facts under reused event set accepted %d", r.Code)
	}
	// A safe v1 gateway-log receipt used the very same keyed event and route.
	// The version-specific HTTP request bytes differed, but normalized identity
	// still matches within the same source and event set.
	var oldProjected []map[string]any
	if json.Unmarshal(projected, &oldProjected) != nil {
		t.Fatal("invalid projection")
	}
	k := oldProjected[0]
	k["eventId"] = k["eventRef"]
	delete(k, "eventRef")
	delete(k, "keyRef")
	delete(k, "contractRouteRef")
	k["route"] = "/route-" + k["routeRef"].(string)
	delete(k, "routeRef")
	old, e := json.Marshal(oldProjected)
	if e != nil {
		t.Fatal(e)
	}
	oldEvents, e := runtimesecurity.ParseGateway(old)
	if e != nil {
		t.Fatal(e)
	}
	otherToken := runtimesecurity.SourceTokenPrefix + strings.Repeat("B", 42) + "A"
	other, e := f.repo.CreateRuntimeSource(t.Context(), f.ws.ID, f.owner.ID, "Old safe log", "service", "gateway", sessionHash(otherToken))
	if e != nil {
		t.Fatal(e)
	}
	previous, e := f.repo.DeliverRuntimeBatch(t.Context(), "gateway", sessionHash(otherToken), sessionHash(string(old)), oldEvents)
	if e != nil || previous.Accepted != 1 || previous.Replayed {
		t.Fatalf("invalid prior safe receipt: %v", e)
	}
	token = otherToken
	r := post(results, projected)
	var confirmed store.RuntimeReceipt
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &confirmed) != nil || !confirmed.Replayed || confirmed.Accepted != 1 {
		t.Fatal("old safe log result was not replayed")
	}
	var requests int
	if e = f.pool.QueryRow(t.Context(), `SELECT requests FROM plume.runtime_security_routes WHERE source_id=$1`, other.ID).Scan(&requests); e != nil || requests != 1 {
		t.Fatal("old safe log receipt counted twice", e)
	}
	var permitted int
	if e = f.pool.QueryRow(t.Context(), `SELECT count(*) FROM plume.runtime_security_routes WHERE source_id=$1 AND route ~ '^/route-[0-9a-f]{32}$'`, source.ID).Scan(&permitted); e != nil || permitted != 1 {
		t.Fatal("result was not retained under a single opaque route", e)
	}
}
