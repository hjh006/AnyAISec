package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/datasafety"
)

func TestEventSourceProjectionIsPrivateAndReplayable(t *testing.T) {
	const marker = "canary-customer"
	now := time.Now().UTC().Truncate(time.Microsecond)
	t.Setenv("SCARLET_EVENT_CONTEXT_KEY_HEX", "")
	t.Setenv("SCARLET_EVENT_CONTEXT_SCOPE", "")
	t.Setenv("SCARLET_OPERATIONS_TOKEN", "spr_"+strings.Repeat("A", 43))
	key, scope := eventPrivacyKey()
	sent := store.SecurityEventInput{
		EventID: marker + "@example.invalid", Rule: marker + ".rule", Service: marker + " API", ObservedAt: now,
		Method: "GET", Route: "/" + marker + "/{item}", Outcome: "observed", Category: "config", Severity: "low", Count: 1, WindowSeconds: 1, AssetID: 17,
		DataContext: &datasafety.Context{Kind: "ai", Channel: "ai_prompt", Operation: "upload", Enforcement: "blocked", Capture: "complete", Categories: []string{"email"}, DestinationDomain: marker + ".example"},
	}
	event, err := store.ProjectExternalEvent(sent, key, scope, now)
	if err != nil {
		t.Fatal(err)
	}
	check := func(e store.SecurityEventInput) string {
		t.Helper()
		raw, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if strings.Contains(check(event), marker) || event.AssetID != 17 || event.DataContext.Categories[0] != "email" || event.Method != "GET" || event.Count != 1 {
		t.Fatal("incorrect privacy projection")
	}
	replay, err := store.ProjectExternalEvent(event, nil, "", now)
	if err != nil || check(event) != check(replay) {
		t.Fatal("projected input was changed by the receiver")
	}
	other, err := store.ProjectExternalEvent(sent, key, "different-source", now)
	if err != nil || other.EventID == event.EventID || other.Rule == event.Rule || other.Service == event.Service || other.Route == event.Route || other.DataContext.DestinationDomain == event.DataContext.DestinationDomain {
		t.Fatal("references shared across sources")
	}
	if _, err := store.ProjectExternalEvent(sent, nil, "", now); err == nil {
		t.Fatal("unconfigured source disclosed labels")
	}
	clear := sent
	clear.EventID += ".clear"
	clear.Count = 0
	clear.Outcome = "cleared"
	clear.Route = "/" + marker + "/{id}"
	c, err := store.ProjectExternalEvent(clear, key, scope, now)
	if err != nil || c.EventID == event.EventID || c.Rule != event.Rule || c.Route != event.Route || c.DataContext.DestinationDomain != event.DataContext.DestinationDomain {
		t.Fatal("clear lost scope binding")
	}
	sent.Route = "/" + marker + "?body=" + marker
	if _, err := store.ProjectExternalEvent(sent, key, scope, now); err == nil {
		t.Fatal("non-template route passed validation")
	}
}

func TestNativeEventAndHostReceiptReferences(t *testing.T) {
	key := store.EventCredentialKey("spr_" + strings.Repeat("A", 43))
	now := time.Now().UTC().Truncate(time.Microsecond)
	protected := store.SecurityEventInput{EventID: "1794404100.42", Rule: "wazuh:scarlet.public_export.v1", Service: "Scarlet Wazuh Export", Method: "GET", Route: "/api/export", ObservedAt: now, Category: "config", Severity: "low", Outcome: "observed", Count: 1, WindowSeconds: 3}
	unchanged, err := store.ProjectExternalEvent(protected, nil, "", now)
	if err != nil || unchanged != protected {
		t.Fatal("installed Wazuh mapping lost its native scope")
	}
	raw := strings.NewReplacer("safe-upatch", "canary-private-patch", "CVE-2026-1234", "canary-private-advisory").Replace(hostFleetTestExposure)
	host, err := projectHostFleet([]byte(`{"node":` + hostFleetTestNode + `,"exposures":[` + raw + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SCARLET_EVENT_CONTEXT_KEY_HEX", strings.Repeat("ab", 32))
	t.Setenv("SCARLET_EVENT_CONTEXT_SCOPE", "demo-source")
	body, err := externalHostReport(host)
	if err != nil || strings.Contains(string(body), "canary-private") || !strings.Contains(string(body), "patch-ref-") || !strings.Contains(string(body), "advisory-ref:") {
		t.Fatal("unsafe host identifier projection")
	}
	a, p, err := store.ProjectHostReferences("CVE-2026-1234", "", key, "source")
	if err != nil || a != "CVE-2026-1234" || p != "" {
		t.Fatal("lost public advisory relationship")
	}
}
