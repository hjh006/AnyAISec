package httpapi

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ci "github.com/hjh006/scarlet-plume/backend/internal/componentinventory"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/datasafety"
)

func contractBinaries() string { return os.Getenv("PLUME_CONTRACT_BIN") }

func runCustomerTool(t *testing.T, name string, env []string, raw []byte, want bool, args ...string) []byte {
	t.Helper()
	bin := contractBinaries()
	if !filepath.IsAbs(bin) {
		t.Fatal("absolute test binary directory required")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(bin, name), args...)
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(raw)
	data, e := cmd.Output()
	if ctx.Err() != nil || (e == nil) != want || !want && len(data) > 0 {
		t.Fatalf("unexpected %s outcome, wanted success=%t, actual=%v", name, want, e)
	}
	for _, e := range env {
		_, secret, _ := strings.Cut(e, "=")
		if len(secret) > 20 && bytes.Contains(data, []byte(secret)) {
			t.Fatal("credential in client output")
		}
	}
	return data
}

func checkComponentProjection(t *testing.T, body string, key ed25519.PrivateKey, expected ci.Inventory) ci.Inventory {
	t.Helper()
	if contractBinaries() == "" {
		return expected
	}
	name := filepath.Join(t.TempDir(), "private-seed")
	if e := os.WriteFile(name, []byte(hex.EncodeToString(key.Seed())), 0600); e != nil {
		t.Fatal(e)
	}
	got := runCustomerTool(t, "result-projector", []string{"SCARLET_COMPONENT_KEY_HEX=" + strings.Repeat("03", 32)},
		[]byte(body), true, "-kind", "component_inventory", "-component-seed-file", name)
	var result ci.Inventory
	want, e := json.Marshal(expected)
	if e != nil || !bytes.Equal(bytes.TrimSpace(got), want) || json.Unmarshal(got, &result) != nil {
		t.Fatal("CLI inventory differs from signed local projection")
	}
	return result
}

func checkTransferExecutables(t *testing.T, c contractClient, tokens []string, key []byte, domain string, get func(int64) store.TransferReview, pending func() int) {
	t.Helper()
	if contractBinaries() == "" {
		return
	}
	srv := httptest.NewServer(IngestOnly(c.handler))
	defer srv.Close()
	secret := hex.EncodeToString(key)
	env := []string{"SCARLET_TRANSFER_KEY_HEX=" + secret}
	reg := runCustomerTool(t, "result-projector", env, nil, true, "-kind", "transfer_domain")
	var public struct{ KeyRef string }
	if json.Unmarshal(reg, &public) != nil || public.KeyRef != domain {
		t.Fatal("unmatched registered scope")
	}
	attempt, sha := strings.Repeat("6", 32), strings.Repeat("b", 64)
	old := get(0).Trails
	before := len(old)
	var previous int64
	for _, prior := range old {
		previous = max(previous, prior.Anchor)
	}
	count := pending()
	for i, channel := range []string{"file_copy", "web_upload", "mail"} {
		step := store.SecurityEventInput{EventID: "private-operation-" + channel,
			DataContext: &datasafety.Context{Kind: "endpoint", Channel: channel, Operation: "copy", FileDigest: sha, Categories: []string{"email"}, Capture: "complete", Enforcement: "blocked"},
			Outcome:     "observed", Category: "data_leak", Rule: "dlp:blocked", Count: 1, WindowSeconds: 1, Severity: "high", ObservedAt: time.Now().UTC()}
		raw, e := json.Marshal(map[string]any{"attempt": attempt, "sha256": sha, "event": step})
		if e != nil {
			t.Fatal("local event")
		}
		got := runCustomerTool(t, "result-projector", env, raw, true, "-kind", "transfer_observation")
		for _, forbidden := range []string{sha, attempt, "private-operation-"} {
			if bytes.Contains(got, []byte(forbidden)) {
				t.Fatal("unprotected local transfer value")
			}
		}
		for range 2 {
			result := runCustomerTool(t, "event-bridge", []string{"SCARLET_OPERATIONS_TOKEN=" + tokens[i]}, got, i < 2,
				"-url", srv.URL, "-format", "normalized", "-local")
			if i < 2 && !bytes.Contains(result, []byte("accepted")) {
				t.Fatal("no positive evidence")
			}
		}
	}
	page := get(0)
	if pending() != count+1 || len(page.Trails) != before+1 {
		t.Fatal("unexpected duplicate incidents or missing link")
	}
	for _, trail := range page.Trails {
		if trail.Status == "correlated" && len(trail.Steps) == 2 && trail.Blocked == 2 && trail.Anchor > previous {
			return
		}
	}
	t.Fatal("cross-process projection and delivery did not correlate")
}
