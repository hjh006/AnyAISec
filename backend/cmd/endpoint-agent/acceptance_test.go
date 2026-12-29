package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/endpointguard"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/datasafety"
)

func TestEndpointFixtureFinalAuthorization(t *testing.T) {
	for _, channel := range []string{"usb", "print", "clipboard"} {
		for _, state := range []string{"valid", "revoked", "expired", "changed", "unavailable", "wrong-event", "empty-response", "email"} {
			t.Run(channel+"/"+state, func(t *testing.T) {
				original := testEndpointPolicy(channel)
				at := time.Now().Add(-time.Minute)
				policy := activePolicy{ID: 1, DeviceRef: original.DeviceRef, Revision: 1, Scope: original.Scope, Channel: channel, Mode: original.Mode, Categories: original.Categories, Digest: original.Digest, ExpiresAt: original.ExpiresAt, ApprovedAt: &at}
				kind := "plain"
				if state == "email" {
					kind = state
				}
				s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.URL.Path {
					case "/api/v1/endpoint/policy":
						b := policyBundle{DeviceRef: policy.DeviceRef, IssuedAt: time.Now(), Policies: []activePolicy{policy}}
						switch state {
						case "revoked":
							b.Policies = nil
						case "expired":
							b.Policies[0].ExpiresAt = b.IssuedAt.Add(-time.Second)
						case "changed":
							b.Policies[0].Mode = "monitor"
						case "unavailable":
							w.WriteHeader(503)
							return
						}
						_ = json.NewEncoder(w).Encode(b)
					case "/api/v1/operations/security-events":
						var ev store.SecurityEventInput
						if json.NewDecoder(r.Body).Decode(&ev) != nil || ev.DataContext == nil || ev.DataContext.Endpoint == nil ||
							ev.DataContext.Endpoint.Fixture != kind || ev.DataContext.Endpoint.OSVersion != "10.0.26100" {
							t.Error("fixture tag lost")
							w.WriteHeader(400)
							return
						}
						if state == "empty-response" {
							w.WriteHeader(204)
							return
						}
						if state == "wrong-event" {
							ev.EventID = "unrelated"
						}
						writeTestEventReceipt(w, ev)
					default:
						t.Error("unexpected endpoint")
						w.WriteHeader(404)
					}
				}))
				defer s.Close()
				dir := t.TempDir()
				root, e := os.OpenRoot(dir)
				if e != nil {
					t.Fatal(e)
				}
				defer root.Close()
				c := &endpointClient{origin: s.URL, key: []byte(strings.Repeat("k", 32)), scope: "test", device: policy.DeviceRef, http: s.Client()}
				actions := 0
				audit := func(f datasafety.Context) error {
					f.Endpoint.Fixture = kind
					f.Endpoint.OSVersion = "10.0.26100"
					if err := deliver(t.Context(), c, root, c.event("test", f)); err != nil {
						return err
					}
					if f.Endpoint.Stage == "observed" {
						return c.confirmAction(t.Context(), policy)
					}
					return nil
				}
				_, err := endpointguard.Run(c.guardPolicy(policy), endpointguard.Identity{DeviceRef: c.device, OperationRef: strings.Repeat("c", 64)}, "txt", acceptanceSample(kind), audit, func([]byte) error { actions++; return nil })
				if state == "valid" {
					if err != nil || actions != 1 {
						t.Fatalf("valid fixture: %v %d", err, actions)
					}
				} else if actions != 0 || (kind == "email" && !errors.Is(err, endpointguard.ErrBlocked)) || (kind == "plain" && !errors.Is(err, endpointguard.ErrAudit)) {
					t.Fatalf("failed admission: %v %d", err, actions)
				}
				files, err := os.ReadDir(dir)
				expected := 0
				if state == "wrong-event" || state == "empty-response" {
					expected = 1
				}
				if err != nil || len(files) != expected {
					t.Fatalf("outbox mismatch: %d, want %d", len(files), expected)
				}
			})
		}
	}
}
