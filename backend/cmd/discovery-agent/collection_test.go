package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestAutomaticFileCollectionStaysLocal(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SCARLET_FILE_ROOT", dir)
	t.Setenv("SCARLET_DISCOVERY_PROVIDER", "local_files")
	t.Setenv("SCARLET_DISCOVERY_DATABASE", "approved")
	t.Setenv("SCARLET_DISCOVERY_SERVICE", "")
	t.Setenv("SCARLET_DISCOVERY_ALLOWED_SCOPES", `["inbox"]`)
	t.Setenv("SCARLET_DISCOVERY_RULES", "")
	a := localDiscovery{key: bytes.Repeat([]byte{42}, 32)}
	if a.configure() != nil || a.checkLocal() != nil {
		t.Fatal("local configuration")
	}
	if e := os.Mkdir(filepath.Join(dir, "inbox"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dir, "inbox", "sensitive-name.txt"), []byte("synthetic@example.invalid"), 0600); e != nil {
		t.Fatal(e)
	}
	claim := &store.DiscoveryClaim{SourceID: 1, Revision: 1, Mode: "collect", FileScan: "incremental",
		Config: collector.DiscoveryConfig{Provider: "local_files", System: "local_files", Database: "approved", Scopes: []string{"inbox"}, Rules: collector.BuiltinDiscoveryRules()}}
	check := func(expected int, code string) {
		t.Helper()
		s, reused := a.collect(t.Context(), claim)
		if reused != expected || s.ErrorCode != code {
			t.Fatalf("wanted %d and %q got %d and %q", expected, code, reused, s.ErrorCode)
		}
		if code == "" && (s.Status != "success" || len(s.Result.Files) != 1 || len(s.Result.Files[0].Fields[0].Hits) == 0) {
			t.Fatal("no observations")
		}
		if code != "" && (s.Status != "error" || len(s.Result.Files) != 0 || len(s.Result.Tables) != 0) {
			t.Fatal("error leaked partial output")
		}
		raw, _ := json.Marshal(s)
		for _, bad := range []string{"synthetic@example.invalid", "sensitive-name", dir, "file-path-v1", "original-secret", "file-content-v1"} {
			if bytes.Contains(raw, []byte(bad)) {
				t.Fatal("private collector input in a receipt")
			}
		}
	}
	check(0, "")
	check(1, "")
	claim.Mode = "test"
	check(0, "")
	claim.Mode = "collect"
	claim.FileScan = "full"
	check(0, "")
	claim.FileScan = "incremental"
	a.full = true
	check(0, "")
	claim.Config.Scopes = []string{"."}
	check(0, "scope_denied")
	claim.Config.Scopes = nil
	check(0, "scope_denied")
	claim.Config.Scopes = []string{"inbox"}
	claim.Config.Database = "other"
	check(0, "scope_denied")
	claim.Config.Database = "approved"
	claim.Config.Provider = "postgresql"
	check(0, "scope_denied")
	claim.Config.Provider = "local_files"
	claim.Config.Rules = append(claim.Config.Rules, collector.DiscoveryRule{Key: "customer.one", Version: 1, Kind: "keyword", Target: "metadata", Category: "other"})
	check(0, "rules_unavailable")
	claim.Config.Rules = nil
	t.Setenv("SCARLET_FILE_ROOT", "")
	check(0, "configuration_required")
	for _, v := range []string{"", "null", "[]", `[""]`, `["../"]`, `["original-secret"`} {
		t.Setenv("SCARLET_DISCOVERY_ALLOWED_SCOPES", v)
		if err := a.configure(); err == nil || bytes.Contains([]byte(err.Error()), []byte("original-secret")) {
			t.Fatal("invalid scope or leaked value")
		}
	}
}

func TestPrivateRegistrationAndLocalScopeCeiling(t *testing.T) {
	t.Setenv("SCARLET_DISCOVERY_PROVIDER", "local_files")
	t.Setenv("SCARLET_DISCOVERY_DATABASE", "private-workspace")
	t.Setenv("SCARLET_DISCOVERY_ALLOWED_SCOPES", `["private-folder"]`)
	t.Setenv("SCARLET_DISCOVERY_BINDING", "private")
	t.Setenv("SCARLET_DISCOVERY_SERVICE", "")
	t.Setenv("SCARLET_DISCOVERY_SYSTEM", "")
	a := localDiscovery{key: bytes.Repeat([]byte{1}, 32)}
	if e := a.configure(); e != nil {
		t.Fatal(e)
	}
	refs, e := a.registration()
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(refs)
	if bytes.Contains(b, []byte("private-")) {
		t.Fatal("name in enrollment")
	}
	c := collector.DiscoveryConfig{Provider: refs.Provider, System: refs.System, Database: refs.Database, Scopes: refs.Scopes}
	bound, ok := a.bind(c)
	if !ok || bound.Database != a.database || len(bound.Scopes) != 1 || bound.Scopes[0] != "private-folder" {
		t.Fatal("failed to resolve reference")
	}
	if _, ok := a.bind(bound); ok {
		t.Fatal("plaintext fallback enabled")
	}
	c.System = "other"
	if _, ok := a.bind(c); ok {
		t.Fatal("accepted changed adapter")
	}
	t.Setenv("SCARLET_DISCOVERY_ALLOWED_SCOPES", `["private-folder","private-folder"]`)
	if e := a.configure(); e == nil {
		t.Fatal("ambiguous registration")
	}
}
