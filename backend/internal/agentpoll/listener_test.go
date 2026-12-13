package agentpoll

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestHeartbeatRequiresBoundListenerAndNoRedirect(t *testing.T) {
	var calls, redirected atomic.Int32
	beats := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != HeartbeatPath {
			redirected.Add(1)
			w.WriteHeader(204)
			return
		}
		var h ListenerHeartbeat
		if json.NewDecoder(r.Body).Decode(&h) != nil || h.Channel != "otlp" || h.ObservedAt.IsZero() {
			t.Error("invalid heartbeat")
			w.WriteHeader(400)
			return
		}
		if calls.Add(1) == 1 {
			w.Header().Set("Location", "/other")
			w.WriteHeader(307)
			return
		}
		beats <- h.State
		w.WriteHeader(204)
	}))
	defer srv.Close()
	var l Listener
	blocked, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer blocked.Close()
	if err = l.Serve(t.Context(), &http.Server{Addr: blocked.Addr().String()}, srv.Client(), srv.URL, "fixture", "otlp"); err == nil || calls.Load() != 0 {
		t.Fatal("unbound process reported health")
	}
	if err = l.Beat(t.Context(), srv.Client(), srv.URL, "fixture", "otlp"); err == nil || redirected.Load() != 0 {
		t.Fatal("redirect accepted")
	}
	l.DeliveryFailed()
	if err = l.Beat(t.Context(), srv.Client(), srv.URL, "fixture", "otlp"); err != nil || <-beats != "blocked" {
		t.Fatal("delivery error lost")
	}
	l.Delivered()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := &http.Server{Addr: "127.0.0.1:0"}
	defer server.Close()
	finished := make(chan error, 1)
	go func() { finished <- l.Serve(ctx, server, srv.Client(), srv.URL, "fixture", "otlp") }()
	select {
	case state := <-beats:
		if state != "listening" {
			t.Fatal("not ready")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing health")
	}
	if err = server.Close(); err != nil {
		t.Fatal(err)
	}
	if err = <-finished; err != http.ErrServerClosed {
		t.Fatal("listener not stopped", err)
	}
}
