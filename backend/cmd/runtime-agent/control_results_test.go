package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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
