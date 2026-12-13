package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/receipt"
	"github.com/hjh006/scarlet-plume/backend/pkg/aiendpointdiscovery"
)

func TestDiscoveryResultScopesPrivateSkillNamesAndMarkers(t *testing.T) {
	client := func(key, scope, device, token string) *endpointClient {
		t.Helper()
		c, err := newEndpointClientValues("https://example.invalid", false, token, key, scope, device, "")
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	fixture := aiendpointdiscovery.Report{OS: "linux", ProcessScan: "complete", Tools: []string{"codex"}, SkillScans: []aiendpointdiscovery.SkillScan{{Runtime: "codex", Status: "complete"}, {Runtime: "agents", Status: "complete"}}}
	key := strings.Repeat("19", 32)
	c := client(key, "scope", "private-device-name", "source-token")
	const name = "customer-private-skill"
	marker := strings.Repeat("a", 64)
	observation := func(c *endpointClient, runtime, name, marker string) aiendpointdiscovery.Skill {
		t.Helper()
		r := fixture
		r.Skills = []aiendpointdiscovery.Skill{{Runtime: runtime, Name: name, MarkerDigest: marker}}
		result, err := c.discoveryResult(r)
		if err != nil || result.ValidateResult() != nil {
			t.Fatal("private projection invalid", err)
		}
		if len(result.Skills) != 1 || !aiendpointdiscovery.ValidSkillRef(result.Skills[0].Name) || result.Skills[0].Name == name || r.Skills[0].Name != name || result.DeviceRef != c.device {
			t.Fatal("private projection retained local names or modified original observation")
		}
		return result.Skills[0]
	}
	first := observation(c, "codex", name, marker)
	if first.MarkerDigest == marker || len(first.MarkerDigest) != 64 {
		t.Fatal("raw marker digest was not transformed")
	}
	if again := observation(client(key, "scope", "private-device-name", "rotated-token"), "codex", name, marker); again != first {
		t.Fatal("source token rotation changed the result identity")
	}
	for _, alternate := range []aiendpointdiscovery.Skill{
		observation(client(key, "scope", "other-device", "source-token"), "codex", name, marker),
		observation(client(key, "other-scope", "private-device-name", "source-token"), "codex", name, marker),
		observation(client(strings.Repeat("20", 32), "scope", "private-device-name", "source-token"), "codex", name, marker),
		observation(c, "agents", name, marker), observation(c, "codex", "other-local-name", marker),
		observation(c, "codex", first.Name, marker),
	} {
		if alternate.Name == first.Name || alternate.MarkerDigest == first.MarkerDigest {
			t.Fatal("distinct inputs shared a result reference")
		}
	}
	changed := observation(c, "codex", name, strings.Repeat("b", 64))
	if changed.Name != first.Name || changed.MarkerDigest == first.MarkerDigest || observation(c, "codex", name, "").MarkerDigest != "" {
		t.Fatal("marker opt-in or version tracking failed")
	}
	raw := fixture
	raw.DeviceRef = c.device
	raw.ObservedAt = time.Now()
	raw.Skills = []aiendpointdiscovery.Skill{{Runtime: "codex", Name: name}}
	if raw.Validate() != nil || raw.ValidateResult() == nil {
		t.Fatal("raw local identity accepted as a wire result")
	}
}

type discoveryTransport func(*http.Request) (*http.Response, error)

func (f discoveryTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReportDiscoveryRequiresBoundResultReceipt(t *testing.T) {
	c, err := newEndpointClientValues("https://example.invalid", false, "token", strings.Repeat("ab", 32), "scope", "device", "")
	if err != nil {
		t.Fatal(err)
	}
	report, err := c.discoveryResult(aiendpointdiscovery.Report{OS: "linux", ProcessScan: "complete"})
	if err != nil {
		t.Fatal(err)
	}
	got := aiendpointdiscovery.ResultReceipt{Version: 1, DeviceRef: c.device, ObservedAt: report.ObservedAt, ReceivedAt: report.ObservedAt.Add(time.Second), Replayed: true}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, body string
		valid      bool
	}{
		{"initial", strings.Replace(string(raw), `"replayed":true`, `"replayed":false`, 1), true},
		{"replay", string(raw), true},
		{"empty", "", false}, {"other device", strings.Replace(string(raw), c.device, strings.Repeat("e", 64), 1), false},
		{"other time", strings.Replace(string(raw), report.ObservedAt.Format(time.RFC3339Nano), time.Time{}.Format(time.RFC3339Nano), 1), false},
		{"missing replay", strings.Replace(string(raw), `,"replayed":true`, "", 1), false},
		{"null replay", strings.Replace(string(raw), `"replayed":true`, `"replayed":null`, 1), false},
		{"duplicate", strings.Replace(string(raw), `"version":1`, `"version":2,"version":1`, 1), false},
		{"wrong case", strings.Replace(string(raw), "observedAt", "ObservedAt", 1), false},
		{"extra field", strings.Replace(string(raw), `"version":1`, `"extra":true,"version":1`, 1), false},
		{"second object", string(raw) + "{}", false}, {"oversize", string(raw) + strings.Repeat(" ", 1200), false}, {"login", "<html>ok</html>", false},
		{"wrong binding", string(raw), false}, {"unrelated status", string(raw), false}, {"wrong type", string(raw), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c.http.Transport = discoveryTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method != "POST" || r.URL.Path != "/api/v1/endpoint/ai-discovery/results" || r.Header.Get("Authorization") != "Bearer token" {
					t.Fatal("unbound transport request")
				}
				if nonce := r.Header.Get(receipt.GatewayNonceHeader); len(nonce) != 32 {
					t.Fatal("missing receipt challenge")
				}
				h := http.Header{"Content-Type": []string{"application/json"}}
				h.Set(receipt.GatewayBindingHeader, receipt.GatewayBinding(r.Header.Get(receipt.GatewayNonceHeader), c.device))
				code := 200
				switch tt.name {
				case "wrong binding":
					h.Set(receipt.GatewayBindingHeader, "old."+c.device)
				case "unrelated status":
					code = 201
				case "wrong type":
					h.Set("Content-Type", "text/html")
				}
				return &http.Response{StatusCode: code, Header: h, Body: io.NopCloser(bytes.NewBufferString(tt.body))}, nil
			})
			if err := c.reportDiscovery(context.Background(), report); (err == nil) != tt.valid {
				t.Fatalf("accepted=%t want=%t", err == nil, tt.valid)
			}
		})
	}
}
