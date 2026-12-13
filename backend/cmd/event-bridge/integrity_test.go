package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestLocalIntegrityRejectsUnsafeAndIncompleteInputs(t *testing.T) {
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	payload := bytes.Repeat([]byte("synthetic-hermetic-fixture"), 16000)
	path := filepath.Join(dir, "private-approved.bin")
	write := func(p string, b []byte) {
		if e := os.WriteFile(p, b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	write(path, payload)
	sum := sha256.Sum256(payload)
	expected := hex.EncodeToString(sum[:])
	ctx := t.Context()
	if matched, e := matchArtifact(ctx, path, expected, int64(len(payload))); e != nil || !matched {
		t.Fatal("valid file rejected", e)
	}
	if matched, e := matchArtifact(ctx, path, strings.Repeat("d", 64), int64(len(payload))); e != nil || matched {
		t.Fatal("mismatch not found", e)
	}
	link := filepath.Join(dir, "link")
	if e = os.Symlink(path, link); e != nil {
		t.Log("no symlink support", e)
	}
	empty := filepath.Join(dir, "empty")
	write(empty, nil)
	for _, v := range []struct {
		name  string
		limit int64
	}{
		{link, 1 << 20}, {path, 1}, {dir, 1 << 20}, {empty, 1 << 20}, {filepath.Base(path), 1 << 20}, {dir + "/../unknown", 1 << 20}, {path + ".missing", 1 << 20},
	} {
		if matched, e := matchArtifact(ctx, v.name, expected, v.limit); matched || !errors.Is(e, errArtifactRead) || strings.Contains(e.Error(), dir) {
			t.Fatal("unusable input reported a result", v.name)
		}
	}
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if ok, err := matchArtifact(cancelled, path, expected, 1<<20); ok || !errors.Is(err, errArtifactRead) {
		t.Fatal("ignored cancellation")
	}
}

func TestIntegrityPreflightAndMinimalBoundResults(t *testing.T) {
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	marker := "private-integrity-marker"
	file := filepath.Join(dir, "private-sensitive-file.bin")
	token := "spr_" + strings.Repeat("A", 43)
	sum := sha256.Sum256([]byte(marker))
	expected := hex.EncodeToString(sum[:])
	other := sha256.Sum256([]byte("changed-" + marker))
	t.Setenv("SCARLET_OPERATIONS_TOKEN", token)
	t.Setenv("SCARLET_ARTIFACT_LOCAL_FILE", file)
	t.Setenv("SCARLET_ARTIFACT_EXPECTED_SHA256", expected)
	var denied atomic.Bool
	var requests, posts atomic.Int32
	var replay string
	test := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("wrong credential")
			w.WriteHeader(401)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		for _, secret := range []string{expected, hex.EncodeToString(other[:]), marker, dir, filepath.Base(file), token} {
			if strings.Contains(string(raw), secret) {
				t.Error("secret leaked")
			}
		}
		switch r.URL.Path {
		case agentpoll.PreflightPath:
			var q agentpoll.PreflightRequest
			if json.Unmarshal(raw, &q) != nil || q.Scope != (agentpoll.Scope{Channel: "artifact", AssetID: 11}) {
				t.Error("bad preflight")
			}
			if denied.Load() {
				w.WriteHeader(401)
				return
			}
			w.Header().Set(agentpoll.PreflightHeader, "v1."+q.Nonce)
			w.WriteHeader(204)
		case store.ArtifactCheckPath:
			var q store.ArtifactCheck
			n := posts.Add(1)
			if json.Unmarshal(raw, &q) != nil || q.Kind != "model_weights" || q.AssetID != 11 || q.Method != "local_sha256" || q.IntervalSeconds != 900 || n > 4 || q.Status != []string{"error", "matched", "matched", "mismatch"}[n-1] || (q.ScannedAt == nil) != (n == 1) {
				t.Error("unexpected result")
				w.WriteHeader(400)
				return
			}
			if n == 2 {
				replay = string(raw)
				w.WriteHeader(503)
				return
			}
			if n == 3 && replay != string(raw) {
				t.Error("retry changed result")
			}
			w.Header().Set(store.ArtifactReceiptHeader, q.Receipt())
			w.WriteHeader(204)
		default:
			t.Error("unexpected endpoint")
			w.WriteHeader(400)
		}
	}))
	defer test.Close()
	run := func(check, ready bool) error {
		return runIntegrity(test.URL, "model_weights", 11, 1, 15*time.Minute, true, check, ready, !check && !ready)
	}
	if e = run(true, false); e != nil || requests.Load() != 0 {
		t.Fatal("offline check attempted reading", e)
	}
	if e = run(false, true); e != nil || requests.Load() != 1 || posts.Load() != 0 {
		t.Fatal("ready check attempted reading", e)
	}
	if e = run(false, false); !errors.Is(e, errArtifactRead) || posts.Load() != 1 {
		t.Fatal("missing input not reported", e)
	}
	if e = os.WriteFile(file, []byte(marker), 0600); e != nil {
		t.Fatal(e)
	}
	if e = run(false, false); e != nil || posts.Load() != 3 {
		t.Fatal("match", e)
	}
	if e = os.WriteFile(file, []byte("changed-"+marker), 0600); e != nil {
		t.Fatal(e)
	}
	if e = run(false, false); e == nil || posts.Load() != 4 || strings.Contains(e.Error(), file) {
		t.Fatal("mismatch accepted")
	}
	denied.Store(true)
	if e = run(false, false); e == nil || posts.Load() != 4 {
		t.Fatal("read after revocation")
	}
}
