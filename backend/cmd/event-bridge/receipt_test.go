package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestDeliveryRequiresBoundReceipt(t *testing.T) {
	at := time.Date(2026, time.December, 12, 3, 1, 0, 123456789, time.FixedZone("fixture", 3600))
	sentEvent := store.SecurityEventInput{EventID: "fixture-1", ObservedAt: at, Category: "config", Rule: "fixture", Severity: "low", Count: 1, WindowSeconds: 60}
	sentFleet := store.HostProtectionSnapshot{NodeRef: strings.Repeat("a", 64), ObservedAt: at, Fleet: store.HostProtectionFleet{Status: "healthy"}}
	storedAt := at.UTC().Truncate(time.Microsecond)
	stored := store.OperationsSecurityEvent{SecurityEventInput: sentEvent, ID: 12, SourceID: 7, Source: "来源 #7"}
	stored.Outcome, stored.AssetID, stored.ObservedAt = "observed", 10, storedAt
	marshal := func(v any) []byte {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	eventResponse := string(marshal(map[string]any{"event": stored, "replayed": false}))
	fleetResponse := string(marshal(map[string]any{"nodeRef": sentFleet.NodeRef, "observedAt": storedAt, "fleetStatus": "healthy", "receivedAt": storedAt.Add(time.Second), "replayed": true}))
	for _, tc := range []struct {
		name     string
		fleet    bool
		status   int
		response string
		ok       bool
	}{
		{"event", false, 200, eventResponse, true},
		{"event-replay", false, 200, strings.Replace(eventResponse, `"replayed":false`, `"replayed":true`, 1), true},
		{"event-html", false, 200, "<html>unrelated-receiver</html>", false},
		{"empty-success", false, 204, "", false},
		{"event-wrong-id", false, 200, strings.Replace(eventResponse, "fixture-1", "fixture-2", 1), false},
		{"event-wrong-count", false, 200, strings.Replace(eventResponse, `"count":1`, `"count":2`, 1), false},
		{"event-missing-replay", false, 200, strings.Replace(eventResponse, `,"replayed":false`, "", 1), false},
		{"event-ambiguous", false, 200, strings.Replace(eventResponse, `"count":1`, `"Count":2,"count":1`, 1), false},
		{"fleet", true, 200, fleetResponse, true},
		{"fleet-old-unbound", true, 200, string(marshal(map[string]any{"receivedAt": storedAt, "replayed": true})), false},
		{"fleet-wrong-node", true, 200, strings.Replace(fleetResponse, sentFleet.NodeRef, strings.Repeat("b", 64), 1), false},
		{"fleet-wrong-time", true, 200, strings.Replace(fleetResponse, storedAt.Format(time.RFC3339Nano), storedAt.Add(time.Minute).Format(time.RFC3339Nano), 1), false},
		{"fleet-wrong-status", true, 200, strings.Replace(fleetResponse, "healthy", "stale", 1), false},
		{"oversize", true, 200, fleetResponse + strings.Repeat(" ", 32<<10), false},
		{"trailing-value", true, 200, fleetResponse + " {}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, path := marshal(sentEvent), "/api/v1/operations/security-events"
			if tc.fleet {
				body, path = marshal(sentFleet), "/api/v1/operations/host-protection/node-snapshots"
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != path || (r.Header.Get("X-Scarlet-Receipt") == "bound-v1") != tc.fleet {
					t.Error("incorrect receipt request")
				}
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.response))
			}))
			defer server.Close()
			err := deliverSecurityEvent(server.Client(), server.URL+path, "fixture", body)
			if (err == nil) != tc.ok {
				t.Fatalf("incorrect acknowledgement status: %v", err)
			}
			if err != nil && strings.Contains(err.Error(), "unrelated-receiver") {
				t.Fatal("returned private diagnostic")
			}
		})
	}
}
