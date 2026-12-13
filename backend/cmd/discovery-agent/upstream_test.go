package main

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestDirectoryRequiresFreshExtractionWhenConfigured(t *testing.T) {
	now := time.Unix(1800000000, 0)
	var s upstreamStatus
	if !s.current(now) {
		t.Fatal("external workflow required unexpectedly")
	}
	name := filepath.Join(t.TempDir(), "status")
	t.Setenv("SCARLET_OM_FRESHNESS_FILE", name)
	t.Setenv("SCARLET_OM_MAX_AGE", "")
	if s.configure("mysql") == nil || s.configure("openmetadata") != nil || s.current(now) {
		t.Fatal("missing status or wrong adapter")
	}
	ts := func(delta int64) string { return strconv.FormatInt(now.Unix()+delta, 10) }
	for _, bad := range []string{ts(-300), ts(1), "0", "", ts(-10) + "\nraw", ts(-900), "+1800000000", "99999999999999999999999"} {
		if err := os.WriteFile(name, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if s.current(now) {
			t.Fatal("accepted stale or invalid local status")
		}
	}
	agent := localDiscovery{provider: "openmetadata", upstream: s}
	t.Setenv("SCARLET_DISCOVERY_RULES", "")
	in, _ := agent.collect(t.Context(), &store.DiscoveryClaim{Config: collector.DiscoveryConfig{Provider: "openmetadata", System: "postgresql", Database: "approved", Scopes: []string{"inventory"}, Rules: collector.BuiltinDiscoveryRules()}})
	if in.Status != "error" || in.ErrorCode != "upstream_stale" || len(in.Result.Tables) != 0 {
		t.Fatal("stale directory accepted", in.ErrorCode)
	}
	if err := os.WriteFile(name, []byte(ts(-299)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if !s.current(now) {
		t.Fatal("successful ingestion did not restore collection")
	}
	s.file = name + ".link"
	if err := os.Symlink(name, s.file); err == nil && s.current(now) {
		t.Fatal("followed symlink")
	}
	t.Setenv("SCARLET_OM_MAX_AGE", "0s")
	if s.configure("openmetadata") == nil {
		t.Fatal("invalid max age")
	}
	t.Setenv("SCARLET_OM_MAX_AGE", "15m")
	if s.configure("openmetadata") != nil || s.maxAge != 15*time.Minute {
		t.Fatal("ignored max age")
	}
}
