package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGatewayWorkloadPossessionRequiresTLSAndTrustedCA(t *testing.T) {
	old := os.Args
	t.Cleanup(func() { os.Args = old })
	args := []string{"ai-gateway", "-node-id=fixture", "-catalog=absent", "-audit=absent", "-journal=absent", "-auto-profile-revision=1", "-workload-client-ca-file=" + filepath.Join(t.TempDir(), "missing")}
	os.Args = append(args, "-local")
	if err := run(); err == nil || !strings.Contains(err.Error(), "requires a TLS listener") {
		t.Fatal("accepted a synthetic HTTP listener with workload client verification")
	}
	os.Args = append(args, "-tls-cert=test", "-tls-key=test", "-bifrost-binary=absent", "-control-url=https://example.invalid", "-control-token-file=absent", "-workspace=fixture")
	if err := run(); err == nil || !strings.Contains(err.Error(), "client CA file unavailable") {
		t.Fatal("missing workload CA must stop startup before execution state is opened")
	}
}
