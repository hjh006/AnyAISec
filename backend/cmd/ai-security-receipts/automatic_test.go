package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/receipt"
)

func TestLocalRegistrationAndReceiptFollower(t *testing.T) {
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	dir := t.TempDir()
	must(os.Chmod(dir, 0700))
	path := filepath.Join(dir, "token")
	var one, two bytes.Buffer
	must(registerReceiptToken(path, 2, 3, &one))
	must(registerReceiptToken(path, 2, 3, &two))
	token, e := readReceiptToken(path)
	must(e)
	h := sha256.Sum256([]byte(token))
	if one.String() != two.String() || strings.Contains(one.String(), token) || !strings.Contains(one.String(), hex.EncodeToString(h[:])) {
		t.Fatal("registration failed")
	}
	link := path + "-link"
	must(os.Symlink(path, link))
	if _, err := readReceiptToken(link); err == nil {
		t.Fatal("token link")
	}
	var reads atomic.Int32
	var ready, accept atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token || r.Method != "POST" {
			t.Error("invalid request")
			w.WriteHeader(403)
			return
		}
		if r.URL.Path == agentpoll.PreflightPath {
			if !ready.Load() {
				w.WriteHeader(401)
				return
			}
			var input agentpoll.PreflightRequest
			if json.NewDecoder(r.Body).Decode(&input) != nil || input.Channel != "ai_receipts" || len(input.Nonce) != 32 {
				t.Error("scope")
				w.WriteHeader(400)
				return
			}
			w.Header().Set(agentpoll.PreflightHeader, "v1."+input.Nonce)
			w.WriteHeader(204)
			return
		}
		b, _ := io.ReadAll(r.Body)
		if string(b) != projectedLine {
			t.Error("unexpected report")
		}
		reads.Add(1)
		if !accept.Load() {
			w.WriteHeader(422)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":1,"replayed":false}`)
	}))
	defer server.Close()
	log := filepath.Join(dir, "results")
	var follower receiptFollower
	poll := func() error { return follower.poll(ctx, server.Client(), server.URL+receiptPath, token, log) }
	if err := poll(); err == nil || !strings.Contains(err.Error(), "授权") {
		t.Fatal("inactive source reached nonexistent file", err)
	}
	ready.Store(true)
	must(os.WriteFile(log, []byte(projectedLine), 0600))
	must(poll())
	if reads.Load() != 0 || follower.Offset() != 0 {
		t.Fatal("partial line sent")
	}
	must(os.WriteFile(log, []byte(projectedLine+"\n"), 0600))
	if poll() == nil || reads.Load() != 1 || follower.Offset() != 0 {
		t.Fatal("unconfirmed row skipped")
	}
	accept.Store(true)
	must(poll())
	follower = receiptFollower{}
	must(poll())
	if reads.Load() != 2 {
		t.Fatal("duplicate delivery")
	}
	must(os.WriteFile(log, []byte(projectedLine+"\n"+projectedLine+"\n"), 0600))
	ready.Store(false)
	if poll() == nil || reads.Load() != 2 {
		t.Fatal("read after rejection")
	}
	ready.Store(true)
	must(poll())
	if reads.Load() != 3 {
		t.Fatal("failed to resume")
	}
	must(os.Rename(log, log+".old"))
	must(os.WriteFile(log, []byte(projectedLine+"\nprivate-invalid-data\n"), 0600))
	if err := poll(); err == nil || strings.Contains(err.Error(), "private-invalid") || reads.Load() != 4 {
		t.Fatal("rotation or private data not handled", err)
	}
	if poll() == nil || reads.Load() != 4 {
		t.Fatal("invalid line skipped")
	}
}

func TestBatchRegistrationFromIntake(t *testing.T) {
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	dir := t.TempDir()
	must(os.Chmod(dir, 0700))
	const plan = `{"publishedRevision":9,"needsBinding":[1,4],"assignments":[],"remainingSlots":2}`
	for _, raw := range []string{
		strings.Replace(plan, "[1,4]", "[4,4]", 1),
		strings.Replace(plan, "[1,4]", "[4,1]", 1),
		strings.Replace(plan, "[1,4]", "[1,129]", 1),
		strings.Replace(plan, "[1,4]", "[0,2]", 1),
		strings.Replace(plan, `"remainingSlots":2`, `"remainingSlots":1`, 1),
		strings.Replace(plan, `"assignments":[]`, `"assignments":[{"application":1}]`, 1),
		strings.Replace(plan, "9,", `9,"publishedRevision":7,`, 1),
		strings.Replace(plan, "9,", `9,"customer":"private-example",`, 1),
		plan + strings.Repeat(" ", 4096),
		plan + plan,
	} {
		var out bytes.Buffer
		if e := registerIntakePlan(dir, strings.NewReader(raw), &out); e == nil || strings.Contains(e.Error(), "private-example") || out.Len() != 0 {
			t.Fatal("bad intake plan accepted or echoed")
		}
	}
	var empty bytes.Buffer
	must(registerIntakePlan(dir, strings.NewReader(strings.Replace(plan, "[1,4]", "[]", 1)), &empty))
	var result receipt.AIIntakeRegistration
	must(json.Unmarshal(empty.Bytes(), &result))
	if result.Apply || len(result.Bindings) != 0 {
		t.Fatal("allocated ready source")
	}
	must(os.Chmod(dir, 0755))
	if e := registerIntakePlan(dir, strings.NewReader(plan), io.Discard); e == nil {
		t.Fatal("shared directory accepted")
	}
	must(os.Chmod(dir, 0700))
	files, e := os.ReadDir(dir)
	must(e)
	if len(files) != 0 {
		t.Fatal("invalid plan created credentials")
	}
	var a, b bytes.Buffer
	must(registerIntakePlan(dir, strings.NewReader(plan), &a))
	must(registerIntakePlan(dir, strings.NewReader(plan), &b))
	must(json.Unmarshal(a.Bytes(), &result))
	if a.String() != b.String() || strings.Contains(a.String(), "spai_") || strings.Contains(a.String(), dir) || result.PublishedRevision != 9 || result.Apply || len(result.Bindings) != 2 || result.Bindings[0].TokenDigest == result.Bindings[1].TokenDigest {
		t.Fatal("unreliable registration")
	}
	for i, slot := range []int{1, 4} {
		f := filepath.Join(dir, fmt.Sprintf("revision-9-application-%d.token", slot))
		token, e := readReceiptToken(f)
		must(e)
		h := sha256.Sum256([]byte(token))
		if result.Bindings[i].Application != slot || result.Bindings[i].TokenDigest != hex.EncodeToString(h[:]) {
			t.Fatal("misbound credential")
		}
	}
	first, e := os.ReadFile(filepath.Join(dir, "revision-9-application-1.token"))
	must(e)
	second := filepath.Join(dir, "revision-9-application-4.token")
	must(os.WriteFile(second, first, 0600))
	if e := registerIntakePlan(dir, strings.NewReader(plan), io.Discard); e == nil {
		t.Fatal("shared secrets accepted")
	}
	must(os.Remove(second))
	must(os.Symlink(filepath.Join(dir, "revision-9-application-1.token"), second))
	if e := registerIntakePlan(dir, strings.NewReader(plan), io.Discard); e == nil {
		t.Fatal("symlink accepted")
	}
}
