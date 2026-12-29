package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/receipt"
	"github.com/hjh006/scarlet-plume/backend/pkg/aiendpointdiscovery"
)

func TestDiscoveryErrorCodesAreClosedAndSeparate(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want string
	}{
		{errEndpointUnavailable, "unreachable"}, {errDiscoveryReceipt, "receipt"},
		{endpointHTTPError{401}, "credentials"}, {endpointHTTPError{403}, "forbidden"},
		{endpointHTTPError{410}, "incompatible"}, {endpointHTTPError{400}, "invalid"},
		{endpointHTTPError{409}, "conflict"}, {endpointHTTPError{422}, "limit"},
		{endpointHTTPError{503}, "service"}, {endpointHTTPError{429}, "service"}, {endpointHTTPError{302}, "unknown"},
		{errors.New("private configuration and authentication detail"), "setup"},
	} {
		if got := discoveryErrorCode(tt.err); got != tt.want {
			t.Errorf("got %q want %q", got, tt.want)
		}
	}
}

func TestDiscoveryPrivateModelRefsAndPreview(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".codex", "skills", "sensitive-skill")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("private prompt"), 0600); err != nil {
		t.Fatal(err)
	}
	const config = "model='my-private-model'\nmodel_provider='confidential-org'\n[env]\ntoken='private-api-key'"
	if err := os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	local := aiendpointdiscovery.CollectWithOptions(home, aiendpointdiscovery.Options{Assets: true, ModelSettings: true, SkillFingerprints: true})
	// No ambient tool names in test output.
	local.Tools = []string{}
	observe := func(device string) string {
		c, err := newEndpointIdentity(strings.Repeat("12", 32), "scope", device)
		if err != nil {
			t.Fatal(err)
		}
		r, err := c.discoveryResult(local)
		if err != nil || r.ValidateResult() != nil || len(r.Assets.Models) != 1 || local.Assets.Models[0].Ref != "" {
			t.Fatal("invalid projected result", err)
		}
		if r.Assets.Models[0].Family != "unknown" || r.Assets.Models[0].Provider != "unknown" {
			t.Fatal("private labels not suppressed")
		}
		return r.Assets.Models[0].Ref
	}
	id := observe("one")
	if id != observe("one") || id == observe("two") {
		t.Fatal("wrong model reference scope")
	}
	preview := func() string {
		var w bytes.Buffer
		if err := previewDiscovery(&w, local); err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{home, "deviceRef", "observedAt", "my-private-model", "sensitive-skill", "confidential-org", "private-api-key", local.Skills[0].MarkerDigest, id} {
			if strings.Contains(w.String(), forbidden) {
				t.Fatal("preview exposed local or stable identifiers")
			}
		}
		var result struct {
			Preview bool
			Version int
			Assets  aiendpointdiscovery.Assets
		}
		if json.Unmarshal(w.Bytes(), &result) != nil || !result.Preview || result.Version != 0 || len(result.Assets.Models) != 1 {
			t.Fatal("invalid preview")
		}
		return result.Assets.Models[0].Ref
	}
	first, second := preview(), preview()
	if first == second {
		t.Fatal("preview identities are linkable")
	}
}

func TestDiscoveryRetriesBoundWithoutRescanning(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		tries  int
		ok     bool
	}{
		{"temporary network", 0, 3, true}, {"limited", 429, 3, true}, {"unavailable", 503, 3, false}, {"unauthorized", 401, 1, false}, {"bad request", 400, 1, false}, {"conflict", 409, 1, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, err := newEndpointClientValues("https://example.invalid", false, "token", strings.Repeat("aa", 32), "test", "one", "")
			if err != nil {
				t.Fatal(err)
			}
			r, err := c.discoveryResult(aiendpointdiscovery.Report{OS: "linux", ProcessScan: "complete"})
			if err != nil {
				t.Fatal(err)
			}
			want, _ := json.Marshal(r)
			challenges := map[string]bool{}
			c.http.Transport = discoveryTransport(func(req *http.Request) (*http.Response, error) {
				body, _ := io.ReadAll(req.Body)
				nonce := req.Header.Get(receipt.GatewayNonceHeader)
				if challenges[nonce] || len(nonce) != 32 || !bytes.Equal(body, want) {
					t.Fatal("observation changed or nonce reused")
				}
				challenges[nonce] = true
				code := tt.status
				var data []byte
				if tt.ok && len(challenges) == 3 {
					code = 200
					data, _ = json.Marshal(aiendpointdiscovery.ResultReceipt{Version: 1, DeviceRef: r.DeviceRef, ObservedAt: r.ObservedAt, ReceivedAt: r.ObservedAt.Add(time.Second), Replayed: true})
				}
				if code == 0 {
					return nil, io.ErrUnexpectedEOF
				}
				headers := http.Header{"Content-Type": []string{"application/json"}}
				headers.Set(receipt.GatewayBindingHeader, receipt.GatewayBinding(nonce, r.DeviceRef))
				return &http.Response{Header: headers, StatusCode: code, Body: io.NopCloser(bytes.NewReader(data))}, nil
			})
			if err = c.deliverDiscovery(t.Context(), r, 0); (err == nil) != tt.ok || len(challenges) != tt.tries {
				t.Fatal("retry budget or result", err, len(challenges))
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if err = c.deliverDiscovery(ctx, r, 0); err != context.Canceled || len(challenges) != tt.tries {
				t.Fatal("ignored cancellation")
			}
		})
	}
}
