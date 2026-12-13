package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestEventWatchPreflightAndResultBoundaries(t *testing.T) {
	var authorized atomic.Bool
	var posts, beats, blocked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case agentpoll.PreflightPath:
			var q agentpoll.PreflightRequest
			if !authorized.Load() || json.NewDecoder(r.Body).Decode(&q) != nil || q.Channel != "security_events" {
				w.WriteHeader(401)
				return
			}
			w.Header().Set(agentpoll.PreflightHeader, "v1."+q.Nonce)
			w.WriteHeader(204)
		case agentpoll.HeartbeatPath:
			var h agentpoll.ListenerHeartbeat
			if json.NewDecoder(r.Body).Decode(&h) != nil || h.Channel != "security_events" {
				t.Error("heartbeat")
				w.WriteHeader(400)
				return
			}
			beats.Add(1)
			if h.State == "blocked" {
				blocked.Add(1)
			}
			w.WriteHeader(204)
		default:
			posts.Add(1)
			var ev store.SecurityEventInput
			if json.NewDecoder(r.Body).Decode(&ev) != nil || strings.Contains(ev.EventID, "private") {
				t.Error("unexpected event")
				w.WriteHeader(400)
				return
			}
			ev.AssetID = 1
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"event": store.OperationsSecurityEvent{SecurityEventInput: ev, ID: 1, SourceID: 3}, "replayed": false})
		}
	}))
	defer srv.Close()
	var watch eventWatcher
	dir := t.TempDir()
	if e := os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "events")
	poll := func() error { return watch.poll(t.Context(), srv.Client(), srv.URL+"/events", "test-only", path) }
	if err := poll(); err == nil || !strings.Contains(err.Error(), "授权") || beats.Load() != 0 {
		t.Fatal("inactive binding read file or reported state")
	}
	authorized.Store(true)
	if err := poll(); err == nil || blocked.Load() != 1 {
		t.Fatal("missing file marked healthy")
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if e := poll(); e != nil || posts.Load() != 0 || beats.Load() != 2 || blocked.Load() != 1 {
		t.Fatal("empty queue generated an event or failed", e)
	}
	event := store.SecurityEventInput{EventID: "1794404100.42", Rule: "wazuh:scarlet.public_export.v1", Service: "Scarlet Wazuh Export", Method: "GET", Route: "/api/export", ObservedAt: time.Now().UTC().Truncate(time.Microsecond), Category: "config", Severity: "low", Outcome: "observed", Count: 1, WindowSeconds: 3}
	line, _ := json.Marshal(event)
	if e := os.WriteFile(path, append(line, '\n'), 0600); e != nil {
		t.Fatal(e)
	}
	if e := poll(); e != nil || posts.Load() != 1 {
		t.Fatal("verified event missing", e)
	}
	watch = eventWatcher{}
	if e := poll(); e != nil || posts.Load() != 1 {
		t.Fatal("restart repeated event", e)
	}
	event.EventID = "private-contact"
	raw, _ := json.Marshal(event)
	if e := os.WriteFile(path, []byte(string(line)+"\n"+string(raw)+"\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if err := poll(); err == nil || strings.Contains(err.Error(), "private") || posts.Load() != 1 || blocked.Load() != 2 {
		t.Fatal("raw input or duplicate delivered")
	}
}
