package aisecurity

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/workloadidentity"
)

// Preserve an independent compatibility check for ordinary bearer credentials.
func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Exercise the actual gateway, fallback chain, inner runtime, cache and output
// recheck. The HTTP integration test also verifies a real client TLS handshake.
func TestGatewayWorkloadPossessionSurvivesCacheAndRechecks(t *testing.T) {
	leaf := &x509.Certificate{Raw: []byte("test-leaf"), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Minute)}
	channel := &tls.ConnectionState{HandshakeComplete: true, PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf}}}
	token := "sgw_" + strings.Repeat("a", 64) + workloadidentity.BoundSuffix
	binding := workloadidentity.CredentialDigest(token, channel)
	var hits, admissions atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		io.WriteString(w, `{"object":"chat.completion","model":"enterprise","choices":[{"index":0,"message":{"role":"assistant","content":"bound-message"},"finish_reason":"stop"}]}`)
	}))
	defer up.Close()
	c := fixture()
	c.Models[0].ResponseFormat = "openai_chat"
	runtime, _ := runtimeFixture(t, func(context.Context) (Config, error) { return c, nil }, up.URL, nil, nil)
	opts := runtime.(*runtimeHandler).options
	opts.Cache = &testModelCache{data: map[ModelCacheScope][]byte{}}
	opts.Authenticate = func(_ context.Context, hash string) (Identity, error) {
		if hash != binding || binding == "" {
			return Identity{}, errors.New("wrong certificate")
		}
		return Identity{ApplicationID: "app", PrincipalID: "alice"}, nil
	}
	gateway, err := NewGateway(GatewayOptions{Runtime: opts, BeforeExecute: func(_ context.Context, a GatewayAuthorization) error {
		admissions.Add(1)
		if a.TokenHash != binding {
			return errors.New("wrong admission identity")
		}
		return nil
	}, FallbackModels: func(ctx context.Context, _ string) ([]string, error) {
		if ctx.Value(gatewayCredentialHashKey{}) != binding {
			return nil, errors.New("wrong route identity")
		}
		return nil, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	send := func(state *tls.ConnectionState, id string, status int) {
		t.Helper()
		r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"enterprise","messages":[{"role":"user","content":"request"}]}`))
		r.TLS = state
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Idempotency-Key", id)
		w := httptest.NewRecorder()
		gateway.ServeHTTP(w, r)
		if w.Code != status || strings.Contains(w.Body.String(), "bound-message") != (status == 200) {
			t.Fatal("unexpected protected response", w.Code)
		}
	}
	send(channel, "cache-valid-proof-001", 200)
	send(nil, "cache-absent-proof-002", 401)
	send(channel, "cache-valid-proof-003", 200)
	if hits.Load() != 1 || admissions.Load() != 1 {
		t.Fatal("expected a single authenticated provider call")
	}
}
