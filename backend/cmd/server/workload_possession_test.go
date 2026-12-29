package main

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAPIWorkloadPossessionRequiresTLSAndTrustedCA(t *testing.T) {
	oldArgs, oldFlags := os.Args, flag.CommandLine
	t.Cleanup(func() { os.Args, flag.CommandLine = oldArgs, oldFlags })
	os.Args = []string{"server", "-tls-cert=test", "-tls-key=test", "-workload-client-ca-file=" + filepath.Join(t.TempDir(), "missing")}
	for _, tc := range []struct{ role, origin, expected string }{
		{"api", "http://127.0.0.1:5173", "requires direct HTTPS"},
		{"worker", "https://api.example.invalid", "requires direct HTTPS"},
		{"api", "https://api.example.invalid", "client CA file unavailable"},
		{"ingest", "https://api.example.invalid", "client CA file unavailable"},
		{"all", "https://api.example.invalid", "client CA file unavailable"},
	} {
		t.Setenv("SCARLET_SERVICE_ROLE", tc.role)
		t.Setenv("SCARLET_ORIGIN", tc.origin)
		flag.CommandLine = flag.NewFlagSet("server", flag.ContinueOnError)
		if err := run(); err == nil || !strings.Contains(err.Error(), tc.expected) {
			t.Fatalf("unexpected %s listener validation for %s: %v", tc.role, tc.origin, err)
		}
	}
}
