package agentpoll

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPreflightRequiresFreshPlatformConfirmation(t *testing.T) {
	scope := Scope{Channel: "application"}
	nonces := map[string]bool{}
	var first string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req PreflightRequest
		if r.Method != "POST" || r.URL.Path != PreflightPath || r.Header.Get("Authorization") != "Bearer test-only" || r.Header.Get("Cache-Control") != "no-store" || json.NewDecoder(r.Body).Decode(&req) != nil || req.Scope != scope || len(req.Nonce) != 32 || nonces[req.Nonce] {
			t.Error("preflight did not use a new nonce and the dedicated endpoint")
			w.WriteHeader(400)
			return
		}
		nonces[req.Nonce] = true
		switch len(nonces) {
		case 1:
			first = req.Nonce
			w.Header().Set(PreflightHeader, "v1."+first)
		case 2:
			w.Header().Set(PreflightHeader, "v1."+first)
		case 3:
			w.Header().Add(PreflightHeader, "v1."+req.Nonce)
			w.Header().Add(PreflightHeader, "v1."+req.Nonce)
		case 4:
			w.Header().Set(PreflightHeader, "v1."+req.Nonce)
			w.Header().Set("Retry-After", "600")
			w.WriteHeader(429)
			return
		case 5:
			w.Header().Set(PreflightHeader, "v1."+req.Nonce)
			w.WriteHeader(200)
			return
		case 6:
			w.Header().Set("Location", "/unexpected")
			w.WriteHeader(307)
			return
		}
		w.WriteHeader(204)
	}))
	defer server.Close()
	client := Client()
	defer client.CloseIdleConnections()
	for i := range 7 {
		e := scope.Preflight(t.Context(), client, server.URL+"/api/v1/application-agent/results", "test-only")
		if (i == 0) != (e == nil) || i == 3 && Delay(time.Minute, 1, e) != 10*time.Minute {
			t.Fatal("unexpected preflight outcome", i, e)
		}
		if e != nil && (strings.Contains(e.Error(), server.URL) || strings.Contains(e.Error(), "test-only")) {
			t.Fatal("credential or URL logged")
		}
	}
}
