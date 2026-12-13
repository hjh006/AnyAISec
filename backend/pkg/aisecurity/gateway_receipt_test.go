package aisecurity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func receiptTestController(t *testing.T, h http.HandlerFunc) *GatewayController {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := NewGatewayController(GatewayControllerOptions{URL: srv.URL, Token: strings.Repeat("x", 32), Catalog: func(context.Context) (Config, error) { return fixture(), nil }, WorkspaceSlug: "fixture", AllowLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestGatewayHeartbeatChecksAcceptedCurrentNodeResponse(t *testing.T) {
	for _, tc := range []struct {
		name, body   string
		bind, accept bool
		status       int
	}{
		{"empty", "", false, false, 204}, {"unrelated", "{}", true, false, 200}, {"rejected", `{"accepted":false}`, true, false, 200},
		{"ambiguous", `{"accepted":false,"accepted":true}`, true, false, 200}, {"stale", `{"accepted":true}`, false, false, 200}, {"current", `{"accepted":true}`, true, true, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := receiptTestController(t, func(w http.ResponseWriter, r *http.Request) {
				var in struct{ ID string }
				if json.NewDecoder(r.Body).Decode(&in) != nil {
					t.Error("invalid heartbeat")
				}
				if tc.bind {
					w.Header().Set("X-Scarlet-Receipt-For", r.Header.Get("X-Scarlet-Receipt-Nonce")+"."+in.ID)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			err := c.Heartbeat(t.Context(), "private-node", "healthy", 0)
			if (err == nil) != tc.accept {
				t.Fatalf("incorrect acknowledgement for %s", tc.name)
			}
		})
	}
}

func TestGatewayRecoveryRetriesOnlyTheProjectedResult(t *testing.T) {
	const eventID = "0123456789abcdef0123456789abcdef"
	var sends atomic.Int32
	var accepted []byte
	c := receiptTestController(t, func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || r.URL.Path != "/api/v1/internal/ai-gateway/results" || bytes.Contains(body, []byte("private-original")) {
			t.Error("unexpected submission")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Scarlet-Receipt-For", r.Header.Get("X-Scarlet-Receipt-Nonce")+"."+eventID)
		if sends.Add(1) == 1 {
			accepted = bytes.Clone(body)
			w.Header().Set("Content-Length", "50")
			io.WriteString(w, `{"id":3`)
			return
		}
		if !bytes.Equal(accepted, body) {
			t.Error("result changed on retry")
		}
		io.WriteString(w, `{"id":3,"replayed":true}`)
	})
	record := AuditRecord{EventID: eventID, RequestID: "private-original", Stage: "decision", ObservedAt: time.Now().UTC(), Decision: Decision{Kind: "model", Outcome: "deny", Code: "policy_denied"}, Execution: Execution{Outcome: "not_attempted"}}
	if err := c.Audit(t.Context(), record); err != nil || sends.Load() != 2 {
		t.Fatalf("result delivery attempts=%d error=%v", sends.Load(), err)
	}
}

func TestGatewayKeepsReservationWhenResultReceiptIsUnrelated(t *testing.T) {
	const eventID = "0123456789abcdef0123456789abcdef"
	c := receiptTestController(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Scarlet-Receipt-For", r.Header.Get("X-Scarlet-Receipt-Nonce")+"."+strings.Repeat("b", 32))
		io.WriteString(w, `{"id":2,"replayed":false}`)
	})
	ctx := context.WithValue(t.Context(), gatewayCallIDKey{}, "call")
	record := AuditRecord{EventID: eventID, Stage: "decision", ObservedAt: time.Now().UTC(), Decision: Decision{Kind: "model", Outcome: "deny", Code: "policy_denied", RequestDigest: strings.Repeat("a", 64)}, Execution: Execution{Outcome: "not_attempted"}}
	c.reservations["call"] = gatewayReservation{ID: strings.Repeat("f", 32), Digest: record.Decision.RequestDigest, WireDigest: strings.Repeat("e", 64)}
	if err := c.Audit(ctx, record); err == nil || c.reservations["call"].ID == "" {
		t.Fatal("an unrelated acknowledgement released the reservation")
	}
}

func TestGatewayResultRetryRespectsRejectionAndReceiverDelay(t *testing.T) {
	for _, tc := range []struct {
		status int
		after  string
		sends  int32
	}{
		{http.StatusConflict, "", 1}, {http.StatusUnauthorized, "", 1}, {http.StatusServiceUnavailable, "600", 1},
		{http.StatusTooManyRequests, "0", 2}, {http.StatusBadGateway, "", 2},
	} {
		var sends atomic.Int32
		c := receiptTestController(t, func(w http.ResponseWriter, r *http.Request) {
			sends.Add(1)
			w.Header().Set("Retry-After", tc.after)
			w.WriteHeader(tc.status)
			io.WriteString(w, "private-receiver-text")
		})
		record := AuditRecord{EventID: strings.Repeat("e", 32), Stage: "decision", ObservedAt: time.Now().UTC(), Decision: Decision{Kind: "model", Outcome: "deny", Code: "policy_denied"}, Execution: Execution{Outcome: "not_attempted"}}
		err := c.Audit(t.Context(), record)
		if err == nil || strings.Contains(err.Error(), "private-receiver-text") || sends.Load() != tc.sends {
			t.Fatalf("status=%d sends=%d", tc.status, sends.Load())
		}
	}
}

func TestGatewayPendingResultsSurviveRestartAndBackpressure(t *testing.T) {
	const eventID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const reservation = "ffffffffffffffffffffffffffffffff"
	var sends atomic.Int32
	var last []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil || bytes.Contains(data, []byte("customer-private")) || r.URL.Path != "/api/v1/internal/ai-gateway/results" {
			t.Error("recovery sent unexpected data")
		}
		if sends.Add(1) == 1 {
			last = data
			w.Header().Set("Retry-After", "300")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if !bytes.Equal(last, data) {
			t.Error("recovery changed the projected result")
		}
		w.Header().Set("X-Scarlet-Receipt-For", r.Header.Get("X-Scarlet-Receipt-Nonce")+"."+eventID)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":15,"replayed":true}`)
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "journal")
	open := func(ws string) *GatewayController {
		c, err := NewGatewayController(GatewayControllerOptions{URL: srv.URL, Token: strings.Repeat("x", 32), WorkspaceSlug: ws, Catalog: func(context.Context) (Config, error) { return fixture(), nil }, AllowLoopback: true, ResultJournal: path})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := open("local")
	ctx := context.WithValue(t.Context(), gatewayCallIDKey{}, "this-call")
	c.resultSlots <- struct{}{}
	c.reservations["this-call"] = gatewayReservation{ID: reservation, Digest: strings.Repeat("c", 64), WireDigest: strings.Repeat("d", 64)}
	rec := AuditRecord{EventID: eventID, Stage: "completed", ObservedAt: time.Now().UTC(), RequestID: "customer-private", Decision: Decision{Kind: "model", Code: "allowed", Outcome: "allow", RequestDigest: strings.Repeat("c", 64)}, Execution: Execution{Attempted: true, Outcome: "succeeded", HTTPStatus: 200}}
	// Even if local audit storage fails after execution, a separately
	// reserved result can be retried. Suppressed output is never marked released.
	c.options.LocalAudit = func(AuditRecord) error { return errPrivateAuditFile }
	rec.Execution.OutputReleased = true
	if err := c.Audit(ctx, rec); !errors.Is(err, errPrivateAuditFile) || c.pending.size() != 1 || sends.Load() != 1 {
		t.Fatal("unavailable receiver lost the pending result")
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	entries, err := filepath.Glob(path + ".results-*/*.json")
	if err != nil || len(entries) != 1 {
		t.Fatal("missing pending record")
	}
	info, err := os.Stat(entries[0])
	if err != nil || info.ModTime().Before(time.Now().Add(295*time.Second)) {
		t.Fatal("receiver delay was not preserved")
	}
	raw, err := os.ReadFile(entries[0])
	var queued ResultEnvelope
	if err != nil || DecodeResultEnvelope(raw, &queued) != nil || queued.Result.Execution.OutputReleased || !bytes.Equal(raw, last) || bytes.Contains(raw, []byte("customer-private")) {
		t.Fatal("queued data differs from the exact projection")
	}
	// Advance the fixture's persisted retry time without sleeping for five minutes.
	next := time.Now().Add(-time.Second)
	if err = os.Chtimes(entries[0], next, next); err != nil {
		t.Fatal(err)
	}
	foreign := open("other")
	if n, err := foreign.RecoverPendingResults(t.Context()); n != 0 || err != nil {
		t.Fatal("replayed a different workspace's result")
	}
	foreign.Close()
	restored := open("local")
	defer restored.Close()
	if n, err := restored.RecoverPendingResults(t.Context()); err != nil || n != 1 || len(restored.resultSlots) != 0 || restored.pending.size() != 0 || sends.Load() != 2 {
		t.Fatalf("recovery count=%d sends=%d err=%v", n, sends.Load(), err)
	}
	if _, err = os.Stat(entries[0]); !os.IsNotExist(err) {
		t.Fatal("confirmed pending file not removed")
	}
}
