package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aiobserve"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestDefenseHTTPIntegration(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	base := "/api/v1/workspaces/" + f.ws.Slug + "/ai-defense"
	workspace := func(verb, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		return identityHTTPRequest(t, f.handler, verb, base+path, body, f.cookie, "", status)
	}
	workspace("GET", "", "", 200)
	workspace("GET", "/cases?origin=gateway&origin=observer", "", 400)
	workspace("GET", "/cases?lane=data&page=0", "", 400)
	workspace("POST", "/observers", `{"name":"ok","mode":"listen","extra":1}`, 400)
	identityHTTPRequest(t, f.handler, "POST", base+"/observers", `{}`, f.viewerCookie, "", 403)
	var src struct {
		Source store.AIObserver `json:"source"`
		Token  string           `json:"token"`
	}
	tokenResponse := workspace("POST", "/observers", `{"name":"agent-run","mode":"listen","requireActivity":true}`, 201)
	if json.Unmarshal(tokenResponse.Body.Bytes(), &src) != nil || src.Token == "" || tokenResponse.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("observer key")
	}
	input := aiobserve.Batch{Version: 1, Events: []aiobserve.Event{{ID: strings.Repeat("e", 32), ObservedMS: time.Now().UnixMilli(), Format: "otlp_trace", Operation: "agent", Provider: "other", Framework: "langgraph", Signal: "injection", Outcome: "observed", Inspection: "metadata"}}}
	post := func(token, payload string, status int, browser bool) {
		t.Helper()
		r := httptest.NewRequest("POST", aiObservationsPath, strings.NewReader(payload))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		nonce := strings.Repeat("7", 32)
		r.Header.Set("X-Scarlet-Observation", nonce)
		if browser {
			r.AddCookie(f.cookie)
		}
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("observer status %d expected %d", w.Code, status)
		}
		if status == 200 {
			var rc aiobserve.Receipt
			if w.Header().Get("X-Scarlet-Observation") != "v1."+nonce || json.Unmarshal(w.Body.Bytes(), &rc) != nil || !input.Verify(rc) {
				t.Fatal("receipt mismatch")
			}
		}
	}
	body := gatewayHTTPJSON(t, input)
	post(src.Token, strings.Replace(body, `"agent"`, `"private-value"`, 1), 400, false)
	post(src.Token, strings.Replace(body, `"version":1`, `"version":1,"prompt":"canary"`, 1), 400, false)
	post(src.Token, body, 403, true)
	post(src.Token, body, 200, false)
	post(src.Token, body, 200, false)
	var page store.DefensePage[store.DefenseObservation]
	if json.Unmarshal(workspace("GET", "/observations?limit=1&facet=risk", "", 200).Body.Bytes(), &page) != nil || len(page.Items) != 1 || page.Items[0].CaseID == 0 {
		t.Fatal("missing case link")
	}
	workspace("GET", "/actions?limit=1&facet=repair", "", 200)
	for _, path := range []string{"/observations?before=-1", "/observations?limit=101", "/observations?facet=operator", "/observations?sourceId=1&sourceId=2", "/actions?facet=metadata", "/actions?sourceId=1"} {
		workspace("GET", path, "", 400)
	}
	var reader struct {
		Reader store.AlertReader `json:"reader"`
		Token  string            `json:"token"`
	}
	if json.Unmarshal(workspace("POST", "/alert-readers", `{"name":"siem","maxPriority":1}`, 201).Body.Bytes(), &reader) != nil || reader.Token == "" {
		t.Fatal("reader")
	}
	post(reader.Token, body, 401, false)
	get := func(token string, status int) []store.AlertCloudEvent {
		t.Helper()
		w := identityHTTPRequest(t, f.handler, "GET", alertPath, "", nil, token, status)
		var items []store.AlertCloudEvent
		if status == 200 && (w.Header().Get("Content-Type") != "application/cloudevents-batch+json" || json.Unmarshal(w.Body.Bytes(), &items) != nil) {
			t.Fatal("cloud envelope")
		}
		return items
	}
	get(src.Token, 401)
	items := get(reader.Token, 200)
	if len(items) != 1 || items[0].Data.Hits != 1 || items[0].Data.Signal != "injection" || len(get(reader.Token, 200)) != 1 {
		t.Fatal(items)
	}
	ack := func(rev int64, want int) {
		t.Helper()
		identityHTTPRequest(t, f.handler, "POST", alertPath+"/ack", fmt.Sprintf(`{"items":[{"caseId":%d,"revision":%d}]}`, items[0].Data.CaseID, rev), nil, reader.Token, want)
	}
	ack(2, 409)
	ack(1, 204)
	ack(1, 204)
	if len(get(reader.Token, 200)) != 0 {
		t.Fatal("repeated confirmed event")
	}
	path := fmt.Sprintf("/cases/%d", items[0].Data.CaseID)
	var detail store.DefenseCaseView
	if json.Unmarshal(workspace("GET", path, "", 200).Body.Bytes(), &detail) != nil || detail.Item.State != "open" {
		t.Fatal("SIEM changed operator state")
	}
	workspace("POST", path+"/actions", `{"revision":1,"action":"acknowledge"}`, 204)
	if v := get(reader.Token, 200); len(v) != 1 || v[0].Data.State != "acknowledged" || v[0].Data.Revision != 2 {
		t.Fatal(v)
	}
	view := workspace("GET", "", "", 200).Body.String()
	for _, secret := range []string{reader.Token, src.Token, sessionHash(src.Token), input.Events[0].ID, "canary"} {
		if strings.Contains(view, secret) {
			t.Fatal("secret in overview")
		}
	}
	workspace("DELETE", fmt.Sprintf("/alert-readers/%d", reader.Reader.ID), "", 204)
	get(reader.Token, 401)
	workspace("DELETE", fmt.Sprintf("/observers/%d", src.Source.ID), "", 204)
	post(src.Token, body, 401, false)
}
