package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
)

func TestControlAcceptsOnlyLocallyBoundResultAndSupportsLegacyAndRollback(t *testing.T) {
	const pattern = "/private-customer/{customer_id}"
	key := []byte(strings.Repeat("k", 32))
	command := runtimeControlCommand{ID: 1, Revision: 1, Status: "approved", Phase: "apply", ExpiresAt: time.Now().Add(time.Hour)}
	command.Spec.Method = http.MethodGet
	command.Spec.Route = runtimesecurity.GatewayRouteResult(key, pattern)
	var receipts []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []runtimeControlCommand{command}})
			return
		}
		body, e := io.ReadAll(r.Body)
		if e != nil {
			t.Error(e)
			return
		}
		if strings.Contains(string(body), "customer") {
			t.Error("control receipt copied its private route")
		}
		receipts = append(receipts, string(body))
		_, _ = io.WriteString(w, `{"accepted":true}`)
	}))
	defer server.Close()
	telemetry := newObserver(server.URL, "token", key)
	controls, err := newRuntimeControls(server.URL, "token", true, testRoutes(t, pattern, "/another"), telemetry)
	if err != nil {
		t.Fatal(err)
	}
	handler := controls.wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(201); _, _ = io.WriteString(w, r.URL.Path) }))
	call := func(method, path string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		if w.Code != want || want == 201 && w.Body.String() != path {
			t.Fatalf("unexpected proxy response %d", w.Code)
		}
	}
	for _, route := range []string{command.Spec.Route, "/private-customer/{legacy_parameter}"} {
		command.Spec.Route = route
		command.Phase, command.Status = "apply", "approved"
		command.Revision++
		if err = controls.refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
		call("GET", "/private-customer/42", 403)
		call("POST", "/private-customer/42", 201)
		call("GET", "/another", 201)
		command.Phase, command.Status = "rollback", "rollback_requested"
		command.Revision++
		if err = controls.refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
		call("GET", "/private-customer/42", 201)
	}
	command.Spec.Route = runtimesecurity.GatewayRouteResult([]byte(strings.Repeat("s", 32)), pattern)
	command.Phase, command.Status = "apply", "approved"
	command.Revision++
	if err = controls.refresh(t.Context()); err == nil {
		t.Fatal("unmatched reference applied")
	}
	call("GET", "/private-customer/42", 201)
	if len(receipts) != 4 || !strings.Contains(receipts[0], "route_blocked") || !strings.Contains(receipts[1], "route_released") {
		t.Fatal("unconfirmed scope or control receipt")
	}
}

func TestRuntimeControlServerClockLostAckAndExpiry(t *testing.T) {
	const route = "/reports/{id}"
	issued := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Microsecond)
	cmd := runtimeControlCommand{ID: 55, Revision: 4, Status: "approved", Phase: "apply", IssuedAt: issued, ExpiresAt: issued.Add(time.Minute)}
	cmd.Spec.Method = "GET"
	cmd.Spec.Route = route
	var first string
	var count int
	var invalid, expire bool
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == "GET" {
			if invalid {
				_, _ = io.WriteString(w, "{}")
				return
			}
			x := cmd
			if expire {
				x.IssuedAt = x.ExpiresAt
				x.Revision++
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []runtimeControlCommand{x}})
			return
		}
		count++
		raw, e := io.ReadAll(r.Body)
		var v struct {
			Result struct{ ObservedAt time.Time }
		}
		if e != nil || json.Unmarshal(raw, &v) != nil || v.Result.ObservedAt.Before(issued) || !v.Result.ObservedAt.Before(issued.Add(time.Minute)) {
			t.Error("unanchored receipt")
		}
		if count == 1 {
			first = string(raw)
			_, _ = io.WriteString(w, `{"accepted":false}`)
			return
		}
		if first != string(raw) {
			t.Error("retry changed the receipt")
		}
		_, _ = io.WriteString(w, `{"accepted":true}`)
	}))
	defer server.Close()
	observer := newObserver(server.URL, "test", []byte(strings.Repeat("d", 32)))
	c, e := newRuntimeControls(server.URL, "test", true, testRoutes(t, route), observer)
	if e != nil {
		t.Fatal(e)
	}
	if e = c.refresh(t.Context()); e == nil || len(c.receipts) != 1 || len(c.blocks) != 1 || len(c.confirmed) != 0 {
		t.Fatal("negative acknowledgment")
	}
	if e = c.refresh(t.Context()); e != nil || len(c.confirmed) != 1 || len(c.receipts) != 0 {
		t.Fatal("retry", e)
	}
	mu.Lock()
	invalid = true
	mu.Unlock()
	if e = c.refresh(t.Context()); e == nil || len(c.blocks) != 1 {
		t.Fatal("malformed envelope removed a control")
	}
	mu.Lock()
	invalid = false
	expire = true
	mu.Unlock()
	if e = c.refresh(t.Context()); e != nil || len(c.blocks) != 0 || len(c.receipts) != 0 || len(c.confirmed) != 0 {
		t.Fatal("expired control still applied", e)
	}
	mu.Lock()
	defer mu.Unlock()
	if count != 2 {
		t.Fatalf("unexpected apply confirmations: %d", count)
	}
}
