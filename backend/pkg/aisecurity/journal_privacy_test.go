package aisecurity

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAuditFileFollowsPrivatePermissionsAndRotation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "synthetic-private-audit.jsonl")
	event := AuditRecord{EventID: strings.Repeat("b", 32), RequestID: "synthetic-customer-request", ObservedAt: time.Now(), Stage: "decision", Decision: Decision{Kind: "model", Outcome: "deny", Code: "document_acl_denied"}, Execution: Execution{Outcome: "not_attempted"}}
	appendEvent, closeFile, err := AppendAudit(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = closeFile() })
	if err = appendEvent(event); err != nil {
		t.Fatal(err)
	}
	expected, err := os.ReadFile(path)
	var result ResultEnvelope
	if err != nil || json.Unmarshal(bytes.TrimSpace(expected), &result) != nil || !result.Result.Valid() || bytes.Contains(expected, []byte(event.RequestID)) {
		t.Fatal("private result projection not preserved", err)
	}
	if err = os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	if err = appendEvent(event); err == nil || strings.Contains(err.Error(), path) {
		t.Fatal("append accepted changed permissions or exposed the private path")
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(expected, got) {
		t.Fatal("permission change appended unexpected data", err)
	}
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err = appendEvent(event); err != nil {
		t.Fatal("restoring private permissions prevented recovery", err)
	}
	saved := path + ".rotated"
	if err = os.Rename(path, saved); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err = appendEvent(event); err == nil || strings.Contains(err.Error(), path) {
		t.Fatal("append used the old descriptor after rotation")
	}
	for _, f := range []struct {
		path string
		len  int
	}{{saved, len(expected) * 2}, {path, 0}} {
		if st, e := os.Stat(f.path); e != nil || st.Size() != int64(f.len) {
			t.Fatal("rotation unexpectedly changed a file", e)
		}
	}
	reopened, finish, err := AppendAudit(path)
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	if err = reopened(event); err != nil {
		t.Fatal("reopening the rotated regular file failed", err)
	}
	alias := filepath.Join(dir, "synthetic-private-alias")
	if err = os.Symlink(path, alias); err != nil {
		t.Skip("symlinks unavailable in this temporary directory")
	}
	if _, fin, e := AppendAudit(alias); e == nil {
		fin()
		t.Fatal("accepted symbolic audit path")
	} else if strings.Contains(e.Error(), dir) {
		t.Fatal("audit setup error included the local directory")
	}
	if _, fin, e := AppendAudit(filepath.Join(dir, "missing", "new")); e == nil {
		fin()
		t.Fatal("missing audit directory accepted")
	} else if strings.Contains(e.Error(), dir) {
		t.Fatal("audit setup error included the local directory")
	}
}

func TestGatewayReservedTerminalSurvivesLocalAuditPermissionChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	write, closeAudit, err := AppendAudit(path)
	if err != nil {
		t.Fatal(err)
	}
	defer closeAudit()
	const private = "synthetic-customer-model-text"
	const callID = "synthetic-local-call"
	reservation := strings.Repeat("1", 32)
	var upstreamCalls, reports atomic.Int32
	cfg := fixture()
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/internal/ai-gateway/results" {
			t.Error("unexpected controller operation")
		}
		reports.Add(1)
		var result ResultEnvelope
		raw, e := io.ReadAll(r.Body)
		if e != nil || DecodeResultEnvelope(raw, &result) != nil || !validQueuedGatewayReport(result) || result.ReservationID != reservation || result.Result.Execution.OutputReleased || !result.Result.Execution.Attempted || result.Result.Execution.Outcome != "succeeded" || bytes.Contains(raw, []byte(private)) {
			t.Error("terminal receipt lost execution facts or disclosed private content")
		}
		w.Header().Set("Retry-After", "300")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer remote.Close()
	journal := filepath.Join(t.TempDir(), "journal")
	controller, err := NewGatewayController(GatewayControllerOptions{LocalAudit: write, ResultJournal: journal, URL: remote.URL, Token: strings.Repeat("x", 32), WorkspaceSlug: "fixture", Catalog: func(context.Context) (Config, error) { return cfg, nil }, AllowLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamCalls.Add(1)
		if e := os.Chmod(path, 0640); e != nil {
			t.Error(e)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"result":"synthetic-customer-model-text"}`)
	}))
	defer up.Close()
	runtime, _ := runtimeFixture(t, controller.options.Catalog, up.URL, controller.Audit, nil)
	// Stand in for the successful control-plane reservation immediately before
	// dispatch. The runtime, HTTP provider, local writer and pending queue are real.
	before := func(_ context.Context, _ Request, d Decision) error {
		controller.resultSlots <- struct{}{}
		controller.reservations[callID] = gatewayReservation{ID: reservation, Digest: d.RequestDigest, WireDigest: strings.Repeat("2", 64)}
		return nil
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), gatewayCallIDKey{}, callID)
		runtime.ServeHTTP(w, r.WithContext(context.WithValue(ctx, gatewayBeforeKey{}, before)))
	})
	r := testRequest("model")
	r.ModelID = "enterprise"
	r.Input = `{"prompt":"synthetic-customer-model-text"}`
	if e := os.Chmod(path, 0640); e != nil {
		t.Fatal(e)
	}
	if out := callRuntime(t, handler, aliceToken, wire(r)); out.Code != 503 || upstreamCalls.Load() != 0 || reports.Load() != 0 {
		t.Fatal("local failure before admission dispatched work or sent a receipt")
	}
	if e := os.Chmod(path, 0600); e != nil {
		t.Fatal(e)
	}
	if out := callRuntime(t, handler, aliceToken, wire(r)); out.Code != 503 || strings.Contains(out.Body.String(), private) || upstreamCalls.Load() != 1 || reports.Load() != 1 || controller.pending.size() != 1 {
		t.Fatalf("local denial status=%d, upstream=%d, reports=%d, pending=%d, private-output=%v", out.Code, upstreamCalls.Load(), reports.Load(), controller.pending.size(), strings.Contains(out.Body.String(), private))
	}
	files, e := filepath.Glob(journal + ".results-*/*.json")
	if e != nil || len(files) != 1 {
		t.Fatal("missing durable settlement", e)
	}
	data, e := os.ReadFile(files[0])
	var pending ResultEnvelope
	if e != nil || DecodeResultEnvelope(data, &pending) != nil || !validQueuedGatewayReport(pending) || pending.Result.Execution.OutputReleased || bytes.Contains(data, []byte(private)) {
		t.Fatal("queued result overclaimed release or retained customer content", e)
	}
	if e = os.Chmod(path, 0600); e != nil {
		t.Fatal(e)
	}
	if out := callRuntime(t, handler, aliceToken, wire(r)); out.Code != 409 || upstreamCalls.Load() != 1 || reports.Load() != 1 {
		t.Fatal("replay repeated the model operation or created a second receipt", out.Code)
	}
}
