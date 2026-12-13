package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestPreflightVerifiesLocalRulesAndScopesWithoutAClaim(t *testing.T) {
	const marker = "synthetic-local-only"
	t.Setenv("SCARLET_DISCOVERY_RULES", "")
	file := filepath.Join(t.TempDir(), "bindings.json")
	t.Setenv("SCARLET_DISCOVERY_RULES_FILE", file)
	write := func(body string) {
		t.Helper()
		if e := os.WriteFile(file+".tmp", []byte(body), 0600); e != nil {
			t.Fatal(e)
		}
		if e := os.Rename(file+".tmp", file); e != nil {
			t.Fatal(e)
		}
	}
	task := store.DiscoveryRequirements{Revision: 1, Config: collector.DiscoveryConfig{Provider: "mysql", System: "mysql", Database: "approved",
		Rules: []collector.DiscoveryRule{{Key: "customer.test", Version: 1, Kind: "keyword", Target: "metadata", Category: "business"}}}}
	a := localDiscovery{provider: "mysql", database: "approved", scopes: []string{"approved"}}
	p := platformClient{endpoint: "https://example.invalid", token: "local-synthetic-token",
		client: &http.Client{Transport: responseTransport(func(r *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(r.Body)
			if err != nil || string(body) != "{}" || r.Method != "POST" || r.URL.RequestURI() != discoveryResultsPath+"/preflight" || r.Header.Get("Authorization") != "Bearer local-synthetic-token" {
				t.Fatal("preflight sent material or requested a job")
			}
			b, _ := json.Marshal(task)
			return reply(http.StatusOK, string(b)), nil
		})}}
	check := func(ok bool) {
		t.Helper()
		n, err := p.preflight(t.Context(), &a)
		if ok && (err != nil || n != 1) || !ok && (err == nil || n != 0 || strings.Contains(err.Error(), marker) || strings.Contains(err.Error(), file)) {
			t.Fatalf("unexpected preflight outcome %v %d", ok, n)
		}
	}
	check(false)
	for _, raw := range []string{"null", "{}", `{"customer.test@2":{"expression":"synthetic-local-only"}}`,
		`{"customer.test@1":{"expression":"synthetic-local-only","Expression":"second"}}`,
		`{"customer.test@1":{"expression":"synthetic-local-only","dictionary":["one"]}}`,
		`{"customer.test@1":{"expression":"synthetic-local-only","raw":"marker"}}`,
		`{"customer.test@1":{"expression":"synthetic-local-only"}}{}`,
	} {
		write(raw)
		check(false)
	}
	const valid = `{"customer.test@1":{"expression":"synthetic-local-only"}}`
	write(valid)
	check(true)
	a.privateOnly = true
	check(false)
	a.privateOnly = false
	task.Config.System = "tidb"
	check(false)
	task.Config.System = "mysql"
	task.Config.Rules[0].Expression = marker
	check(false)
	task.Config.Rules[0].Expression = ""
	t.Setenv("SCARLET_DISCOVERY_RULES", valid)
	check(false)
	t.Setenv("SCARLET_DISCOVERY_RULES", "")
	task.Config.Rules[0].Version++
	check(false)
	write(strings.Replace(valid, "@1", "@2", 1))
	check(true)
	write(strings.Repeat("x", collector.MaxLocalRuleBytes+1))
	check(false)
}
